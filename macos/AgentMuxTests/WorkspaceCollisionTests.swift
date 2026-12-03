import XCTest
@testable import AgentMux

/// The collision radar as the workspace shows it: decoding, the sidebar's
/// short note and tooltip, and the inspector's Collisions section.
@MainActor
final class WorkspaceCollisionTests: XCTestCase {
    typealias F = WorkspaceFixture

    private let wire = #"""
    {"collisions":[
      {"path":"/Users/me/repo/internal/daemon/a.go","at":1000,
       "peers":[{"window_id":9,"runtime_session_id":"rs-b","title":"api 🐙","at":990}]},
      {"path":"/repo/b.go","at":900,"peers":[{"window_id":9,"at":900},{"window_id":10,"title":"web","at":800}]}
    ]}
    """#

    func testCollisionsDecodeLeniently() throws {
        let decoded = try JSONDecoder().decode(CompanionSession.self, from: Data(wire.utf8))
        XCTAssertEqual(decoded.collisions.count, 2)
        XCTAssertEqual(decoded.collisions[0].peers, [EditCollision.Peer(runtimeSessionID: "rs-b", title: "api 🐙", at: 990)])
        XCTAssertEqual(decoded.collisions[0].shortPath, "…/internal/daemon/a.go")
        XCTAssertEqual(decoded.collisions[0].summary, "⚠ …/internal/daemon/a.go · also api 🐙")
        XCTAssertEqual(decoded.collisions[1].shortPath, "/repo/b.go")
        XCTAssertEqual(decoded.collisions[1].peerNames, "another session, web")
        XCTAssertEqual(try JSONDecoder().decode(CompanionSession.self, from: Data("{}".utf8)).collisions, [])
        let malformed = try JSONDecoder().decode(CompanionSession.self, from: Data(#"{"collisions":"no"}"#.utf8))
        XCTAssertEqual(malformed.collisions, [], "a malformed field must not drop the session")
    }

    func testSidebarNotesSharedFilesAndTooltipNamesThem() throws {
        let decoded = try JSONDecoder().decode(CompanionSession.self, from: Data(wire.utf8))
        let now = Date(timeIntervalSince1970: 1095)
        var session = F.tmux(1, project: "api", icon: "bolt", changedAtMS: 1094000)
        session.busySinceAt = 1000
        session.activeTool = "Edit"
        session.collisions = decoded.collisions
        var row = WorkspaceSidebar.row(session, now: now, glyphs: .fallback)
        XCTAssertEqual(row.sidebarDetail, "Edit · 1:35 · ⚠ 2 shared files")
        XCTAssertTrue(row.toolTip.contains("⚠ …/internal/daemon/a.go · also api 🐙"), row.toolTip)

        session.iconState = "stop"
        session.collisions = [decoded.collisions[1]]
        row = WorkspaceSidebar.row(session, now: now, glyphs: .fallback)
        XCTAssertTrue(row.sidebarDetail.hasSuffix(" · ⚠ 1 shared file"), row.sidebarDetail)

        session.collisions = []
        row = WorkspaceSidebar.row(session, now: now, glyphs: .fallback)
        XCTAssertFalse(row.sidebarDetail.contains("⚠"), row.sidebarDetail)
    }

    func testInspectorListsEachSharedFile() throws {
        let decoded = try JSONDecoder().decode(CompanionSession.self, from: Data(wire.utf8))
        var session = F.tmux(1, project: "api", icon: "stop")
        session.collisions = decoded.collisions
        let inspection = WorkspaceInspector.inspection(session, glyphs: .fallback)
        let section = try XCTUnwrap(inspection.sections.first { $0.title == "Collisions" })
        XCTAssertEqual(section.fields, [
            WorkspaceInspection.Field(label: "Also api 🐙", value: "/Users/me/repo/internal/daemon/a.go", copies: true),
            WorkspaceInspection.Field(label: "Also another session, web", value: "/repo/b.go", copies: true),
        ])
        session.collisions = []
        XCTAssertNil(WorkspaceInspector.inspection(session, glyphs: .fallback).sections.first { $0.title == "Collisions" })
    }
}
