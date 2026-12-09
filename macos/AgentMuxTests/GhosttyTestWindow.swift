import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

/// A window that reports itself key on demand, so focus can be exercised from
/// a hosted test, whose windows never become key on their own.
final class GhosttyTestWindow: NSWindow {
    var reportsKey = false {
        didSet {
            guard reportsKey != oldValue else { return }
            NotificationCenter.default.post(
                name: reportsKey ? NSWindow.didBecomeKeyNotification : NSWindow.didResignKeyNotification,
                object: self)
        }
    }

    override var isKeyWindow: Bool { reportsKey }

    static func offscreen() -> GhosttyTestWindow {
        let window = GhosttyTestWindow(
            contentRect: NSRect(x: -10_000, y: -10_000, width: 800, height: 500),
            styleMask: [.titled, .resizable],
            backing: .buffered,
            defer: false
        )
        window.isReleasedWhenClosed = false
        return window
    }
}

/// Spins the main run loop until `condition` holds; Ghostty's wakeups and the
/// surface's deferred events both arrive through it.
func ghosttyWait(
    _ what: String,
    timeout: TimeInterval = 15,
    file: StaticString = #filePath,
    line: UInt = #line,
    until condition: () -> Bool
) {
    let deadline = Date().addingTimeInterval(timeout)
    while !condition() {
        if Date() > deadline {
            XCTFail("timed out waiting for \(what)", file: file, line: line)
            return
        }
        RunLoop.current.run(until: Date().addingTimeInterval(0.02))
    }
}

/// Drives one real surface in an offscreen window. The hosting app has run
/// `ghostty_init` but, under XCTest, makes no terminal of its own; the surface
