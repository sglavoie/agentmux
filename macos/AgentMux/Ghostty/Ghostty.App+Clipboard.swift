// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit
import UniformTypeIdentifiers

extension Ghostty.App {
    // MARK: Clipboard

    /// Where a selection goes, as upstream Ghostty.app keeps it: a private
    /// pasteboard of the app's own. With one, copy-on-select fills it
    /// rather than the general pasteboard, and a middle click pastes from
    /// it, in every terminal; ⌘C still copies to the general one.
    static let selectionPasteboard = NSPasteboard(name: .init("io.github.sglavoie.agentmux.selection"))

    static func pasteboard(for location: ghostty_clipboard_e) -> NSPasteboard? {
        switch location {
        case GHOSTTY_CLIPBOARD_STANDARD: return .general
        case GHOSTTY_CLIPBOARD_SELECTION: return selectionPasteboard
        default: return nil
        }
    }

    static func readClipboard(
        _ userdata: UnsafeMutableRawPointer?,
        location: ghostty_clipboard_e,
        state: UnsafeMutableRawPointer?
    ) -> Bool {
        guard let host = Ghostty.surfaceHost(from: userdata), let surface = host.surface else { return false }
        // A drop of several lines pastes through here (`Ghostty.SurfaceView.paste`).
        if let view = host as? Ghostty.SurfaceView, let text = view.pendingPaste {
            view.pendingPaste = nil
            completeClipboardRequest(surface, data: text, state: state)
            return true
        }
        guard let pasteboard = pasteboard(for: location) else { return false }
        // No text-like content: let a performable paste binding fall
        // through to the terminal.
        guard let str = stringContents(of: pasteboard) else { return false }
        completeClipboardRequest(surface, data: str, state: state)
        return true
    }

    /// File URLs paste as shell-escaped paths, other URLs as text.
    static func stringContents(of pasteboard: NSPasteboard) -> String? {
        if let urls = pasteboard.readObjects(forClasses: [NSURL.self]) as? [URL], !urls.isEmpty {
            return urls
                .map { $0.isFileURL ? shellEscape($0.path) : $0.absoluteString }
                .joined(separator: " ")
        }
        return pasteboard.string(forType: .string)
    }

    static func shellEscape(_ str: String) -> String {
        let special = "\\ ()[]{}<>\"'`!#$&;|*?\t"
        var result = str
        for char in special {
            result = result.replacingOccurrences(of: String(char), with: "\\\(char)")
        }
        return result
    }

    static func confirmReadClipboard(
        _ userdata: UnsafeMutableRawPointer?,
        string: UnsafePointer<CChar>?,
        state: UnsafeMutableRawPointer?,
        request: ghostty_clipboard_request_e
    ) {
        guard let host = Ghostty.surfaceHost(from: userdata) else { return }
        // Ghostty waits on every request it makes: one whose text cannot
        // be read is answered with nothing rather than left hanging.
        guard let string, let text = String(cString: string, encoding: .utf8) else {
            if let surface = host.surface {
                completeClipboardRequest(surface, data: "", state: state, confirmed: true)
            }
            return
        }
        // Held weakly: the terminal may close while the question is up,
        // and then there is no request left to answer.
        weak let asker = host
        DispatchQueue.main.async {
            guard let view = asker else { return }
            let question = ClipboardQuestion(text: text, request: request, requester: (view as? Ghostty.SurfaceView)?.hostName ?? "")
            askClipboard(question, window: (view as? NSView)?.window) { allowed in
                guard let surface = asker?.surface else { return }
                completeClipboardRequest(surface, data: allowed ? text : "", state: state, confirmed: true)
            }
        }
    }

    static func completeClipboardRequest(
        _ surface: ghostty_surface_t,
        data: String,
        state: UnsafeMutableRawPointer?,
        confirmed: Bool = false
    ) {
        data.withCString { ptr in
            ghostty_surface_complete_clipboard_request(surface, ptr, state, confirmed)
        }
    }

