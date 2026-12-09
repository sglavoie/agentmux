import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

extension GhosttySurfaceTests {
    func testFramebufferTracksTheViewInBackingPixels() throws {
        let backing = view.convertToBacking(view.bounds.size)
        let size = try surfaceSize()
        XCTAssertEqual(size.width_px, UInt32(backing.width))
        XCTAssertEqual(size.height_px, UInt32(backing.height))
        XCTAssertGreaterThan(size.columns, 0)
        XCTAssertGreaterThan(size.rows, 0)
    }

    func testResizeChangesTheGridBothWays() throws {
        let initial = try surfaceSize()

        window.setContentSize(NSSize(width: 400, height: 250))
        let smaller = try surfaceSize()
        XCTAssertLessThan(smaller.columns, initial.columns)
        XCTAssertLessThan(smaller.rows, initial.rows)
        XCTAssertEqual(smaller.width_px, UInt32(view.convertToBacking(view.bounds.size).width))

        window.setContentSize(NSSize(width: 800, height: 500))
        let restored = try surfaceSize()
        XCTAssertEqual(restored.columns, initial.columns)
        XCTAssertEqual(restored.rows, initial.rows)
    }

    /// The display's scale reaches the layer and the framebuffer stays the
    /// view's size in that display's pixels.
    func testBackingChangeKeepsTheFramebufferAtTheDisplaysScale() throws {
        let before = try surfaceSize()
        view.viewDidChangeBackingProperties()
        let after = try surfaceSize()
        XCTAssertEqual(after.width_px, before.width_px)
        XCTAssertEqual(after.height_px, before.height_px)
        XCTAssertEqual(view.layer?.contentsScale, window.backingScaleFactor)
        XCTAssertEqual(after.width_px, UInt32((view.bounds.width * window.backingScaleFactor).rounded(.down)))
    }

    func testRendererInstallsItsOwnLayer() {
        XCTAssertTrue(view.wantsLayer)
        XCTAssertNotNil(view.layer)
    }

    func testFocusFollowsFirstResponderInTheKeyWindow() {
        // Not key: first responder alone is not focus.
        XCTAssertTrue(window.makeFirstResponder(view))
        XCTAssertFalse(view.focused)

        window.reportsKey = true
        XCTAssertTrue(view.focused)
        window.reportsKey = false
        XCTAssertFalse(view.focused)

        window.reportsKey = true
        XCTAssertTrue(view.focused)
        XCTAssertTrue(window.makeFirstResponder(nil))
        XCTAssertFalse(view.focused)
    }

    func testPixelSizeRoundsDownAndNeverReachesZero() {
        XCTAssertTrue(Ghostty.SurfaceView.pixelSize(CGSize(width: 1601.7, height: 999.2)) == (1601, 999))
        XCTAssertTrue(Ghostty.SurfaceView.pixelSize(.zero) == (1, 1))
        XCTAssertTrue(Ghostty.SurfaceView.pixelSize(CGSize(width: -4, height: 0.5)) == (1, 1))
    }

    func testColorSchemeFollowsTheAppearance() throws {
        let dark = try XCTUnwrap(NSAppearance(named: .darkAqua))
        let light = try XCTUnwrap(NSAppearance(named: .aqua))
        XCTAssertEqual(Ghostty.colorScheme(for: dark), GHOSTTY_COLOR_SCHEME_DARK)
        XCTAssertEqual(Ghostty.colorScheme(for: light), GHOSTTY_COLOR_SCHEME_LIGHT)
    }

    func testDisplayIDComesFromTheScreenNumber() throws {
        let screen = try XCTUnwrap(NSScreen.main)
        XCTAssertEqual(Ghostty.SurfaceView.displayID(of: screen), CGMainDisplayID())
    }
}
