import AppKit

// What the menu, the shortcuts, and the banners ask for: focusing, the answer
// panels, and how a failure is reported. Launching lives in AppDelegate+Launch.swift.
extension AppDelegate {
    // MARK: Focus

    /// Focuses a tmux session in the workspace.
    func focus(_ row: MenuSessionRow) {
        guard !row.runtimeSessionID.isEmpty else { return report("This session is no longer available.") }
        focusSession(row.runtimeSessionID)
    }

    /// Shows a runtime session. The daemon is asked
    /// (`focus_session`) and answers this workspace with a view frame; when it
    /// cannot be asked, or shows nothing, the workspace shows the session
    /// itself, as it did before the daemon knew the request.
    func focusSession(_ runtimeSessionID: String) {
        focusRunner.run({ DaemonClient().focusSession(runtimeSessionID: runtimeSessionID) }, onMain: { [weak self] outcome in
            guard let self, outcome != .shown else { return }
            Self.logger.notice("focus_session \(runtimeSessionID, privacy: .public): \(String(describing: outcome), privacy: .public); showing it here")
            self.showWorkspace(focusing: runtimeSessionID)
        })
    }

    // MARK: Menu actions

    func perform(_ action: MenuAction) {
        switch action {
        case .startDaemon:
            startDaemon()
        case .restartDaemon:
            restartDaemon()
        case .openWorkspace:
            showWorkspace()
        case .openDashboard:
            openDashboard()
        case .launchSettings:
            showPreferences(nil)
            preferencesModel.launchSettingsRequest += 1
        case .nextAttention:
            focusNextAttention()
        case let .launchProject(project):
            launch(project)
        case let .launchProjectInFolder(project):
            launchInChosenFolder(project)
        case let .continueConversation(conversation):
            continueConversation(conversation)
        case let .snooze(choice):
            snooze(choice)
        case let .answerASL(target):
            answer(target)
        }
    }

    // MARK: ASL questions

    /// Answer… on a menu row or a banner: opens the answer panel on that run.
    func answer(_ target: ASLAnswerTarget) {
        let controller = aslPanel ?? ASLQuestionPanelController()
        let question = workspace?.allWaitingRows.first {
            if case let .asl(answer)? = $0.answer { return answer.runID == target.runID }
            return false
        }
        controller.flow.onAnswerSent = { [weak self] run, isCurrent, hasRemainingQuestions in
            self?.workspaceAnswerSent(runID: run, question: question, continueQueue: isCurrent,
                                      hasRemainingQuestions: hasRemainingQuestions)
        }
        if aslPanel == nil {
            controller.onFinish = { [weak self] notice in self?.finishAnswer(notice) }
            controller.workspaceFrame = { [weak self] in self?.openWorkspaceFrame }
            aslPanel = controller
        }
        Self.logger.notice("answer panel: run \(target.runID, privacy: .public)")
        controller.show(target)
    }

    /// The workspace window's frame while it is on screen; nil otherwise,
    /// without building a window that was never opened.
    var openWorkspaceFrame: CGRect? {
        guard let workspace, workspace.isOpen, workspace.window.isVisible else { return nil }
        return workspace.window.frame
    }

    /// The panel closed itself, its answer accepted; the notice says so. The
    /// menu is rebuilt now; the snapshot that drops the ❓ follows from the
    /// daemon.
    func finishAnswer(_ notice: String?) {
        if let notice { store.show(notice: notice) }
        statusItem?.rebuildMenu()
    }

