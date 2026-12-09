import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

extension GhosttySurfaceTests {
    /// A new default zoom reaches a zoomed surface only through the reset
    /// that follows the reload.
    func testReloadedFontSizeAppliesToAZoomedSurfaceOnReset() throws {
        window.contentView = nil
        view = nil
        ghostty.shutdown()
        var overrides = Ghostty.ConfigOverrides()
        ghostty = Ghostty.App { Ghostty.Config(userConfig: nil, overrides: overrides) }
        view = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        window.contentView = view
        let initial = try surfaceSize().cell_width_px

        XCTAssertTrue(view.performBindingAction("increase_font_size:20"))
        let zoomed = try surfaceSize().cell_width_px
        XCTAssertGreaterThan(zoomed, initial)

        overrides.fontSize = 20
        XCTAssertTrue(ghostty.reloadConfig())
        XCTAssertEqual(ghostty.config.get("font-size", as: Float.self, initial: 0), 20)
        XCTAssertEqual(try surfaceSize().cell_width_px, zoomed, "a reload keeps a manual zoom")

        XCTAssertTrue(view.performBindingAction("reset_font_size"))
        let reset = try surfaceSize().cell_width_px
        XCTAssertGreaterThan(reset, initial)
        XCTAssertLessThan(reset, zoomed)
    }

    func testDefaultZoomChangeResetsVisibleAndHiddenSurfacesAndNewSurfacesInheritIt() throws {
        window.contentView = nil
        view = nil
        ghostty.shutdown()
        var overrides = Ghostty.ConfigOverrides(fontSize: 14)
        ghostty = Ghostty.App { Ghostty.Config(userConfig: nil, overrides: overrides) }
        view = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        window.contentView = view
        let hidden = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        defer { hidden.close() }
        let initial = try surfaceSize().cell_width_px
        view.performBindingAction("increase_font_size:20")
        hidden.performBindingAction("increase_font_size:10")

        overrides.fontSize = 22
        XCTAssertTrue(ghostty.reloadConfig(resetFontSize: true))
        let reset = try surfaceSize().cell_width_px
        XCTAssertGreaterThan(reset, initial)
        let hiddenSize = ghostty_surface_size(try XCTUnwrap(hidden.surface))
        XCTAssertEqual(hiddenSize.cell_width_px, reset)

        let fresh = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        defer { fresh.close() }
        XCTAssertEqual(ghostty_surface_size(try XCTUnwrap(fresh.surface)).cell_width_px, reset)

        view.zoomIn(nil)
        view.resetZoom(nil)
        XCTAssertEqual(try surfaceSize().cell_width_px, reset, "⌘⇧- uses the saved default")
        overrides.fontSize = nil
        XCTAssertTrue(ghostty.reloadConfig(resetFontSize: true))
        XCTAssertLessThan(try surfaceSize().cell_width_px, reset, "Reset restores the config's font size")
    }

    /// The colour Ghostty last drew at a surface's top-left corner (its
    /// padding, so always the background), read from the IOSurface its Metal
    /// renderer presents in the view's layer; nil until a frame is there.
    private func renderedCorner(_ view: Ghostty.SurfaceView) -> [Int]? {
        guard let surface = view.surface else { return nil }
        ghostty_surface_draw(surface)
        guard let contents = view.layer?.contents, CFGetTypeID(contents as CFTypeRef) == IOSurfaceGetTypeID() else { return nil }
        let io = contents as! IOSurfaceRef
        guard IOSurfaceGetWidth(io) > 4, IOSurfaceGetHeight(io) > 4,
              IOSurfaceLock(io, .readOnly, nil) == kIOReturnSuccess else { return nil }
        defer { IOSurfaceUnlock(io, .readOnly, nil) }
        let row = IOSurfaceGetBaseAddress(io).advanced(by: 2 * IOSurfaceGetBytesPerRow(io))
        let bgra = row.advanced(by: 2 * 4).assumingMemoryBound(to: UInt8.self)
        return [Int(bgra[2]), Int(bgra[1]), Int(bgra[0])]
    }

    private func waitForCorner(_ view: Ghostty.SurfaceView, _ what: String, near expected: [Int]) -> [Int]? {
        var last: [Int]?
        ghosttyWait(what, timeout: 5) {
            last = renderedCorner(view)
            return last.map { zip($0, expected).allSatisfy { abs($0 - $1) <= 12 } } ?? false
        }
        return last
    }

    /// What the operator sees: picking a theme in Settings repaints the
    /// terminals already open, the one on screen at once and a hidden one
    /// as soon as it is shown again.
    func testAThemeChangeRepaintsOpenSurfaces() throws {
        window.contentView = nil
        view = nil
        ghostty.shutdown()
        var overrides = Ghostty.ConfigOverrides(theme: "Catppuccin Latte")
        ghostty = Ghostty.App { Ghostty.Config(userConfig: nil, overrides: overrides) }
        view = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        window.contentView = view
        let hidden = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        defer { hidden.close() }
        let latte = [0xEF, 0xF1, 0xF5], mocha = [0x1E, 0x1E, 0x2E]
        XCTAssertNotNil(waitForCorner(view, "the Latte background", near: latte))

        overrides.theme = "Catppuccin Mocha"
        XCTAssertTrue(ghostty.reloadConfig())
        XCTAssertNotNil(waitForCorner(view, "the Mocha background", near: mocha))

        window.contentView = hidden
        XCTAssertNotNil(waitForCorner(hidden, "the hidden view's Mocha background", near: mocha))
    }

    func testConditionalThemeRepaintsSurfacesWithFixedWindowAppearance() throws {
        let oldAppearance = NSApp.appearance
        defer { NSApp.appearance = oldAppearance; window.appearance = nil }
        NSApp.appearance = NSAppearance(named: .aqua)
        window.appearance = NSAppearance(named: .darkAqua)
        window.contentView = nil
        view = nil
        ghostty.shutdown()
        ghostty = Ghostty.App {
            Ghostty.Config(userConfig: nil, overrides: .init(theme: "light:Catppuccin Mocha,dark:Dracula"))
        }
        view = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        let hidden = try XCTUnwrap(ghostty.makeSurface(Self.cat))
        defer { hidden.close() }
        window.contentView = view
        XCTAssertNotNil(waitForCorner(view, "the light conditional branch", near: [0x1E, 0x1E, 0x2E]))
        NSApp.appearance = NSAppearance(named: .darkAqua)
        XCTAssertNotNil(waitForCorner(view, "the dark conditional branch under fixed window chrome", near: [0x28, 0x2A, 0x36]))
        window.contentView = hidden
        XCTAssertNotNil(waitForCorner(hidden, "the hidden surface's conditional theme", near: [0x28, 0x2A, 0x36]))
    }

    func testAPerSurfaceFontSizeOverridesTheAppConfiguration() throws {
        var large = Self.cat
        large.fontSize = 30
        let other = try XCTUnwrap(ghostty.makeSurface(large))
        defer { other.close() }
        let otherSize = ghostty_surface_size(try XCTUnwrap(other.surface))
        XCTAssertGreaterThan(otherSize.cell_width_px, try surfaceSize().cell_width_px)
    }
}
