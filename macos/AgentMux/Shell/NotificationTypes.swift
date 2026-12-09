import Foundation
import UserNotifications

/// `notification.AppNotice`: one notification frame's payload. It carries
/// what a banner shows and what the app reports back, never the event that
/// caused it.
struct AppNotice: Decodable, Equatable {
    var notificationID = ""
    var windowID = 0
    /// Whether a click can focus a pane; profile-wide notices have none.
    var navigable = false
    var title = ""
    var subtitle = ""
    /// The daemon's notification action (`stop`, `permission`, `elicitation`, …).
    var action = ""
    var runID = ""
    var sessionID = ""
    /// The runtime session the notice is about, when the daemon names one.
    var runtimeSessionID = ""
    /// The backend hosting the runtime session.
    var backend = ""
    /// What the notice offers besides its click: `mute`, `snooze`, `answer`.
    var actions: [String] = []

    enum CodingKeys: String, CodingKey {
        case notificationID = "notification_id"
        case windowID = "window_id"
        case navigable, title, subtitle, action
        case runID = "run_id"
        case sessionID = "session_id"
        case runtimeSessionID = "runtime_session_id"
        case backend, actions
    }

    init(notificationID: String, windowID: Int = 0, navigable: Bool = false, title: String = "", subtitle: String = "",
         action: String = "", runID: String = "", sessionID: String = "", actions: [String] = []) {
        self.notificationID = notificationID
        self.windowID = windowID
        self.navigable = navigable
        self.title = title
        self.subtitle = subtitle
        self.action = action
        self.runID = runID
        self.sessionID = sessionID
        self.actions = actions
    }

    func namingTask(from sessions: [CompanionSession]) -> Self {
        guard !embeddedRuntimeSessionID.isEmpty,
              let session = sessions.first(where: { $0.embeddedRuntimeSessionID == embeddedRuntimeSessionID }),
              !session.name.isEmpty else { return self }
        var notice = self
        notice.title = session.name
        notice.subtitle = [session.project, title, subtitle].filter { !$0.isEmpty }.joined(separator: " · ")
        return notice
    }

    /// The runtime session whose terminal a click shows in the workspace.
    var embeddedRuntimeSessionID: String {
        backend == CompanionRuntime.tmuxBackend ? runtimeSessionID : ""
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        notificationID = c.lenient(.notificationID, "")
        windowID = c.lenient(.windowID, 0)
        navigable = c.lenient(.navigable, false)
        title = c.lenient(.title, "")
        subtitle = c.lenient(.subtitle, "")
        action = c.lenient(.action, "")
        runID = c.lenient(.runID, "")
        sessionID = c.lenient(.sessionID, "")
        runtimeSessionID = c.lenient(.runtimeSessionID, "")
        backend = c.lenient(.backend, "")
        actions = c.lenient(.actions, [])
    }
}

/// The dispositions the app reports in `notification_disposition`
/// (`protocol.CompanionDispositions`).
enum NotificationDisposition: String, Equatable {
    case delivered
    case clicked
    case dismissed
    case actionMute = "action_mute"
    case actionSnooze = "action_snooze"
    case actionAnswer = "action_answer"
    case actionRespond = "action_respond"
    case failed
}

/// The notification categories the app registers, and which one a notice
/// is shown under. A category's actions are fixed when it is registered, so
/// there is one per set of actions the daemon offers; a notice never shows an
/// action the daemon did not offer it. Every category asks for
/// `customDismissAction`, which is what makes a dismissal reach the app.
enum NotificationCategories {
    /// A session notice: Mute Session, Snooze All for 1 Hour.
    static let session = "amx.session"
    /// A notice with no session to mute (a profile-wide one): Snooze All for
    /// 1 Hour.
    static let sessionSnoozeOnly = "amx.session.snooze"
    /// An ASL question: Answer…, then the session actions it was offered.
    static let asl = "amx.asl"
    static let aslSnoozeOnly = "amx.asl.snooze"
    /// A permission prompt of a session `amx send` can write to: Answer…,
    /// which shows the session's screen before any key can be pressed.
    static let prompt = "amx.prompt"
    /// A permission prompt anywhere else, or anything offering no action: the
    /// operator must look at the pane, so the banner offers nothing but its
    /// click.
    static let plain = "amx.plain"

    /// Action identifiers, as the delegate sees them.
    static let muteAction = "amx.mute"
    static let snoozeAction = "amx.snooze"
    static let answerAction = "amx.answer"
    static let respondAction = "amx.respond"

    /// The daemon's offer names (`protocol.NotificationAction*`).
    static let offerMute = "mute"
    static let offerSnooze = "snooze"
    static let offerAnswer = "answer"
    static let offerRespond = "respond"

    struct Action: Equatable {
        let identifier: String
        let title: String
        let foreground: Bool
    }

    static let mute = Action(identifier: muteAction, title: "Mute Session", foreground: false)
    static let snooze = Action(identifier: snoozeAction, title: "Snooze All for 1 Hour", foreground: false)
    static let answer = Action(identifier: answerAction, title: "Answer…", foreground: true)
    static let respond = Action(identifier: respondAction, title: "Answer…", foreground: true)

    /// Every category and its actions, in display order.
    static let all: [(identifier: String, actions: [Action])] = [
        (session, [mute, snooze]),
        (sessionSnoozeOnly, [snooze]),
        (asl, [answer, mute, snooze]),
        (aslSnoozeOnly, [answer, snooze]),
        (prompt, [respond]),
        (plain, []),
    ]

