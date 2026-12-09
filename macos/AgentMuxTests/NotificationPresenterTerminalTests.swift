import UserNotifications
import XCTest
@testable import AgentMux

/// Notices posted by terminals: what is shown, kept, and withdrawn.
final class NotificationPresenterTerminalTests: NotificationPresenterTestCase {
    /// A program's own notification (OSC 9/777) is the app's: shown only when
    /// it can be, never reported to the daemon, and a click on one goes to
    /// the session or view it came from.
    func testATerminalsNotificationIsShownButNeverReported() throws {
        let api = TerminalNotice(title: "t", body: "b", source: "api", origin: .session(runtimeSessionID: "rs-1"))
        XCTAssertEqual(presenter(enabled: false).presentTerminal(api, snoozed: false, muted: false, onScreen: false), .unavailable)
        XCTAssertEqual(presenter(status: .denied).presentTerminal(api, snoozed: false, muted: false, onScreen: false), .unavailable)
        let undecided = presenter(status: .notDetermined)
        XCTAssertEqual(undecided.presentTerminal(api, snoozed: false, muted: false, onScreen: false), .unavailable)
        XCTAssertEqual(center.permissionRequests, 0, "a program does not get to ask for permission")
        XCTAssertEqual(center.added, [])

        let shown = presenter()
        let build = TerminalNotice(title: "Build", body: "done", source: "api — work", origin: .session(runtimeSessionID: "rs-1"))
        let tests = TerminalNotice(title: "", body: "tests passed", source: "Dashboard", origin: .view(id: "dashboard"))
        XCTAssertEqual(shown.presentTerminal(build, snoozed: false, muted: false, onScreen: false), .shown)
        XCTAssertEqual(shown.presentTerminal(tests, snoozed: false, muted: false, onScreen: false), .shown)
        XCTAssertEqual(center.added.count, 2)
        let session = try XCTUnwrap(center.added.first)
        XCTAssertTrue(session.identifier.hasPrefix(NotificationPresenter.terminalPrefix))
        XCTAssertEqual(session.content.title, "Build")
        XCTAssertEqual(session.content.subtitle, "api — work")
        XCTAssertEqual(session.content.body, "done")
        XCTAssertEqual(session.content.threadIdentifier, "runtime:rs-1")
        XCTAssertEqual(session.content.categoryIdentifier, NotificationCategories.plain)
        let view = center.added[1]
        XCTAssertEqual(view.content.title, "Dashboard", "OSC 9 has no title: the source is one")
        XCTAssertEqual(view.content.subtitle, "")
        XCTAssertEqual(view.content.threadIdentifier, "view:dashboard")
        XCTAssertNotEqual(view.identifier, session.identifier)
        XCTAssertEqual(reports, [], "the daemon never hears of it")

        shown.handleResponse(notificationID: session.identifier, actionIdentifier: UNNotificationDefaultActionIdentifier,
                             userInfo: session.content.userInfo)
        XCTAssertEqual(reports, [])
        XCTAssertEqual(responses.last?.embeddedRuntimeSessionID, "rs-1")
        XCTAssertEqual(responses.last?.workspaceViewID, "")
        XCTAssertEqual(responses.last?.disposition, .clicked)

        shown.handleResponse(notificationID: view.identifier, actionIdentifier: UNNotificationDefaultActionIdentifier,
                             userInfo: view.content.userInfo)
        XCTAssertEqual(reports, [])
        XCTAssertEqual(responses.last?.embeddedRuntimeSessionID, "", "a view is never a session")
        XCTAssertEqual(responses.last?.workspaceViewID, "dashboard")
    }

    func testTheAppsOwnNoticeIsShownOnlyWhenAllowedAndNeverReported() throws {
        XCTAssertFalse(presenter(enabled: false).presentApp(title: "Launch failed", body: "x"))
        XCTAssertFalse(presenter(status: .denied).presentApp(title: "Launch failed", body: "x"))
        XCTAssertFalse(presenter(status: .notDetermined).presentApp(title: "Launch failed", body: "x"))
        XCTAssertEqual(center.permissionRequests, 0)
        XCTAssertEqual(center.added, [])

        let shown = presenter()
        XCTAssertTrue(shown.presentApp(title: "Could not launch", body: "work/API: no such profile"))
        let request = try XCTUnwrap(center.added.first)
        XCTAssertTrue(request.identifier.hasPrefix(NotificationPresenter.appPrefix))
        XCTAssertEqual(request.content.title, "Could not launch")
        XCTAssertEqual(request.content.body, "work/API: no such profile")
        XCTAssertEqual(request.content.categoryIdentifier, NotificationCategories.plain)

        shown.handleResponse(notificationID: request.identifier, actionIdentifier: UNNotificationDefaultActionIdentifier,
                             userInfo: request.content.userInfo)
        XCTAssertEqual(reports, [], "the daemon never hears of it")
        XCTAssertEqual(responses.last?.navigable, false)
        XCTAssertEqual(responses.last?.embeddedRuntimeSessionID, "")
    }

