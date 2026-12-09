import AppKit
import os

// What the pane's places show: session contexts, the daemon notice, placeholders and renderer recovery.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).

extension WorkspaceWindowController {
    func updateSessionContexts() {
        let answers = state.current ? WorkspaceInspector.waiting(delegate?.store.sessions ?? [],
            asl: delegate?.store.snapshot?.asl.waiting ?? [], now: now(), glyphs: glyphs, order: order, grouping: sidebarGrouping, sorting: sidebarSort) : []
        for (host, target, content) in [(paneLayout.active, place, content), (paneLayout.other, otherPlace, otherContent)] {
            guard case let .session(key)? = target else {
                host.showContext(nil, canAnswer: false)
                continue
            }
            let row = state.row(key)
            let session = delegate?.store.sessions.first { AttentionCycler.key($0) == key }
            let context = WorkspaceSessionContext(key: key, row: row, session: session, content: content, current: state.current)
            host.sessionContext.recap.command = { [weak self] in self?.delegate?.workspaceRecapCommand() }
            host.sessionContext.recap.onEvidence = { [weak self] identity, message in
                self?.delegate?.workspaceRecapEvidence(identity, message: message)
            }
            host.sessionContext.onQuestion = { [weak self] in
                guard let self, let answer = self.contextAnswer(for: key) else { return }
                self.delegate?.workspaceAnswer(answer)
            }
            host.showContext(context, canAnswer: answers.first { $0.key == key }?.answer != nil,
                             otherWaiting: answers.filter { $0.key != key }.count)
        }
    }

    private func contextAnswer(for key: AttentionCycler.Key) -> WorkspaceWaitingAnswer? {
        guard state.current, state.row(key) != nil, let store = delegate?.store else { return nil }
        return WorkspaceInspector.waiting(store.sessions, asl: store.snapshot?.asl.waiting ?? [], now: now(), glyphs: glyphs, order: order, grouping: sidebarGrouping, sorting: sidebarSort)
            .first { $0.key == key }?.answer
    }

    static let startDaemonTitle = WorkspaceSidebar.DaemonAction.start.title

    static let restartDaemonTitle = WorkspaceSidebar.DaemonAction.restart.title

    /// Asks the app to start or restart the daemon, from the pane's button or
    /// the one under the sidebar.
    private func performDaemonAction(_ action: WorkspaceSidebar.DaemonAction) {
        Self.logger.notice("workspace: the operator asked to \(action == .start ? "start" : "restart", privacy: .public) the daemon")
        switch action {
        case .start: delegate?.workspaceStartDaemon()
        case .restart: delegate?.workspaceRestartDaemon()
        }
    }

    @objc func daemonButtonPressed(_ sender: Any?) {
        guard let feed = delegate?.store.feed, let action = WorkspaceSidebar.daemonAction(feed) else { return }
        performDaemonAction(action)
    }

