import Foundation
import UserNotifications

/// Shows the daemon's notification frames through the operating system's
/// notification center and reports what became of each.
///
/// - A frame is shown as a banner whose identifier is the `notification_id`
///   and whose thread is the window, under the category its offer maps to.
/// - `delivered` is reported once `add` succeeds; a failed `add`, a denied
///   permission, or app notifications switched off report `failed`, which
///   sends the notification through Alerter instead.
/// - A click reports `clicked` and the app opens the runtime session; a dismissal
///   `dismissed`, and an action `action_*`; the app carries the action out
///   through `onAction`.
/// - `notification_retract` removes the banner, including one still waiting
///   on the permission prompt, which is then never shown.
/// - When the connection the daemon sent a notice on ends, the daemon ends
///   that delivery and will never retract it, so the banner is removed then
///   (`connectionEnded`); one from an earlier launch, at launch
///   (`removeEarlierLaunches`).
///
/// Main-thread confined: every entry point is called on the main thread,
/// and completions are hopped back to it through `schedule`.
final class NotificationPresenter: NSObject, UNUserNotificationCenterDelegate {
    /// What the app does about a response, beyond reporting it.
    struct Response: Equatable {
        let notificationID: String
        let disposition: NotificationDisposition
        let windowID: Int
        let navigable: Bool
        let runID: String
        let sessionID: String
        /// Set when the notice is about a session the workspace embeds.
        var embeddedRuntimeSessionID = ""
        /// Set for a terminal notice from a utility view: the view a click
        /// opens the workspace on.
        var workspaceViewID = ""
    }

    private let center: NotificationCenterClient
    private let schedule: (@escaping () -> Void) -> Void
    /// Sends one `notification_disposition`; the caller does the I/O off the
    /// main thread.
    var report: (_ notificationID: String, _ disposition: NotificationDisposition, _ error: String?) -> Void = { _, _, _ in }
    /// The app's own follow-up to a click or an action.
    var onResponse: (Response) -> Void = { _ in }
    /// Called when the claim subscribe should carry changes.
    var onClaimChange: (NotificationClaim) -> Void = { _ in }
    /// Called when the system's answer about notifications changes, whether
    /// or not the claim does, so Settings can say it was denied.
    var onAuthorizationChange: (NotificationAuthorization) -> Void = { _ in }

    /// Whether `amxUseAppNotifications` is on.
    var enabled: Bool {
        didSet { if enabled != oldValue { publishClaim() } }
    }

    var playSounds = true

    private(set) var authorization: NotificationAuthorization = .notDetermined
    private(set) var claim: NotificationClaim
    /// Notices waiting on the permission prompt.
    private var awaitingPermission: [AppNotice] = []
    /// The terminal notices shown, by thread, oldest first: the center
    /// removes by identifier only.
    private var terminalIdentifiers: [String: [String]] = [:]
    /// Terminal notices handed to `add` and not yet answered.
    private var terminalAdding: Set<String> = []
    /// Terminal notices withdrawn or pushed out while still being added,
    /// which are removed again once `add` finishes. Kept apart from
    /// `retracted`: nothing about a terminal notice is reported.
    private var terminalWithdrawn: Set<String> = []
    private var permissionInFlight = false
    /// Notices retracted before `add` finished, which must not be shown.
    private var retracted: Set<String> = []
    /// Notices handed to `add` and not yet answered.
    private var adding: Set<String> = []
    /// Daemon notices shown on the current connection and not retracted.
    private(set) var shown: Set<String> = []

    init(center: NotificationCenterClient, enabled: Bool,
         schedule: @escaping (@escaping () -> Void) -> Void = { work in DispatchQueue.main.async(execute: work) }) {
        self.center = center
        self.enabled = enabled
        self.schedule = schedule
        claim = NotificationClaim.of(enabled: enabled, authorization: .notDetermined)
        super.init()
        center.setCategories(NotificationCategories.unCategories())
    }