    /// A notice the center refuses after `presentApp` said yes still gets
    /// the operator's attention: the caller's fallback runs.
    func testTheAppsOwnNoticeFallsBackWhenTheCenterRefusesIt() {
        let shown = presenter()
        var fallbacks = 0
        center.autoAdd = .some(AddFailed())
        XCTAssertTrue(shown.presentApp(title: "Could not launch", body: "x") { fallbacks += 1 })
        XCTAssertEqual(fallbacks, 1)

        center.autoAdd = .some(nil)
        XCTAssertTrue(shown.presentApp(title: "Could not launch", body: "x") { fallbacks += 1 })
        XCTAssertEqual(fallbacks, 1, "a notice the center took needs no fallback")
        XCTAssertEqual(reports, [], "the daemon never hears of it")
    }

    /// Snooze, mute, and being on screen hold a terminal notice back, as
    /// they do the daemon's.
    func testATerminalsNotificationObeysSnoozeMuteAndTheScreen() {
        let presenter = presenter()
        let notice = TerminalNotice(title: "Build", body: "done", source: "api", origin: .session(runtimeSessionID: "rs-1"))
        XCTAssertEqual(presenter.presentTerminal(notice, snoozed: true, muted: false, onScreen: false), .snoozed)
        XCTAssertEqual(presenter.presentTerminal(notice, snoozed: false, muted: true, onScreen: false), .muted)
        XCTAssertEqual(presenter.presentTerminal(notice, snoozed: false, muted: false, onScreen: true), .onScreen)
        XCTAssertEqual(center.added, [])
        presenter.withdrawTerminal(notice.origin)
        XCTAssertEqual(center.removed, [], "nothing was shown, so nothing is withdrawn")
    }

    /// Showing a session or view withdraws its terminal notices, and only
    /// its own.
    func testShowingASessionOrViewWithdrawsItsTerminalNotices() {
        let presenter = presenter()
        let api = TerminalNotice.Origin.session(runtimeSessionID: "rs-1")
        let web = TerminalNotice.Origin.session(runtimeSessionID: "rs-2")
        let shell = TerminalNotice.Origin.view(id: "shell-1")
        for origin in [api, web, api, shell] {
            presenter.presentTerminal(TerminalNotice(title: "t", body: "b", source: "s", origin: origin), snoozed: false, muted: false, onScreen: false)
        }
        let ids = center.added.map(\.identifier)
        XCTAssertEqual(Set(ids).count, 4, "every notice has its own identifier")

        presenter.withdrawTerminal(api)
        XCTAssertEqual(center.removed, [ids[0], ids[2]])
        presenter.withdrawTerminal(api)
        XCTAssertEqual(center.removed, [ids[0], ids[2]], "withdrawn once")
        presenter.withdrawTerminal(shell)
        XCTAssertEqual(center.removed, [ids[0], ids[2], ids[3]])
        presenter.withdrawTerminal(.view(id: "rs-2"))
        XCTAssertEqual(center.removed.count, 3, "a view is not the session of the same name")
    }

    /// Only the latest terminal notices of a thread are kept: an older one
    /// is removed as a newer one pushes it out, and withdrawal removes the
    /// rest.
    func testOnlyTheLatestTerminalNoticesOfAThreadAreKept() {
        let presenter = presenter()
        let origin = TerminalNotice.Origin.view(id: "shell-1")
        let kept = NotificationPresenter.terminalNoticesKept
        for _ in 0..<(kept + 3) {
            presenter.presentTerminal(TerminalNotice(title: "t", body: "b", source: "s", origin: origin), snoozed: false, muted: false, onScreen: false)
        }
        let ids = center.added.map(\.identifier)
        XCTAssertEqual(center.removed, Array(ids.prefix(3)), "pushed out as newer ones arrive")
        presenter.withdrawTerminal(origin)
        XCTAssertEqual(center.removed, ids, "every notice is removed, each once")
    }

    /// However many notices one session or view raised, showing it leaves
    /// none of them behind, and another's are untouched.
    func testTerminalNoticeOverflowLeavesNothingAfterWithdrawal() {
        let presenter = presenter()
        let api = TerminalNotice.Origin.session(runtimeSessionID: "rs-1")
        let shell = TerminalNotice.Origin.view(id: "shell-1")
        let present = { (origin: TerminalNotice.Origin) in
            _ = presenter.presentTerminal(TerminalNotice(title: "t", body: "b", source: "s", origin: origin), snoozed: false, muted: false, onScreen: false)
        }
        present(shell)
        for _ in 0..<(NotificationPresenter.terminalNoticesKept * 2 + 5) { present(api) }
        present(shell)
        let thread = { (origin: TerminalNotice.Origin) in
            Set(self.center.added.filter { $0.content.threadIdentifier == origin.thread }.map(\.identifier))
        }

        presenter.withdrawTerminal(api)
        let remaining = Set(center.added.map(\.identifier)).subtracting(center.removed)
        XCTAssertTrue(remaining.isDisjoint(with: thread(api)), "no notice of the session shown remains")
        XCTAssertEqual(remaining, thread(shell))
        XCTAssertTrue(Set(center.removed).isDisjoint(with: thread(shell)), "another's notices are untouched")

        presenter.withdrawTerminal(shell)
        XCTAssertEqual(Set(center.removed), Set(center.added.map(\.identifier)))
    }

