// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit
import UniformTypeIdentifiers

extension Ghostty.App {
    /// Opens a link a terminal asked for. Replaced in tests, which must
    /// not open anything on the machine they run on.
    static var openLink: (URL) -> Void = { NSWorkspace.shared.open($0) }

    /// Shows a file a terminal linked to in the Finder. Replaced in tests.
    static var revealFile: (URL) -> Void = { NSWorkspace.shared.activateFileViewerSelecting([$0]) }

    /// Stands in for the question asked before a link of an unusual
    /// scheme is opened, for tests. Answers on the main thread.
    static var confirmLink: ((URL, @escaping (Bool) -> Void) -> Void)?

    /// What is done with a link a terminal asked to open.
    enum LinkDisposition: Equatable {
        /// The web and mail: opened at once.
        case open
        /// A file: shown in the Finder, never opened or run.
        case reveal
        /// Anything else may launch an app with arguments from the
        /// terminal, so the operator is asked first.
        case confirm
    }

    static let safeLinkSchemes: Set<String> = ["http", "https", "mailto"]

    static func linkDisposition(_ url: URL) -> LinkDisposition {
        if url.isFileURL { return .reveal }
        return safeLinkSchemes.contains(url.scheme?.lowercased() ?? "") ? .open : .confirm
    }

    /// The link as Ghostty sent it: a URL with a scheme, else a path.
    static func link(from str: String) -> URL {
        if let parsed = URL(string: str), parsed.scheme != nil { return parsed }
        return URL(fileURLWithPath: (str as NSString).expandingTildeInPath)
    }

    /// Opens, reveals, or asks about a link, on the main thread.
    static func follow(_ url: URL) {
        switch linkDisposition(url) {
        case .open:
            openLink(url)
        case .reveal:
            revealFile(url)
        case .confirm:
            let answer: (Bool) -> Void = { allowed in
                guard allowed else { return }
                openLink(url)
            }
            if let confirmLink { return confirmLink(url, answer) }
            askToOpen(url, answer)
        }
    }

    private static func askToOpen(_ url: URL, _ answer: @escaping (Bool) -> Void) {
        let alert = NSAlert()
        // Ghostty dispatches alert presentation to the main thread.
        MainActor.assumeIsolated { WorkspaceWindowChrome.adopt(alert.window) }
        alert.alertStyle = .warning
        alert.messageText = "Open this \(url.scheme ?? "") link?"
        alert.informativeText = "A program in the terminal asked to open:\n\(url.absoluteString)\n\nIt may start another app."
        alert.addButton(withTitle: "Open")
        alert.addButton(withTitle: "Cancel")
        present(alert, on: NSApp.keyWindow) { answer($0 == .alertFirstButtonReturn) }
    }

    /// A sheet on `window` when it can take one, else app-modal.
    static func present(_ alert: NSAlert, on window: NSWindow?, _ done: @escaping (NSApplication.ModalResponse) -> Void) {
        if let window, window.isVisible {
            alert.beginSheetModal(for: window, completionHandler: done)
        } else {
            done(alert.runModal())
        }
    }

    static func openURL(_ v: ghostty_action_open_url_s) -> Bool {
        guard let ptr = v.url else { return false }
        let data = Data(bytes: ptr, count: Int(v.len))
        guard let str = String(data: data, encoding: .utf8), !str.isEmpty else { return false }
        let url = link(from: str)
        Ghostty.logger.notice("opening a link with scheme \(url.scheme ?? "none", privacy: .public)")
        Ghostty.onMain { follow(url) }
        return true
    }

    static func closeSurface(_ userdata: UnsafeMutableRawPointer?, needsConfirm: Bool) {
        guard let view = Ghostty.surfaceHost(from: userdata) as? Ghostty.SurfaceView else { return }
        view.closeRequested(needsConfirm: needsConfirm)
    }
}