    static func writeClipboard(
        _ userdata: UnsafeMutableRawPointer?,
        location: ghostty_clipboard_e,
        content: UnsafePointer<ghostty_clipboard_content_s>?,
        len: Int,
        confirm: Bool
    ) {
        guard let pasteboard = pasteboard(for: location), let content, len > 0 else { return }
        let items: [(type: NSPasteboard.PasteboardType, data: String)] = (0..<len).compactMap { i in
            guard let mime = content[i].mime, let data = content[i].data,
                  let type = pasteboardType(mime: String(cString: mime)) else {
                return nil
            }
            return (type, String(cString: data))
        }
        guard !items.isEmpty else { return }

        weak let writer = Ghostty.surfaceHost(from: userdata) as? Ghostty.SurfaceView
        let write = {
            pasteboard.declareTypes(items.map(\.type), owner: nil)
            for item in items {
                pasteboard.setString(item.data, forType: item.type)
            }
            if location == GHOSTTY_CLIPBOARD_STANDARD {
                Ghostty.onMain { writer.map { $0.delegate?.surfaceDidWriteClipboard($0) } }
            }
        }
        guard confirm else {
            write()
            return
        }
        // A confirmed write (OSC 52) asks about its plain-text half only.
        guard let text = items.first(where: { $0.type == .string })?.data else { return }
        weak let asker = Ghostty.surfaceHost(from: userdata)
        DispatchQueue.main.async {
            let question = ClipboardQuestion(
                text: text, request: GHOSTTY_CLIPBOARD_REQUEST_OSC_52_WRITE,
                requester: (asker as? Ghostty.SurfaceView)?.hostName ?? "")
            askClipboard(question, window: (asker as? NSView)?.window) { allowed in
                if allowed { write() }
            }
        }
    }

    static func pasteboardType(mime: String) -> NSPasteboard.PasteboardType? {
        if mime == "text/plain" { return .string }
        guard let utType = UTType(mimeType: mime) else { return nil }
        return NSPasteboard.PasteboardType(utType.identifier)
    }

    /// What a program asked to do with the clipboard, and who asked.
    struct ClipboardQuestion {
        let text: String
        let request: ghostty_clipboard_request_e
        /// The view or session the terminal is, as the workspace names
        /// it; empty when the host named none.
        let requester: String
    }

    /// Stands in for the clipboard sheet, for tests. Answers on the main
    /// thread.
    static var confirmClipboard: ((ClipboardQuestion, @escaping (Bool) -> Void) -> Void)?

    /// Asks whether a program may touch the clipboard: a sheet on the
    /// asking terminal's window, app-modal when it has none.
    private static func askClipboard(_ question: ClipboardQuestion, window: NSWindow?, _ answer: @escaping (Bool) -> Void) {
        if let confirmClipboard { return confirmClipboard(question, answer) }
        present(clipboardAlert(question), on: window) { answer($0 == .alertFirstButtonReturn) }
    }

    /// The question, with the whole text in a scrollable preview: what
    /// is pasted is exactly what can be read here.
    static func clipboardAlert(_ question: ClipboardQuestion) -> NSAlert {
        let alert = NSAlert()
        // Ghostty dispatches alert presentation to the main thread.
        MainActor.assumeIsolated { WorkspaceWindowChrome.adopt(alert.window) }
        let who = question.requester.isEmpty ? "the program" : question.requester
        switch question.request {
        case GHOSTTY_CLIPBOARD_REQUEST_OSC_52_READ:
            alert.messageText = "Allow \(who) to read the clipboard?"
            alert.informativeText = "This is what it would read."
        case GHOSTTY_CLIPBOARD_REQUEST_OSC_52_WRITE:
            alert.messageText = "Allow \(who) to write to the clipboard?"
            alert.informativeText = "This is what it would write."
        default:
            alert.messageText = question.requester.isEmpty ? "Paste this text?" : "Paste this text into \(question.requester)?"
            alert.informativeText = "It may run commands when pasted."
        }
        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 440, height: 180))
        scroll.hasVerticalScroller = true
        scroll.hasHorizontalScroller = false
        scroll.borderType = .bezelBorder
        let preview = NSTextView(frame: NSRect(origin: .zero, size: scroll.contentSize))
        preview.isEditable = false
        preview.isSelectable = true
        preview.isRichText = false
        preview.font = .monospacedSystemFont(ofSize: NSFont.smallSystemFontSize, weight: .regular)
        preview.textContainerInset = NSSize(width: 4, height: 4)
        preview.autoresizingMask = [.width]
        preview.isVerticallyResizable = true
        preview.textContainer?.widthTracksTextView = true
        preview.string = question.text
        scroll.documentView = preview
        alert.accessoryView = scroll
        alert.addButton(withTitle: "Allow")
        alert.addButton(withTitle: "Deny")
        return alert
    }
}