    /// The category a notice is shown under. A permission notice gets at most
    /// Answer…, and only when that was offered for a session the workspace
    /// embeds; nothing else it was offered is shown. Otherwise the offer
    /// decides, and an offer this app has no category for degrades to fewer
    /// actions, never to an action that was not offered.
    static func category(for notice: AppNotice) -> String {
        let offered = Set(notice.actions)
        guard notice.action != "permission" else {
            return offered.contains(offerRespond) && !notice.embeddedRuntimeSessionID.isEmpty ? prompt : plain
        }
        let mute = offered.contains(offerMute)
        let snooze = offered.contains(offerSnooze)
        if offered.contains(offerAnswer) {
            if mute && snooze { return asl }
            if snooze { return aslSnoozeOnly }
            return plain
        }
        if mute && snooze { return session }
        if snooze { return sessionSnoozeOnly }
        return plain
    }

    /// The disposition a banner response reports; nil for an identifier the
    /// app never registered.
    static func disposition(forAction identifier: String) -> NotificationDisposition? {
        switch identifier {
        case UNNotificationDefaultActionIdentifier: return .clicked
        case UNNotificationDismissActionIdentifier: return .dismissed
        case muteAction: return .actionMute
        case snoozeAction: return .actionSnooze
        case answerAction: return .actionAnswer
        case respondAction: return .actionRespond
        default: return nil
        }
    }

    static func unCategories() -> Set<UNNotificationCategory> {
        Set(all.map { entry in
            UNNotificationCategory(
                identifier: entry.identifier,
                actions: entry.actions.map { action in
                    UNNotificationAction(identifier: action.identifier, title: action.title,
                                         options: action.foreground ? [.foreground] : [])
                },
                intentIdentifiers: [],
                options: [.customDismissAction]
            )
        })
    }
}

/// Whether the app may show notifications, as far as the presenter cares.
enum NotificationAuthorization: Equatable {
    /// Never asked: the first notification frame asks.
    case notDetermined
    case authorized
    case denied

    init(_ status: UNAuthorizationStatus) {
        switch status {
        case .authorized, .provisional, .ephemeral: self = .authorized
        case .notDetermined: self = .notDetermined
        case .denied: self = .denied
        @unknown default: self = .denied
        }
    }
}

/// What the app tells subscribe about the notification backend role.
struct NotificationClaim: Equatable {
    var backend = false
    var authorized = false

    /// The app claims the role while `amxUseAppNotifications` is on and it is
    /// authorized, or has never been asked. The daemon sends frames only to a
    /// claimant that says it is authorized, and permission is requested on the
    /// first frame rather than at launch, so a never-asked app has to claim to
    /// be asked at all. That first notification may still end on Alerter: the
    /// daemon waits only 3s for `delivered`, and a denial reports `failed`.
    static func of(enabled: Bool, authorization: NotificationAuthorization) -> NotificationClaim {
        let claims = enabled && authorization != .denied
        return NotificationClaim(backend: claims, authorized: claims)
    }
}

/// The part of `UNUserNotificationCenter` the presenter uses, so tests can
/// drive it with a fake. Completions may arrive on any thread.
protocol NotificationCenterClient: AnyObject {
    func authorizationStatus(_ completion: @escaping (UNAuthorizationStatus) -> Void)
    func requestAuthorization(_ completion: @escaping (Bool, Error?) -> Void)
    func setCategories(_ categories: Set<UNNotificationCategory>)
    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void)
    func remove(identifiers: [String])
    /// Removes every banner the app has shown, from this launch or an
    /// earlier one.
    func removeAll()
}

/// The real center.
final class SystemNotificationCenter: NotificationCenterClient {
    let center: UNUserNotificationCenter
    static let authorizationOptions: UNAuthorizationOptions = [.alert, .sound, .badge]

    init(center: UNUserNotificationCenter = .current()) {
        self.center = center
    }

    func authorizationStatus(_ completion: @escaping (UNAuthorizationStatus) -> Void) {
        center.getNotificationSettings { [self] settings in
            // Earlier builds registered only banners and sound. Register the
            // new badge capability for those installs, without overriding a
            // user who disabled badges or denied notifications.
            if settings.authorizationStatus == .authorized, settings.badgeSetting == .notSupported {
                requestAuthorization { _, _ in completion(settings.authorizationStatus) }
            } else {
                completion(settings.authorizationStatus)
            }
        }
    }

    func requestAuthorization(_ completion: @escaping (Bool, Error?) -> Void) {
        center.requestAuthorization(options: Self.authorizationOptions, completionHandler: completion)
    }

    func setCategories(_ categories: Set<UNNotificationCategory>) {
        center.setNotificationCategories(categories)
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        center.add(request, withCompletionHandler: completion)
    }

    func remove(identifiers: [String]) {
        center.removeDeliveredNotifications(withIdentifiers: identifiers)
        center.removePendingNotificationRequests(withIdentifiers: identifiers)
    }

    func removeAll() {
        center.removeAllDeliveredNotifications()
        center.removeAllPendingNotificationRequests()
    }
}

/// A desktop notification a program in one of the workspace's terminals
/// asked for (OSC 9 or 777). The app's own: the daemon never hears of it.
struct TerminalNotice: Equatable {
    /// The terminal it came from: a session's, or a utility view's. A view
    /// is never a session; its notices are navigation only.
    enum Origin: Hashable {
        case session(runtimeSessionID: String)
        case view(id: String)

        /// The banner thread, and what its notices are withdrawn by.
        var thread: String {
            switch self {
            case let .session(id): return "runtime:\(id)"
            case let .view(id): return "view:\(id)"
            }
        }
    }

    var title: String
    var body: String
    /// What titles it: the session's name or the view's title.
    var source: String
    var origin: Origin
}

/// What became of a terminal notice.
enum TerminalOutcome: Equatable {
    case shown
    /// App notifications are off, or not allowed.
    case unavailable
    case snoozed
    case muted
    /// What it came from is in the pane of the key workspace window.
    case onScreen
}