    func fillPlaceholder(_ content: Content) {
        switch content {
        case .empty, .terminal, .view, .review:
            // Rows held from the last snapshot can still be chosen; with none
            // listed, what is wrong is the feed, not the sessions.
            // A fresh installation must be able to create its configuration
            // before starting a daemon, which requires that configuration.
            if state.rows.isEmpty, delegate?.workspaceOffersSetup != true,
               let feed = delegate?.store.feed, let down = WorkspaceSidebar.feedExplanation(feed) {
                placeholder.show(title: down.title, message: down.message, button: down.action?.title) { [weak self] in
                    if let action = down.action { self?.performDaemonAction(action) }
                }
                break
            }
            if state.rows.isEmpty {
                let secondary: [(String, () -> Void)] = [
                    ("Conversation History", { [weak self] in self?.delegate?.workspacePerform(.history) }),
                    ("Open Dashboard", { [weak self] in self?.showView(WorkspaceUtilityView.dashboard.id) }),
                ]
                let choices = delegate?.workspaceQuickStarts ?? (projects: [], recent: [])
                let groups: [(heading: String?, actions: [(String, () -> Void)])] = [
                    (WorkspacePlaceholderView.projectsHeading, Array(choices.projects.prefix(5))),
                    (WorkspacePlaceholderView.recentHeading, Array(choices.recent.prefix(3))),
                    (nil, secondary),
                ]
                placeholder.show(title: "No live sessions",
                    message: [delegate?.workspaceProjectGuidance ?? "", delegate?.workspaceLaunchDescription ?? ""].joined(separator: "\n\n"),
                    button: delegate?.workspaceOffersSetup == true ? "Set up first project…" : "Launch project…", secondary: secondary,
                    groups: delegate?.workspaceOffersSetup == true ? nil : groups) { [weak self] in
                        guard let self else { return }
                        if self.delegate?.workspaceOffersSetup == true { self.showSetup() }
                        else { self.delegate?.workspaceLaunchProjects(from: self.placeholder.button) }
                    }

                break
            }
            placeholder.show(
                title: "No session selected",
                message: "Choose a session in the sidebar.",
                button: "Open Dashboard"
            ) { [weak self] in self?.showView(WorkspaceUtilityView.dashboard.id) }
        case let .viewEnded(id):
            let name = views.view(id)?.displayName ?? "This view"
            placeholder.show(
                title: "\(name) closed",
                message: "Reopen this view to use it again. Your sessions are still running.",
                button: "Reopen",
                isDefault: true
            ) { [weak self] in self?.restartView(id) }
        case let .viewUnavailable(id, message):
            placeholder.show(title: "No terminal yet", message: message, button: "Try again") { [weak self] in
                self?.restartView(id)
            }
        case let .viewRendererFailed(id):
            let name = views.view(id)?.displayName ?? "This view"
            placeholder.show(
                title: "The terminal stopped drawing",
                message: "\(name) can no longer display its output. Restart to open it in a new terminal; this ends its current program.",
                button: "Restart",
                isDefault: true
            ) { [weak self] in self?.restartViewAfterRendererFailure(id) }
        case .restoring:
            // A daemon that is down or too old never says: what would bring
            // it back is offered here, not only under the sidebar.
            if !state.current, let feed = delegate?.store.feed, let down = WorkspaceSidebar.feedExplanation(feed),
               let action = down.action {
                placeholder.show(
                    title: down.title,
                    message: "The window will return to your previous session when it is available. \(down.message)",
                    button: action.title,
                    isDefault: true
                ) { [weak self] in self?.performDaemonAction(action) }
                break
            }
            placeholder.show(
                title: "Restoring",
                message: state.current
                    ? "Checking that the session this window was on is still running."
                    : "Waiting for the connection to check your previous session. No session will be started automatically.",
                button: "Open Dashboard"
            ) { [weak self] in self?.showView(WorkspaceUtilityView.dashboard.id) }
        case let .gone(_, status):
            let name = gone?.name ?? "This session"
            let conversation = gone?.conversation
            let notice = status?.notice(for: name, resumable: conversation != nil)
                ?? ("No longer listed", status == nil
                    ? "\(name) is no longer running. Checking what became of it."
                    : "\(name) is no longer in the session list. It has not been restarted.")
            guard let conversation else {
                placeholder.show(title: notice.0, message: notice.1, button: "Open Dashboard") { [weak self] in
                    self?.showView(WorkspaceUtilityView.dashboard.id)
                }
                break
            }
            // The native recovery panel reads the exact conversation and shows
            // its profile and destination before the operator resumes it.
            placeholder.show(title: notice.0, message: notice.1, button: Self.resumeTitle) { [weak self] in
                self?.delegate?.workspaceResumeConversation(conversation)
            }
        case let .detached(id):
            placeholder.show(
                title: "Detached",
                message: "This session is still running. Choose Reattach to use it in this window.",
                button: "Reattach",
                isDefault: true
            ) { [weak self] in self?.reattach(id) }
        case let .unavailable(id, message):
            placeholder.show(title: "No terminal yet", message: message, button: "Try again") { [weak self] in
                self?.reattach(id)
            }
        case .closing:
            placeholder.show(title: "Ending", message: "Ending this session…")
        case let .rendererFailed(id):
            placeholder.show(
                title: "The terminal stopped drawing",
                message: "This session can no longer display its output here. It is still running; choose Reattach to open a new terminal.",
                button: "Reattach",
                isDefault: true
            ) { [weak self] in self?.reattachAfterRendererFailure(id) }
        }
    }

    /// Lets go of a terminal whose renderer failed and attaches a new one.
    private func reattachAfterRendererFailure(_ id: String) {
        Self.logger.notice("workspace: reattaching \(id, privacy: .public) after a renderer failure")
        discardTerminal(id)
        reattach(id)
    }

    /// Ends a utility view whose renderer failed and starts it again in a
    /// new terminal.
    private func restartViewAfterRendererFailure(_ id: String) {
        Self.logger.notice("workspace: restarting view \(id, privacy: .public) after a renderer failure")
        discardViewTerminal(id)
        restartView(id)
    }

    private func reattach(_ id: String) {
        detached.remove(id)
        guard state.selection == .embedded(id) else { return }
        updateContent(focus: true, retry: true)
    }

    private func restartView(_ id: String) {
        endedViews.remove(id)
        guard viewSelection == id else { return }
        updateContent(focus: true, retry: true)
    }

    /// Asks again for a terminal that could not be made, now that what it
    /// was missing (a resolved amx) may be there.
    func retryTerminal() {
        updateContent(focus: false, retry: true)
    }
}