    /// Reads the authorization again; it can change in System Settings at any
    /// time, and nothing tells the app.
    func refreshAuthorization() {
        center.authorizationStatus { [weak self] status in
            self?.schedule { self?.setAuthorization(NotificationAuthorization(status)) }
        }
    }

    private func setAuthorization(_ value: NotificationAuthorization) {
        guard authorization != value else { return }
        authorization = value
        onAuthorizationChange(value)
        publishClaim()
    }

    private func publishClaim() {
        let next = NotificationClaim.of(enabled: enabled, authorization: authorization)
        guard next != claim else { return }
        claim = next
        onClaimChange(next)
    }

    // MARK: Frames

    /// One notification frame's payload.
    func present(frame data: Data) {
        guard let notice = try? JSONDecoder().decode(AppNotice.self, from: data), !notice.notificationID.isEmpty else {
            return
        }
        present(notice)
    }

    func present(_ notice: AppNotice) {
        guard enabled else { return report(notice.notificationID, .failed, "app notifications are off") }
        switch authorization {
        case .authorized:
            add(notice)
        case .denied:
            report(notice.notificationID, .failed, "notifications are not authorized")
        case .notDetermined:
            awaitingPermission.append(notice)
            askPermission()
        }
    }

    private func askPermission() {
        guard !permissionInFlight else { return }
        permissionInFlight = true
        center.requestAuthorization { [weak self] granted, _ in
            self?.schedule { self?.finishPermission(granted: granted) }
        }
    }

    private func finishPermission(granted: Bool) {
        permissionInFlight = false
        setAuthorization(granted ? .authorized : .denied)
        let waiting = awaitingPermission
        awaitingPermission = []
        for notice in waiting {
            if retracted.remove(notice.notificationID) != nil { continue }
            present(notice)
        }
    }

    private func add(_ notice: AppNotice) {
        let id = notice.notificationID
        adding.insert(id)
        center.add(Self.request(for: notice, playSounds: playSounds)) { [weak self] error in
            self?.schedule { self?.finishAdd(id, error: error) }
        }
    }

    private func finishAdd(_ id: String, error: Error?) {
        adding.remove(id)
        if let error {
            retracted.remove(id)
            return report(id, .failed, error.localizedDescription)
        }
        if retracted.remove(id) != nil {
            // Withdrawn while it was being added: the daemon has moved on.
            center.remove(identifiers: [id])
            return
        }
        shown.insert(id)
        report(id, .delivered, nil)
    }

    /// What a terminal notice's identifier starts with. Such a notice is
    /// the app's own, raised by a program in an embedded terminal (OSC 9 or
    /// 777): the daemon never heard of it, so nothing about it is reported.
    static let terminalPrefix = "amx-terminal:"

    /// The most terminal notices of one thread kept in Notification Center.
    /// An older one is removed when a newer one pushes it out, so whatever
    /// is still delivered is still remembered for withdrawal.
    static let terminalNoticesKept = 32

    /// Shows a program's desktop notification, titled by the session or view
    /// it came from, unless it should not be shown now: app notifications
    /// are off or not allowed, everything is snoozed, its session is muted,
    /// or what it came from is on screen in the key window. It never asks
    /// for permission, which belongs to the daemon's notices.
    @discardableResult
    func presentTerminal(_ notice: TerminalNotice, snoozed: Bool, muted: Bool, onScreen: Bool) -> TerminalOutcome {
        guard enabled, authorization == .authorized else { return .unavailable }
        if snoozed { return .snoozed }
        if muted { return .muted }
        if onScreen { return .onScreen }
        let request = Self.terminalRequest(notice)
        var kept = terminalIdentifiers[notice.origin.thread, default: []]
        kept.append(request.identifier)
        let evicted = kept.count - Self.terminalNoticesKept
        if evicted > 0 {
            // Forgetting a notice still shown would leave it behind when
            // its session or view is withdrawn.
            removeTerminal(Array(kept.prefix(evicted)))
            kept.removeFirst(evicted)
        }
        terminalIdentifiers[notice.origin.thread] = kept
        let id = request.identifier
        terminalAdding.insert(id)
        center.add(request) { [weak self] error in
            self?.schedule { self?.finishTerminalAdd(id, error: error) }
        }
        return .shown
    }

