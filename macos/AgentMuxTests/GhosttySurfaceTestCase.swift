import AppKit
import GhosttyKit
import XCTest
@testable import AgentMux

/// Records what a surface reports.
final class SurfaceEvents: GhosttySurfaceDelegate {
    var titles: [String] = []
    var directories: [String] = []
    var exits = 0
    var closeRequests: [Bool] = []
    var notifications: [String] = []
    var bells = 0
    var links: [String?] = []
    var health: [Bool] = []
    var searches: [Ghostty.SearchUpdate] = []
    var scrollbars: [Ghostty.Scrollbar?] = []
    var progress: [Ghostty.Progress?] = []
    /// Run on a close request, to prove a delegate may free the surface there.
    var onCloseRequest: ((Ghostty.SurfaceView) -> Void)?

    func surfaceDidChangeTitle(_ surface: Ghostty.SurfaceView) { titles.append(surface.title) }
    func surfaceDidChangeWorkingDirectory(_ surface: Ghostty.SurfaceView) {
        directories.append(surface.workingDirectory ?? "")
    }
    func surfaceChildDidExit(_ surface: Ghostty.SurfaceView) { exits += 1 }
    func surfaceDidRequestClose(_ surface: Ghostty.SurfaceView, needsConfirm: Bool) {
        closeRequests.append(needsConfirm)
        onCloseRequest?(surface)
    }
    func surface(_ surface: Ghostty.SurfaceView, didRequestNotificationTitled title: String, body: String) {
        notifications.append("\(title)|\(body)")
    }
    func surfaceDidRingBell(_ surface: Ghostty.SurfaceView) { bells += 1 }
    func surfaceDidChangeHoveredLink(_ surface: Ghostty.SurfaceView) { links.append(surface.hoveredLink) }
    func surfaceDidChangeRendererHealth(_ surface: Ghostty.SurfaceView) { health.append(surface.rendererHealthy) }
    func surface(_ surface: Ghostty.SurfaceView, didUpdateSearch update: Ghostty.SearchUpdate) { searches.append(update) }
    func surfaceDidChangeScrollbar(_ surface: Ghostty.SurfaceView) { scrollbars.append(surface.scrollbar) }
    func surfaceDidChangeProgress(_ surface: Ghostty.SurfaceView) { progress.append(surface.progress) }
}

/// Shared fixture: one real `Ghostty.App`, a scratch directory, and probe programs.
class GhosttySurfaceTestCase: XCTestCase {
    var ghostty: Ghostty.App!
    var dir: URL!
    var overrides = Ghostty.ConfigOverrides()

    override func setUpWithError() throws {
        overrides = Ghostty.ConfigOverrides()
        ghostty = Ghostty.App { [unowned self] in Ghostty.Config(userConfig: nil, overrides: self.overrides) }
        XCTAssertEqual(ghostty.readiness, .ready)
        dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("amx-ghostty-surface-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        // The physical path, as the program reports its directory.
        let physical = try XCTUnwrap(realpath(dir.path, nil))
        defer { free(physical) }
        dir = URL(fileURLWithPath: String(cString: physical))
    }

    override func tearDownWithError() throws {
        ghostty.shutdown()
        ghostty = nil
        try? FileManager.default.removeItem(at: dir)
    }

    /// What a probe program wrote about itself once it was running.
    struct Report {
        var pid: pid_t
        var mark: String
        var term: String
        var directory: String
    }

    /// A surface whose program writes its pid, `$MARK`, `$TERM`, and directory
    /// to a file of its own, then waits on its terminal like an agent would.
    func probe(_ name: String, in directory: URL? = nil, then tail: String = "exec cat") -> Ghostty.SurfaceConfiguration {
        let out = dir.appendingPathComponent("\(name).out").path
        return Ghostty.SurfaceConfiguration(
            program: URL(fileURLWithPath: "/bin/sh"),
            arguments: ["-c", #"printf '%s\n%s\n%s\n%s\n' "$$" "$MARK" "$TERM" "$(pwd -P)" > "$OUT.tmp" && mv "$OUT.tmp" "$OUT"; "# + tail],
            environment: ["OUT": out, "MARK": "mark of \(name)", "TERM": "dumb"],
            workingDirectory: directory
        )
    }

    func report(_ name: String, file: StaticString = #filePath, line: UInt = #line) -> Report? {
        let url = dir.appendingPathComponent("\(name).out")
        ghosttyWait("\(name) to start", file: file, line: line) { FileManager.default.fileExists(atPath: url.path) }
        guard let text = try? String(contentsOf: url, encoding: .utf8) else { return nil }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        guard lines.count >= 4, let pid = pid_t(lines[0]) else {
            XCTFail("unreadable report from \(name): \(text)", file: file, line: line)
            return nil
        }
        return Report(pid: pid, mark: lines[1], term: lines[2], directory: lines[3])
    }

    func isRunning(_ pid: pid_t) -> Bool {
        kill(pid, 0) == 0 || errno != ESRCH
    }

    func waitForExit(_ pid: pid_t, _ what: String, file: StaticString = #filePath, line: UInt = #line) {
        ghosttyWait("\(what) (pid \(pid)) to exit", file: file, line: line) { !self.isRunning(pid) }
    }

    func surfaceTarget(_ view: Ghostty.SurfaceView) throws -> ghostty_target_s {
        var target = ghostty_target_s()
        target.tag = GHOSTTY_TARGET_SURFACE
        target.target.surface = try XCTUnwrap(view.surface)
        return target
    }
}
