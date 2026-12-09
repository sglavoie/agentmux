import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

/// Several real surfaces on one `Ghostty.App`: each runs its own program with
/// its own environment, and each is freed without disturbing the others.
final class GhosttySurfaceLifecycleTests: GhosttySurfaceTestCase {
    // MARK: Ownership and environment

    func testEachSurfaceRunsItsOwnCommandEnvironmentAndDirectory() throws {
        let workA = dir.appendingPathComponent("work a")
        let workB = dir.appendingPathComponent("work-b")
        try FileManager.default.createDirectory(at: workA, withIntermediateDirectories: true)
        try FileManager.default.createDirectory(at: workB, withIntermediateDirectories: true)

        let a = try XCTUnwrap(ghostty.makeSurface(probe("a", in: workA)))
        let b = try XCTUnwrap(ghostty.makeSurface(probe("b", in: workB)))
        XCTAssertEqual(ghostty.surfaces.count, 2)
        XCTAssertFalse(a.surface == b.surface)

        let reportA = try XCTUnwrap(report("a"))
        let reportB = try XCTUnwrap(report("b"))
        XCTAssertNotEqual(reportA.pid, reportB.pid)
        XCTAssertEqual(reportA.mark, "mark of a")
        XCTAssertEqual(reportB.mark, "mark of b")
        XCTAssertEqual(reportA.directory, workA.path)
        XCTAssertEqual(reportB.directory, workB.path)
        // The terminal's own identity is Ghostty's, whatever a caller passed.
        XCTAssertEqual(reportA.term, "xterm-ghostty")
        XCTAssertEqual(reportB.term, "xterm-ghostty")

        a.close()
        b.close()
        waitForExit(reportA.pid, "a")
        waitForExit(reportB.pid, "b")
    }

    func testSurfacesAreDestroyedIndependentlyInAnyOrder() throws {
        let names = ["first", "second", "third", "fourth"]
        var views = try names.map { try XCTUnwrap(ghostty.makeSurface(probe($0))) }
        let pids = try names.map { try XCTUnwrap(report($0)).pid }
        XCTAssertEqual(ghostty.surfaces.count, 4)

        // Middle, last, first: no order is special.
        for (closing, remaining) in [(1, 3), (3, 2), (0, 1)] {
            views[closing].close()
            XCTAssertNil(views[closing].surface)
            XCTAssertEqual(ghostty.surfaces.count, remaining)
            waitForExit(pids[closing], names[closing])
        }
        XCTAssertTrue(isRunning(pids[2]), "the surviving surface's program was disturbed")
        XCTAssertTrue(ghostty.surfaces.first === views[2])
        XCTAssertFalse(views[2].processExited)

        // A new surface after others were freed is as good as the first.
        let late = try XCTUnwrap(ghostty.makeSurface(probe("late")))
        let latePID = try XCTUnwrap(report("late")).pid
        XCTAssertEqual(ghostty.surfaces.count, 2)

        late.close()
        waitForExit(latePID, "late")
        XCTAssertTrue(isRunning(pids[2]))
        views[2].close()
        XCTAssertEqual(ghostty.surfaces.count, 0)
        waitForExit(pids[2], "third")
        views.removeAll()
    }

    func testClosingIsIdempotentAndLeavesAnInertView() throws {
        let window = GhosttyTestWindow.offscreen()
        defer { window.close() }
        let view = try XCTUnwrap(ghostty.makeSurface(probe("solo")))
        window.contentView = view
        let pid = try XCTUnwrap(report("solo")).pid

        view.close()
        view.close()
        XCTAssertNil(view.surface)
        XCTAssertTrue(view.processExited)
        XCTAssertFalse(view.acceptsFirstResponder)
        XCTAssertFalse(view.focused)
        XCTAssertEqual(ghostty.surfaces.count, 0)
        waitForExit(pid, "solo")

        // Everything a window still sends a closed view is ignored.
        window.setContentSize(NSSize(width: 300, height: 200))
        view.viewDidChangeBackingProperties()
        window.reportsKey = true
        XCTAssertFalse(view.focused)
        XCTAssertFalse(view.performBindingAction("select_all"))
        XCTAssertTrue(view.registeredDraggedTypes.isEmpty)
        window.contentView = nil
    }

