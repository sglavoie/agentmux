import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

/// Focus, visibility, scale, and a terminal's own buffer state.
final class GhosttySurfaceFocusTests: GhosttySurfaceTestCase {
    // MARK: Focus, visibility, scale

    func testOnlyTheFirstResponderOfTheKeyWindowIsFocused() throws {
        let cat = Ghostty.SurfaceConfiguration(program: URL(fileURLWithPath: "/bin/cat"))
        let window = GhosttyTestWindow.offscreen()
        defer { window.close() }
        let container = NSView(frame: NSRect(x: 0, y: 0, width: 800, height: 500))
        window.contentView = container
        let left = try XCTUnwrap(ghostty.makeSurface(cat))
        let right = try XCTUnwrap(ghostty.makeSurface(cat))
        left.frame = NSRect(x: 0, y: 0, width: 400, height: 500)
        right.frame = NSRect(x: 400, y: 0, width: 400, height: 500)
        container.addSubview(left)
        container.addSubview(right)
        window.reportsKey = true

        XCTAssertTrue(window.makeFirstResponder(left))
        XCTAssertEqual([left.focused, right.focused], [true, false])
        XCTAssertTrue(window.makeFirstResponder(right))
        XCTAssertEqual([left.focused, right.focused], [false, true])

        window.reportsKey = false
        XCTAssertEqual([left.focused, right.focused], [false, false])
        window.reportsKey = true
        XCTAssertEqual([left.focused, right.focused], [false, true])

        // Another window's key change is not this surface's.
        let other = GhosttyTestWindow.offscreen()
        defer { other.close() }
        other.reportsKey = true
        other.reportsKey = false
        XCTAssertEqual([left.focused, right.focused], [false, true])

        // Leaving the window gives focus up.
        right.removeFromSuperview()
        XCTAssertFalse(right.focused)

        // Each sizes to its own frame.
        let leftSize = ghostty_surface_size(try XCTUnwrap(left.surface))
        XCTAssertEqual(leftSize.width_px, UInt32(left.convertToBacking(left.bounds.size).width))

        window.contentView = nil
        left.close()
        right.close()
    }

    func testAHiddenOrDetachedSurfaceStopsRendering() throws {
        let cat = Ghostty.SurfaceConfiguration(program: URL(fileURLWithPath: "/bin/cat"))
        let window = GhosttyTestWindow.offscreen()
        defer { window.close() }
        let container = NSView(frame: NSRect(x: 0, y: 0, width: 800, height: 500))
        window.contentView = container
        let view = try XCTUnwrap(ghostty.makeSurface(cat))
        container.addSubview(view)
        let windowVisible = window.occlusionState.contains(.visible)
        XCTAssertEqual(view.visible, windowVisible)

        view.isHidden = true
        XCTAssertFalse(view.visible)
        view.isHidden = false
        XCTAssertEqual(view.visible, windowVisible)

        // Hiding an ancestor hides the terminal with it.
        container.isHidden = true
        XCTAssertFalse(view.visible)
        container.isHidden = false
        XCTAssertEqual(view.visible, windowVisible)

        view.removeFromSuperview()
        XCTAssertFalse(view.visible)
        // The terminal keeps running unseen.
        XCTAssertFalse(view.processExited)
        view.close()
    }

    /// A search, the scrollbar, and progress reach the delegate of a
    /// terminal holding its own history; a session's viewer of the tmux
    /// server refuses the first two, whose history is the server's.
    func testSearchScrollbarAndProgressAreReportedForATerminalsOwnBuffer() throws {
        let cat = Ghostty.SurfaceConfiguration(program: URL(fileURLWithPath: "/bin/cat"))
        let utility = try XCTUnwrap(ghostty.makeSurface(cat))
        var server = cat
        server.scrollback = .server
        let viewer = try XCTUnwrap(ghostty.makeSurface(server))
        let events = SurfaceEvents()
        let viewerEvents = SurfaceEvents()
        utility.delegate = events
        viewer.delegate = viewerEvents
        let app = try XCTUnwrap(ghostty.app)

        var action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_START_SEARCH
        try "needle".withCString { needle in
            action.action.start_search = ghostty_action_start_search_s(needle: needle)
            XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
            XCTAssertFalse(Ghostty.App.action(app, target: try surfaceTarget(viewer), action: action),
                           "a session's search is the server's")
        }
        action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_SEARCH_TOTAL
        action.action.search_total = ghostty_action_search_total_s(total: 12)
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_SEARCH_SELECTED
        action.action.search_selected = ghostty_action_search_selected_s(selected: -1)
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_END_SEARCH
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        ghosttyWait("the search") { events.searches.count == 4 }
        XCTAssertEqual(events.searches, [.started(needle: "needle"), .total(12), .selected(nil), .ended])

        action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_SCROLLBAR
        action.action.scrollbar = ghostty_action_scrollbar_s(total: 100, offset: 40, len: 24)
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        XCTAssertFalse(Ghostty.App.action(app, target: try surfaceTarget(viewer), action: action))
        let scrollbar = Ghostty.Scrollbar(total: 100, offset: 40, len: 24)
        // The renderer reports the terminal's own as well.
        ghosttyWait("the scrollbar") { events.scrollbars.contains(scrollbar) }
        let other = Ghostty.Scrollbar(total: 7, offset: 1, len: 2)
        let reported = events.scrollbars.count
        utility.setScrollbar(other)
        utility.setScrollbar(other)
        XCTAssertEqual(events.scrollbars.count, reported + 1, "reported once per change")

        action = ghostty_action_s()
        action.tag = GHOSTTY_ACTION_PROGRESS_REPORT
        action.action.progress_report = ghostty_action_progress_report_s(state: GHOSTTY_PROGRESS_STATE_SET, progress: 45)
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        ghosttyWait("the progress") { utility.progress != nil }
        action.action.progress_report = ghostty_action_progress_report_s(state: GHOSTTY_PROGRESS_STATE_REMOVE, progress: -1)
        XCTAssertTrue(Ghostty.App.action(app, target: try surfaceTarget(utility), action: action))
        ghosttyWait("the progress removed") { utility.progress == nil }
        XCTAssertEqual(events.progress, [Ghostty.Progress(state: .normal, percent: 45), nil])

        XCTAssertTrue(viewerEvents.searches.isEmpty)
        XCTAssertTrue(viewerEvents.scrollbars.isEmpty)
        utility.close()
        viewer.close()
    }

}
