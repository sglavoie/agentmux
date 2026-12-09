import AppKit
import SwiftUI
import os

// Naming sessions.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    // MARK: Naming

    static let nameSessionTitle = "Name Session…"

    static let nameTerminalTitle = "Name Terminal…"

    static let namingNeedsEmbedded = "Select a running session to name it."

    var nameShownTitle: String {
        views.view(viewSelection)?.canName == true ? Self.nameTerminalTitle : Self.nameSessionTitle
    }

    var canNameShown: Bool {
        views.view(viewSelection)?.canName == true || shownSessionRow?.embeddedRuntimeSessionID != nil
    }

    /// ⌘R: names the session, terminal, or shell the pane is on.
    @discardableResult
    func nameShownSession() -> Bool {
        if let view = views.view(viewSelection), view.canName {
            nameTerminal(view.id)
            return true
        }
        guard let row = shownSessionRow, row.embeddedRuntimeSessionID != nil else {
            Self.logger.notice("workspace: no embedded session is shown; nothing to name")
            return false
        }
        nameSession(row.key)
        return true
    }

    /// Asks for a session's name and has amx write it. An empty answer
    /// removes the name; a cancelled one changes nothing. The line shows the
    /// change once a snapshot carries it.
    func nameSession(_ key: AttentionCycler.Key) {
        guard let row = state.row(key), let id = row.embeddedRuntimeSessionID else { return }
        (askName ?? askForName)(row) { [weak self] answer in
            guard let self, let answer else { return }
            let name = answer.trimmingCharacters(in: .whitespacesAndNewlines)
            guard name != row.name else { return }
            Self.logger.notice("workspace: naming session \(id, privacy: .public)")
            self.delegate?.nameSession(runtimeSessionID: id, name: name) { [weak self] problem in
                guard let self, let problem else { return }
                let title = row.displayName
                if let report = self.reportNameProblem {
                    report(title, problem)
                } else {
                    self.showError(title: "\(title) could not be named", message: problem)
                }
            }
        }
    }

    private func askForName(_ row: WorkspaceRow, _ answer: @escaping @MainActor (String?) -> Void) {
        let model = WorkspaceTaskName(row: row, command: { [weak self] in self?.delegate?.workspaceRecapCommand() })
        let alert = NSAlert()
        WorkspaceWindowChrome.adopt(alert.window)
        alert.messageText = "Name the task"
        alert.informativeText = row.project
        let host = NSHostingView(rootView: WorkspaceTaskNameView(model: model))
        host.frame = NSRect(x: 0, y: 0, width: 340, height: 145)
        alert.accessoryView = host
        alert.addButton(withTitle: "Save Name")
        alert.addButton(withTitle: "Cancel")
        model.load()
        alert.beginSheetModal(for: window) { response in
            MainActor.assumeIsolated {
                model.close()
                answer(response == .alertFirstButtonReturn ? model.name : nil)
            }
        }
    }

    func nameTerminal(_ id: String) {
        guard let view = views.view(id), view.canName else { return }
        let terminal = viewTerminals[id]?.view
        (askTerminalName ?? askForTerminalName)(view) { [weak self] answer in
            guard let self, let answer, self.views.view(id) == view,
                  self.viewTerminals[id]?.view === terminal else { return }
            self.views.name(id, answer)
            guard let named = self.views.view(id), named != view else { return }
            (terminal as? Ghostty.SurfaceView)?.hostName = named.displayName
            self.reloadSidebar()
            self.window.title = self.windowTitle
            self.paneLayout.titles(active: self.title(for: self.place), other: self.title(for: self.otherPlace))
            self.reportLayout()
        }
    }

    private func askForTerminalName(_ view: WorkspaceUtilityView, _ answer: @escaping @MainActor (String?) -> Void) {
        askForName(title: view.displayName, name: view.name ?? "",
                   explanation: "The name is shown in the sidebar. Leave it empty to restore the default name.", answer)
    }

    private func askForName(title: String, name: String, explanation: String, _ answer: @escaping @MainActor (String?) -> Void) {
        let field = NSTextField(string: name)
        field.placeholderString = "No name"
        field.frame = NSRect(x: 0, y: 0, width: 260, height: 24)
        let alert = NSAlert()
        WorkspaceWindowChrome.adopt(alert.window)
        alert.messageText = "Name \(title)"
        alert.informativeText = explanation
        alert.accessoryView = field
        alert.addButton(withTitle: "Name")
        alert.addButton(withTitle: "Cancel")
        alert.window.initialFirstResponder = field
        alert.beginSheetModal(for: window) { response in
            MainActor.assumeIsolated { answer(response == .alertFirstButtonReturn ? field.stringValue : nil) }
        }
    }
}
