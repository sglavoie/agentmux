import UserNotifications
import XCTest
@testable import AgentMux

/// A notification center that records what it was asked and answers only
/// when a test says so.
final class FakeNotificationCenter: NotificationCenterClient {
    var status: UNAuthorizationStatus = .notDetermined
    var categories: Set<UNNotificationCategory> = []
    var added: [UNNotificationRequest] = []
    var removed: [String] = []
    var permissionRequests = 0
    private var permissionCompletions: [(Bool, Error?) -> Void] = []
    private var addCompletions: [String: (Error?) -> Void] = [:]
    /// When set, `add` answers at once with this result.
    var autoAdd: Error?? = .some(nil)

    func authorizationStatus(_ completion: @escaping (UNAuthorizationStatus) -> Void) {
        completion(status)
    }

    func requestAuthorization(_ completion: @escaping (Bool, Error?) -> Void) {
        permissionRequests += 1
        permissionCompletions.append(completion)
    }

    func answerPermission(granted: Bool) {
        status = granted ? .authorized : .denied
        let pending = permissionCompletions
        permissionCompletions = []
        pending.forEach { $0(granted, nil) }
    }

    func setCategories(_ categories: Set<UNNotificationCategory>) {
        self.categories = categories
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        added.append(request)
        if let result = autoAdd {
            completion(result)
        } else {
            addCompletions[request.identifier] = completion
        }
    }

    func finishAdd(_ id: String, error: Error? = nil) {
        addCompletions.removeValue(forKey: id)?(error)
    }

    func remove(identifiers: [String]) {
        removed.append(contentsOf: identifiers)
    }

    var removedAll = 0
    func removeAll() {
        removedAll += 1
    }
}

/// Shared fixture for the notification presenter test classes.
class NotificationPresenterTestCase: XCTestCase {
    struct Report: Equatable {
        let id: String
        let disposition: NotificationDisposition
        let error: String?
    }

    struct AddFailed: LocalizedError {
        var errorDescription: String? { "add failed" }
    }

    var center: FakeNotificationCenter!
    var reports: [Report] = []
    var responses: [NotificationPresenter.Response] = []
    var claims: [NotificationClaim] = []

    override func setUp() {
        super.setUp()
        center = FakeNotificationCenter()
        reports = []
        responses = []
        claims = []
    }

    func presenter(enabled: Bool = true, status: UNAuthorizationStatus = .authorized) -> NotificationPresenter {
        center.status = status
        let presenter = NotificationPresenter(center: center, enabled: enabled, schedule: { $0() })
        presenter.report = { [unowned self] id, disposition, error in
            self.reports.append(Report(id: id, disposition: disposition, error: error))
        }
        presenter.onResponse = { [unowned self] in self.responses.append($0) }
        presenter.onClaimChange = { [unowned self] in self.claims.append($0) }
        presenter.refreshAuthorization()
        return presenter
    }

    let stop = AppNotice(notificationID: "n-1", windowID: 7, navigable: true, title: "API", subtitle: "Stopped",
                                 action: "stop", actions: ["mute", "snooze"])

}
