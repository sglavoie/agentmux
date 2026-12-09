import AppKit
import XCTest
@testable import AgentMux

/// Shared fixture for the workspace inspector test classes.
@MainActor
class WorkspaceInspectorTestCase: XCTestCase {
    typealias F = WorkspaceFixture
    var app: FakeWorkspaceApp!
    var workspace: WorkspaceWindowController!
    let now = Date(timeIntervalSince1970: 600)

    var sessions: [CompanionSession] {
        var rows = [
            F.tmux(1, project: "api", profile: "work"),
            F.tmux(2, project: "api", profile: "personal", icon: "stop", attention: true, changedAtMS: 300_000),
            F.tmux(4, project: "web", icon: "key", attention: true, changedAtMS: 60_000),
        ]
        rows[1].unseen = true
        return rows
    }

    override func setUp() async throws {
        app = FakeWorkspaceApp()
        workspace = WorkspaceWindowController(delegate: app, glyphs: .fallback, now: { [now] in now })
        app.store.onChange = { [weak self] in self?.workspace.refresh() }
        workspace.openForTesting()
    }

    override func tearDown() async throws {
        workspace.window.close()
        workspace = nil
        app = nil
    }

    func loadGroupedSessions() {
        app.workspaceProjects = [
            ProjectEntry(profile: "work", title: "api", groups: ["work"]),
            ProjectEntry(profile: "personal", title: "api", groups: ["personal"]),
            ProjectEntry(profile: "work", title: "web", groups: ["work"]),
            ProjectEntry(profile: "work", title: "offline", groups: ["empty"]),
        ]
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorCollapsed(false)
    }

}