    /// A terminal notice withdrawn while it is still being added is removed
    /// again once the add finishes, without a word to the daemon, and a
    /// newer notice of the same origin is not taken with it.
    func testTerminalNoticeWithdrawalSurvivesDelayedAdd() throws {
        let presenter = presenter()
        center.autoAdd = nil
        let origin = TerminalNotice.Origin.session(runtimeSessionID: "rs-1")
        let notice = TerminalNotice(title: "Build", body: "done", source: "api", origin: origin)

        XCTAssertEqual(presenter.presentTerminal(notice, snoozed: false, muted: false, onScreen: false), .shown)
        let old = try XCTUnwrap(center.added.last?.identifier)
        presenter.withdrawTerminal(origin)
        XCTAssertEqual(center.removed, [old])

        XCTAssertEqual(presenter.presentTerminal(notice, snoozed: false, muted: false, onScreen: false), .shown)
        let newer = try XCTUnwrap(center.added.last?.identifier)
        XCTAssertNotEqual(newer, old)

        center.finishAdd(old)
        XCTAssertEqual(center.removed, [old, old], "removed again once the center has it")
        center.finishAdd(newer)
        XCTAssertEqual(center.removed, [old, old], "the newer notice of the same origin stays")
        XCTAssertEqual(reports, [], "the daemon never hears of it")

        presenter.withdrawTerminal(origin)
        XCTAssertEqual(center.removed, [old, old, newer])
        XCTAssertEqual(reports, [])

        // A failed add of a withdrawn notice has nothing to remove.
        presenter.presentTerminal(notice, snoozed: false, muted: false, onScreen: false)
        let failed = try XCTUnwrap(center.added.last?.identifier)
        presenter.withdrawTerminal(origin)
        center.finishAdd(failed, error: NSError(domain: "test", code: 1))
        XCTAssertEqual(center.removed, [old, old, newer, failed])
        XCTAssertEqual(reports, [])
    }

    /// The snooze a terminal notice obeys: the daemon's while the feed is
    /// live, else the mirrored one.
    func testTerminalNoticesFollowTheLiveSnoozeElseTheMirroredOne() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        let later = now.addingTimeInterval(3600)
        XCTAssertTrue(AppDelegate.terminalNoticesSnoozed(live: SnoozeState(snoozedUntil: Int64(later.timeIntervalSince1970)), mirrored: nil, now: now))
        XCTAssertTrue(AppDelegate.terminalNoticesSnoozed(live: SnoozeState(indefinite: true), mirrored: nil, now: now))
        XCTAssertFalse(AppDelegate.terminalNoticesSnoozed(live: SnoozeState(), mirrored: later, now: now), "the live state wins")
        XCTAssertFalse(AppDelegate.terminalNoticesSnoozed(live: SnoozeState(snoozedUntil: 10), mirrored: nil, now: now), "run out")
        XCTAssertTrue(AppDelegate.terminalNoticesSnoozed(live: nil, mirrored: later, now: now))
        XCTAssertTrue(AppDelegate.terminalNoticesSnoozed(live: nil, mirrored: .distantFuture, now: now))
        XCTAssertFalse(AppDelegate.terminalNoticesSnoozed(live: nil, mirrored: now.addingTimeInterval(-1), now: now))
        XCTAssertFalse(AppDelegate.terminalNoticesSnoozed(live: nil, mirrored: nil, now: now))
    }

    /// A muted session's terminal notices are held back; a view has no
    /// mute, and a session is found by its runtime session, which is also
    /// how a banner's Mute finds a tmux session.
    func testTerminalNoticesFollowTheirSessionsMute() {
        var muted = CompanionSession()
        muted.runtime = CompanionRuntime(sessionID: "rs-1", backend: "tmux")
        muted.muted = true
        var loud = CompanionSession()
        loud.runtime = CompanionRuntime(sessionID: "rs-2", backend: "tmux")
        let sessions = [muted, loud]
        XCTAssertTrue(AppDelegate.terminalNoticeMuted(.session(runtimeSessionID: "rs-1"), in: sessions))
        XCTAssertFalse(AppDelegate.terminalNoticeMuted(.session(runtimeSessionID: "rs-2"), in: sessions))
        XCTAssertFalse(AppDelegate.terminalNoticeMuted(.session(runtimeSessionID: "rs-9"), in: sessions), "an unlisted session is not muted")
        XCTAssertFalse(AppDelegate.terminalNoticeMuted(.view(id: "rs-1"), in: sessions), "a view is never a session")
        XCTAssertEqual(AppDelegate.session(runtimeSessionID: "rs-2", in: sessions), loud)
        XCTAssertNil(AppDelegate.session(runtimeSessionID: "rs-3", in: sessions))
        XCTAssertNil(AppDelegate.session(runtimeSessionID: "", in: sessions))
    }
}