    func workspaceAnswerSent(runtimeSessionID: String? = nil, runID: String? = nil, question: WorkspaceWaitingRow? = nil, continueQueue: Bool = true,
                             hasRemainingQuestions: Bool = false) {
        if let session = store.managedSessions.first(where: {
            (runtimeSessionID != nil && $0.embeddedRuntimeSessionID == runtimeSessionID)
                || (runID?.isEmpty == false && $0.aslRunID == runID)
        }) {
            cycler.focused(session, in: store.managedSessions, order: attentionOrder,
                           grouping: preferencesModel.preferences.sidebarGrouping, sorting: preferencesModel.preferences.sidebarSort)
        }
        guard let workspace, workspace.isOpen else { return }
        let waiting = workspace.allWaitingRows
        let answered = waiting.first(where: { row in
            guard row.answer != nil, question?.sameContext(as: row) == true else { return false }
            if let runtimeSessionID { return row.key.runtimeSessionID == runtimeSessionID }
            if case let .asl(target)? = row.answer { return target.runID == runID }
            return false
        })
        if let answered, !hasRemainingQuestions { workspace.inspector.markAnswerSent(answered) }
        refreshBriefing()
        workspace.welcome.pendingAnswers = workspace.inspector.sentAnswers.count
        workspace.welcome.answerSent()
        workspace.showNotice("Answer sent")
        guard !hasRemainingQuestions, preferencesModel.preferences.continueToNextWaiting, continueQueue,
              workspace.state.current, let answered,
              let index = waiting.firstIndex(where: { $0.key == answered.key }) else { return }
        // Start after the submission, wrapping to earlier unanswered rows.
        let ordered = Array(waiting.dropFirst(index + 1)) + Array(waiting.prefix(index))
        let next = ordered.first { $0.answer != nil && !workspace.inspector.answerWasSent($0) }
        if let next, let answer = next.answer {
            // Retire a different panel type before opening the new one. A
            // same-type transition resets its target and invalidates old work.
            if case .prompt = answered.answer, case .asl = answer { promptPanel?.dismissForQueue() }
            if case .asl = answered.answer, case .prompt = answer { aslPanel?.dismissForQueue() }
            workspace.select(next.key, answering: true)
            workspaceAnswer(answer)
        } else {
            if case .prompt = answered.answer { promptPanel?.dismissForQueue() }
            if case .asl = answered.answer { aslPanel?.dismissForQueue() }
            workspace.welcome.allCaughtUp()
        }
    }

    // MARK: Actions

    var gate: ActionGate {
        ActionGate(
            capabilities: preferences.capabilities,
            problem: command == nil ? preferences.binaryMenuProblem : lookup.capabilityProblem,
            binaryPath: command?.binary.path ?? "amx",
            resolved: command != nil
        )
    }

    /// The sidebar's arrangement, which both the shortcut and the menu's
    /// Needs attention follow.
    var attentionOrder: WorkspaceOrder {
        workspace?.order ?? (Self.isRunningTests ? WorkspaceOrder() : .load())
    }

    var actionsInput: MenuBuilder.ActionsInput {
        let live = store.feed == .live
        let prefs = preferencesModel.preferences
        return MenuBuilder.ActionsInput(
            gate: gate,
            launchBackend: prefs.launchBackend,
            cliLaunchBackend: preferences.backend.cliLaunchBackend,
            cliLaunchBackendSource: preferences.backend.cliLaunchBackendSource,
            // Only a shortcut the system took: one refused, taken by another
            // app, or set aside while a recorder listens does nothing.
            dashboardHotKey: dashboardHotKey?.registration.registeredCombo,
            nextAttentionHotKey: attentionHotKey?.registration.registeredCombo,
            feedLive: live,
            waiting: live ? AttentionCycler.ordered(store.managedSessions).count : 0,
            projects: projects.state,
            projectGroup: workspace?.selectedGroup,
            sidebarGrouping: prefs.sidebarGrouping,
            sidebarSort: prefs.sidebarSort,
            missingProjectDirectories: projects.missingDirectories,
            recent: recent.state,
            recentDays: prefs.recentDays,
            recentLimit: prefs.recentLimit,
            liveConversations: store.managedSessions.compactMap(\.conversation).filter { !$0.sessionID.isEmpty },
            notification: live ? store.snapshot?.notification : nil,
            snoozeSupported: snoozes.supported,
            daemonBusy: daemonBusy,
            configPath: AMXConfigPath.resolve(command?.launchEnvironment ?? lookup.detectedEnvironment),
            now: Date()
        )
    }

