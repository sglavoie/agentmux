import AppKit
import SwiftUI
import os

// Ending and closing terminals and quitting.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    /// A terminal's program ended, or it asked to be closed: its attachment
    /// is over. The session is not: it stays listed until the daemon drops it.
    func terminalEnded(_ view: NSView) {
        if let id = viewTerminals.first(where: { $0.value.view === view })?.key {
            utilityEnded(id)
            return
        }
        guard let id = terminals.first(where: { $0.value.view === view })?.key else { return }
        if closing[id] != nil {
            discardTerminal(id)
            return
        }
        Self.logger.notice("workspace: the terminal for \(id, privacy: .public) ended; detached")
        discardTerminal(id)
        detached.insert(id)
        updateContent(focus: false)
    }

    /// A terminal asked to be closed. A utility view whose program Ghostty
    /// says is still running (`needsConfirm`) asks first when confirmation
    /// is enabled; an attachment's close only detaches, so it is never
    /// asked about.
    func terminalAskedToClose(_ view: NSView, needsConfirm: Bool) {
        guard needsConfirm,
              let id = viewTerminals.first(where: { $0.value.view === view })?.key,
              views.view(id)?.asksBeforeClosing == true else {
            terminalEnded(view)
            return
        }
        withConfirmationPolicy("terminal:" + String(describing: ObjectIdentifier(view))) { [weak self, weak view] required in
            guard let self, let view else { return }
            self.terminalAskedToClose(view, needsConfirm: needsConfirm, confirming: required)
        }
    }

    private func terminalAskedToClose(_ view: NSView, needsConfirm: Bool, confirming: Bool) {
        guard confirming, needsConfirm, let id = viewTerminals.first(where: { $0.value.view === view })?.key,
              let utility = views.view(id), utility.asksBeforeClosing else {
            terminalEnded(view)
            return
        }
        Self.logger.notice("workspace: view \(id, privacy: .public) asked to close with its program running; asking")
        (confirmViewClose ?? askToCloseView)(utility.displayName) { [weak self] confirmed in
            // Still the same terminal: it may have ended meanwhile.
            guard let self, confirmed, self.viewTerminals[id]?.view === view else { return }
            self.utilityEnded(id)
        }
    }

    func askToCloseView(_ title: String, _ answer: @escaping @MainActor (Bool) -> Void) {
        let alert = NSAlert()
        WorkspaceWindowChrome.adopt(alert.window)
        alert.alertStyle = .warning
        alert.messageText = "Close the view \(title)?"
        alert.informativeText = "Closing the view ends that process. No session is affected."
        alert.addButton(withTitle: "Close View").hasDestructiveAction = true
        alert.addButton(withTitle: "Cancel")
        alert.beginSheetModal(for: window) { response in
            MainActor.assumeIsolated { answer(response == .alertFirstButtonReturn) }
        }
    }

    func askToQuit(_ titles: [String], _ answer: @escaping @MainActor (Bool) -> Void) {
        let alert = NSAlert()
        WorkspaceWindowChrome.adopt(alert.window)
        alert.alertStyle = .warning
        alert.messageText = WorkspaceViews.quitQuestion(titles)
        alert.informativeText = "Quitting ends those processes. Sessions live on and are shown again at the next launch."
        alert.addButton(withTitle: "Quit").hasDestructiveAction = true
        alert.addButton(withTitle: "Cancel")
        guard isOpen else {
            // No window to hang a sheet on, and opening one to ask would be
            // saved as open for the next launch: an alert of its own instead,
            // once the app has been told the answer is coming.
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    NSApp.activate()
                    answer(alert.runModal() == .alertFirstButtonReturn)
                }
            }
            return
        }
        alert.beginSheetModal(for: window) { response in
            MainActor.assumeIsolated { answer(response == .alertFirstButtonReturn) }
        }
    }
}