    func testReleasingAViewFreesItsSurface() throws {
        weak var released: Ghostty.SurfaceView?
        var pid: pid_t = 0
        try autoreleasepool {
            let view = try XCTUnwrap(ghostty.makeSurface(probe("released")))
            released = view
            pid = try XCTUnwrap(report("released")).pid
        }
        ghosttyWait("the view to be released") { released == nil }
        XCTAssertEqual(ghostty.surfaces.count, 0)
        waitForExit(pid, "released")
    }

    func testAnAppOutlivesEverySurfaceMadeFromIt() throws {
        var app: Ghostty.App? = Ghostty.App { Ghostty.Config(userConfig: nil) }
        weak let weakApp = app
        let view = try XCTUnwrap(app?.makeSurface(probe("orphan")))
        let pid = try XCTUnwrap(report("orphan")).pid

        app = nil
        XCTAssertNotNil(weakApp, "the app was freed under a live surface")
        XCTAssertNotNil(view.surface)
        XCTAssertTrue(isRunning(pid))
        XCTAssertEqual(ghostty_surface_size(try XCTUnwrap(view.surface)).columns > 0, true)

        view.close()
        waitForExit(pid, "orphan")
        ghosttyWait("the app to be freed") { weakApp == nil }
    }

    func testShutdownClosesEverySurfaceAndRefusesNewOnes() throws {
        let views = try ["x", "y", "z"].map { try XCTUnwrap(ghostty.makeSurface(probe($0))) }
        let pids = try ["x", "y", "z"].map { try XCTUnwrap(report($0)).pid }

        ghostty.shutdown()
        XCTAssertTrue(views.allSatisfy { $0.surface == nil })
        XCTAssertEqual(ghostty.surfaces.count, 0)
        XCTAssertNil(ghostty.app)
        XCTAssertNil(ghostty.makeSurface(probe("after")))
        XCTAssertFalse(ghostty.reloadConfig())
        for (pid, name) in zip(pids, ["x", "y", "z"]) {
            waitForExit(pid, name)
        }
        ghostty.shutdown()
    }

    // MARK: Configuration reload

    func testAReloadReachesEverySurface() throws {
        let cat = Ghostty.SurfaceConfiguration(program: URL(fileURLWithPath: "/bin/cat"))
        let a = try XCTUnwrap(ghostty.makeSurface(cat))
        let b = try XCTUnwrap(ghostty.makeSurface(cat))
        func cellWidth(_ view: Ghostty.SurfaceView) throws -> UInt32 {
            ghostty_surface_size(try XCTUnwrap(view.surface)).cell_width_px
        }
        let before = (try cellWidth(a), try cellWidth(b))
        XCTAssertEqual(before.0, before.1)

        overrides.fontSize = 28
        XCTAssertTrue(ghostty.reloadConfig())
        XCTAssertEqual(ghostty.config.get("font-size", as: Float.self, initial: 0), 28)
        XCTAssertGreaterThan(try cellWidth(a), before.0)
        XCTAssertEqual(try cellWidth(a), try cellWidth(b))

        // A surface made after the reload starts from the new configuration.
        let c = try XCTUnwrap(ghostty.makeSurface(cat))
        XCTAssertEqual(try cellWidth(c), try cellWidth(a))

        // A config that cannot be built leaves the current one applied.
        let broken = Ghostty.App { Ghostty.Config(userConfig: nil) }
        broken.shutdown()
        XCTAssertFalse(broken.reloadConfig())
        [a, b, c].forEach { $0.close() }
    }

    /// A theme picked in Settings recolors open surfaces without touching
    /// their zoom.
    func testAThemeReloadKeepsEachSurfacesZoom() throws {
        let cat = Ghostty.SurfaceConfiguration(program: URL(fileURLWithPath: "/bin/cat"))
        let view = try XCTUnwrap(ghostty.makeSurface(cat))
        defer { view.close() }
        XCTAssertTrue(view.performBindingAction("increase_font_size:6"))
        let zoomed = ghostty_surface_size(try XCTUnwrap(view.surface)).cell_width_px

        overrides.theme = "Catppuccin Mocha"
        XCTAssertTrue(ghostty.reloadConfig())
        XCTAssertEqual(ghostty.config.diagnostics, [])
        let background = try XCTUnwrap(ghostty.config.get("background", as: ghostty_config_color_s.self, initial: .init()))
        XCTAssertEqual([background.r, background.g, background.b], [0x1E, 0x1E, 0x2E])
        XCTAssertEqual(ghostty_surface_size(try XCTUnwrap(view.surface)).cell_width_px, zoomed)
    }

}