    /// The menu opens: what it lists is brought up to date. The project list
    /// is otherwise read again only when `config.toml` changes
    /// (`watchConfig`), and the notification permission when the app comes
    /// forward; nothing polls either.
    func menuWillOpen() {
        lookAgainForAmx()
        notifications?.refreshAuthorization()
        refreshProjects()
        surveyProjectDirectories()
        refreshRecent()
    }

    /// Watches the `config.toml` the amx in use reads (`AMX_CONFIG`, else
    /// `~/.config/agent-mux/config.toml`), so a project added or removed
    /// there is listed without waiting for the menu to open.
    func watchConfig() {
        guard !Self.isRunningTests, let command else {
            configWatcher?.stop()
            return
        }
        let path = AMXConfigPath.expanded(command.launchEnvironment)
        let watcher = configWatcher ?? ConfigWatcher { [weak self] in
            Self.logger.notice("config.toml changed; listing the projects again")
            self?.refreshProjects(force: true)
        }
        configWatcher = watcher
        watcher.watch(path)
    }


    // MARK: Reporting

    /// Something asked for could not run: the menu shows why the next time
    /// it opens, and while the workspace has the keyboard its pane says so
    /// at once, where the operator is looking.
    func report(_ message: String) {
        Self.logger.notice("action: \(message, privacy: .public)")
        store.show(notice: message)
        if workspaceIsKey { workspace?.showNotice(message) }
    }

    /// A mute, snooze, or answer that failed: one a notification's button
    /// asked for is reported as `reportFailure` does, since no menu is open
    /// to show it; one from the menu or a shortcut on the menu line.
    func actionFailed(_ title: String, _ message: String, banner: Bool) {
        if banner {
            reportFailure(title: title, message)
        } else {
            report(Self.failureLine(title: title, message: message))
        }
    }

    /// A launch, continue, or restart that failed after the menu closed: the
    /// menu line says why, and the operator hears of it at once, by a
    /// notification when app notifications are on and allowed, else (or
    /// when the notification could not be added) by a beep and the icon
    /// blinking.
    func reportFailure(title: String, _ message: String) {
        let line = Self.failureLine(title: title, message: message)
        report(line)
        let fallBack = { [weak self] in
            NSSound.beep()
            self?.statusItem?.flash()
        }
        if notifications?.presentApp(title: title, body: message, failed: fallBack) != true {
            fallBack()
        }
    }

    /// A failure of something asked for in the workspace: an alert there,
    /// with amx's own words (`details`, whole, for Copy Details) and Start
    /// Daemon or Open Settings when either would fix it. With the workspace
    /// not in front, the menu line says it instead.
    func reportError(title: String, message: String, details: String = "") {
        guard workspaceIsKey, let workspace else { return report(Self.failureLine(title: title, message: message)) }
        Self.logger.notice("action: \(title, privacy: .public): \(message, privacy: .public)")
        store.show(notice: Self.failureLine(title: title, message: message))
        workspace.showError(title: title, message: message, details: details)
    }

    /// Open Settings, on an error that says amx was not found: Settings on
    /// Advanced, at the amx binary.
    func openAMXSettings() {
        showPreferences(nil)
        preferencesModel.amxBinarySettingsRequest += 1
    }

    static let launchFailedTitle = "Could not launch"

    /// The menu line while a launch or continue runs.
    nonisolated static func launchingNotice(_ name: String) -> String {
        name.isEmpty ? "Launching…" : "Launching \(name)…"
    }

    /// A launch or continue, as the quit confirmation names it.
    nonisolated static func launchingChange(_ name: String) -> String {
        name.isEmpty ? "launching a session" : "launching \(name)"
    }

    /// The menu line for a failure: the message, after the title unless the
    /// message already says it.
    nonisolated static func failureLine(title: String, message: String) -> String {
        if message.isEmpty { return title }
        if message.hasPrefix("Could not") { return message }
        return "\(title): \(message)"
    }
}