    private func finishTerminalAdd(_ id: String, error: Error?) {
        terminalAdding.remove(id)
        // Withdrawn while it was being added: the removal may have come
        // before the center had it, so it is removed again now. Identifiers
        // are never reused, so a newer notice of the same origin is untouched.
        if terminalWithdrawn.remove(id) != nil, error == nil {
            center.remove(identifiers: [id])
        }
    }

    /// Removes terminal notices, remembering those still being added.
    private func removeTerminal(_ ids: [String]) {
        terminalWithdrawn.formUnion(ids.filter(terminalAdding.contains))
        center.remove(identifiers: ids)
    }

    /// Removes the terminal notices of a session or view, which is being
    /// shown: they have nothing left to say.
    func withdrawTerminal(_ origin: TerminalNotice.Origin) {
        guard let ids = terminalIdentifiers.removeValue(forKey: origin.thread), !ids.isEmpty else { return }
        removeTerminal(ids)
    }

    static func terminalRequest(_ notice: TerminalNotice) -> UNNotificationRequest {
        let content = UNMutableNotificationContent()
        // OSC 9 carries a body alone; the source then titles it.
        content.title = notice.title.isEmpty ? notice.source : notice.title
        if !notice.title.isEmpty, !notice.source.isEmpty { content.subtitle = notice.source }
        content.body = notice.body
        content.categoryIdentifier = NotificationCategories.plain
        content.threadIdentifier = notice.origin.thread
        switch notice.origin {
        case let .session(id):
            content.userInfo = [UserInfoKey.embeddedRuntimeSessionID: id]
        case let .view(id):
            content.userInfo = [UserInfoKey.workspaceViewID: id]
        }
        let identifier = "\(terminalPrefix)\(notice.origin.thread):\(UUID().uuidString)"
        return UNNotificationRequest(identifier: identifier, content: content, trigger: nil)
    }

    /// Identifiers of the app's own notices about what the operator asked
    /// of it (a launch that failed). The daemon never hears of them.
    static let appPrefix = "amx-app:"

    /// Shows the app's own notice, when app notifications are on and allowed;
    /// false otherwise, so the caller can get the operator's attention some
    /// other way. Like a terminal's, it never asks for permission. The
    /// center can still refuse a notice it was handed: `failed` then runs,
    /// on the main thread, so the caller can fall back after all.
    @discardableResult
    func presentApp(title: String, body: String, failed: @escaping () -> Void = {}) -> Bool {
        guard enabled, authorization == .authorized else { return false }
        center.add(Self.appRequest(title: title, body: body)) { [schedule] error in
            guard error != nil else { return }
            schedule(failed)
        }
        return true
    }

    static func appRequest(title: String, body: String) -> UNNotificationRequest {
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        content.categoryIdentifier = NotificationCategories.plain
        content.threadIdentifier = "app"
        return UNNotificationRequest(identifier: "\(appPrefix)\(UUID().uuidString)", content: content, trigger: nil)
    }

    /// A `notification_retract` frame.
    func retract(_ frame: NotificationRetractFrame) {
        let id = frame.notificationID
        guard !id.isEmpty else { return }
        if awaitingPermission.contains(where: { $0.notificationID == id }) || adding.contains(id) {
            retracted.insert(id)
        }
        shown.remove(id)
        center.remove(identifiers: [id])
    }

    /// The feed's connection ended. The daemon ended every delivery it made
    /// on it and can never retract one now, so each banner it left would
    /// stay in Notification Center after its session moved on: they go,
    /// along with any still being added or waiting on the permission prompt.
    /// The app's own terminal and app notices are not the daemon's and stay.
    func connectionEnded() {
        let pending = adding.union(awaitingPermission.map(\.notificationID))
        retracted.formUnion(pending)
        let ids = Array(shown)
        shown = []
        if !ids.isEmpty { center.remove(identifiers: ids) }
    }

    /// At launch: banners an earlier launch showed can no longer be
    /// retracted by the daemon or withdrawn by the app, so none is kept.
    func removeEarlierLaunches() {
        center.removeAll()
    }

    /// The request a notice is shown with.
    static func request(for notice: AppNotice, playSounds: Bool = true) -> UNNotificationRequest {
        let content = UNMutableNotificationContent()
        content.title = notice.title
        if !notice.subtitle.isEmpty { content.subtitle = notice.subtitle }
        content.categoryIdentifier = NotificationCategories.category(for: notice)
        content.threadIdentifier = threadIdentifier(for: notice)
        if !playSounds, soundedActions.contains(notice.action) { content.sound = .default }
        content.userInfo = [
            UserInfoKey.windowID: notice.windowID,
            UserInfoKey.navigable: notice.navigable,
            UserInfoKey.runID: notice.runID,
            UserInfoKey.sessionID: notice.sessionID,
            UserInfoKey.embeddedRuntimeSessionID: notice.embeddedRuntimeSessionID,
        ]
        return UNNotificationRequest(identifier: notice.notificationID, content: content, trigger: nil)
    }

    /// The actions that wait on the operator, whose banners make a sound.
    static let soundedActions: Set<String> = ["permission", "elicitation"]

    /// The thread a notice is grouped under: its runtime session when the
    /// daemon names one, else one thread for profile-wide notices.
    static func threadIdentifier(for notice: AppNotice) -> String {
        if !notice.runtimeSessionID.isEmpty { return "runtime:\(notice.runtimeSessionID)" }
        return "amx"
    }

    enum UserInfoKey {
        static let windowID = "amx_window_id"
        static let navigable = "amx_navigable"
        static let runID = "amx_run_id"
        static let sessionID = "amx_session_id"
        static let embeddedRuntimeSessionID = "amx_embedded_runtime_session_id"
        static let workspaceViewID = "amx_workspace_view_id"
    }

    // MARK: Responses

    /// One banner response: reports it, then hands it to the app.
    func handleResponse(notificationID: String, actionIdentifier: String, userInfo: [AnyHashable: Any]) {
        guard let disposition = NotificationCategories.disposition(forAction: actionIdentifier) else { return }
        if !notificationID.hasPrefix(Self.terminalPrefix), !notificationID.hasPrefix(Self.appPrefix) {
            report(notificationID, disposition, nil)
        }
        onResponse(Response(
            notificationID: notificationID,
            disposition: disposition,
            windowID: userInfo[UserInfoKey.windowID] as? Int ?? 0,
            navigable: userInfo[UserInfoKey.navigable] as? Bool ?? false,
            runID: userInfo[UserInfoKey.runID] as? String ?? "",
            sessionID: userInfo[UserInfoKey.sessionID] as? String ?? "",
            embeddedRuntimeSessionID: userInfo[UserInfoKey.embeddedRuntimeSessionID] as? String ?? "",
            workspaceViewID: userInfo[UserInfoKey.workspaceViewID] as? String ?? ""
        ))
    }

    // MARK: UNUserNotificationCenterDelegate

    /// An accessory app counts as foreground whenever its menu is open; show
    /// the banner regardless, and play its sound when the request has one.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler(Self.foregroundPresentation(for: notification.request.content))
    }

    /// How a notification is shown while the app is in the foreground: always
    /// as a banner and in the list, with a sound only when its content asks
    /// for one (`.sound` is needed for that whatever the content says).
    static func foregroundPresentation(for content: UNNotificationContent) -> UNNotificationPresentationOptions {
        content.sound == nil ? [.banner, .list] : [.banner, .list, .sound]
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        let id = response.notification.request.identifier
        let action = response.actionIdentifier
        let userInfo = response.notification.request.content.userInfo
        schedule { [weak self] in
            self?.handleResponse(notificationID: id, actionIdentifier: action, userInfo: userInfo)
            completionHandler()
        }
    }
}
