import AppKit

// Projects, launching, continuing a conversation, and muting.

extension AppDelegate {
    func refreshProjects(force: Bool = false) {
        guard let command, gate.unavailableReason(.project) == nil,
              (force || projects.needsRefresh(now: Date())), projects.state.begin() else { return }
        listRunner.run({ () -> (Result<[ProjectEntry], AMXCommandError>, Set<String>?) in
            let result = ProjectCatalog.fetch(command)
            // Surveyed before it is shown, so a fresh list never offers a
            // launch into a directory that is not there.
            return (result, (try? result.get()).map { ProjectCatalog.survey($0) })
        }, onMain: { [weak self] answer in
            let (result, missing) = answer
            guard let self, self.command?.binary == command.binary else { return }
            if case let .failure(error) = result {
                Self.logger.error("project list: \(error.message, privacy: .public)")
            }
            self.projects.state.finish(result, at: Date())
            self.refreshBriefing()
            if let missing { self.projects.missingDirectories = missing }
            if self.projects.state.errorCode == "config_missing", !self.hasOfferedInitialSetup {
                self.hasOfferedInitialSetup = true
                self.showWorkspace()
            }
            self.workspace?.reloadSidebar(allowReorder: true)
            self.updateWorkspaceProjectMenu()
            self.workspace?.refreshCommands()
            self.statusItem?.refreshSubmenus()
        })
    }

    /// Re-checks the cached projects' directories each time the menu opens,
    /// so a checkout cloned or removed since the last list is reflected
    /// without waiting for the list itself to go stale.
    func surveyProjectDirectories() {
        guard let list = projects.state.value, !list.isEmpty, !projects.surveying else { return }
        projects.surveying = true
        listRunner.run({ ProjectCatalog.survey(list) }, onMain: { [weak self] missing in
            guard let self else { return }
            self.projects.surveying = false
            guard self.projects.missingDirectories != missing else { return }
            self.projects.missingDirectories = missing
            self.updateWorkspaceProjectMenu()
            self.workspace?.refreshCommands()
            self.statusItem?.refreshSubmenus()
        })
    }

    func refreshRecent() {
        let days = preferencesModel.preferences.recentDays
        recent.follow(days: days)
        guard let command, gate.unavailableReason(.sessions) == nil,
              recent.needsRefresh(now: Date()), recent.state.begin() else { return }
        statusItem?.refreshSubmenus()
        listRunner.run({ RecentSessions.fetch(command, days: days) }, onMain: { [weak self] result in
            // A list for another Recent days preference is not this one.
            guard let self, self.command?.binary == command.binary, self.recent.days == days else { return }
            if case let .failure(error) = result {
                Self.logger.error("session list: \(error.message, privacy: .public)")
            }
            self.recent.state.finish(result, at: Date())
            self.workspace?.refreshCommands()
            self.statusItem?.refreshSubmenus()
        })
    }

    /// Read the same resolved default as the CLI at the moment of the action.
    /// A failed read never guesses a destination or starts an agent.
    func resolveLaunchDestination(_ command: AMXCommand, completion: @escaping @MainActor (LaunchBackendPreference) -> Void) {
        let generation = lookup.generation
        store.show(notice: "Checking launch destination…")
        launchRunner.run({ BackendStatus.fetch(command) }, onMain: { [weak self] result in
            guard let self, generation == self.lookup.generation else { return }
            switch result {
            case let .success(status):
                self.preferences.backend = .status(status)
                self.publishPreferences()
                self.statusItem?.refreshSubmenus()
                guard let choice = LaunchBackendPreference.followCLI.resolved(cliBackend: status.launchBackend) else {
                    return self.reportFailure(title: Self.launchFailedTitle, "amx did not report a launch destination. Check amx backend status or choose Workspace in Settings.")
                }
                completion(choice)
            case let .failure(error):
                self.reportFailure(title: Self.launchFailedTitle, "Could not read the CLI launch destination: \(error.message)")
            }
        })
    }

    /// Launch Project starts the project on tmux and shows it in the workspace.
    /// A directory replaces the project's configured one for this launch.
    func launch(_ project: ProjectEntry, directory: String? = nil, destination: LaunchBackendPreference? = nil) {
        guard let command else {
            return reportFailure(title: Self.launchFailedTitle, AMXWording.unavailable(notFound: preferences.binaryMenuProblem))
        }
        if let reason = gate.unavailableReason(.project) { return reportFailure(title: Self.launchFailedTitle, reason) }
        let choice = destination ?? preferencesModel.preferences.launchBackend
        if choice == .followCLI {
            resolveLaunchDestination(command) { [weak self] resolved in
                self?.launch(project, directory: directory, destination: resolved)
            }
            return
        }
        launchInWorkspace(project, directory: directory, command: command)
    }

    /// Launch Project's ⌥ alternate: asks for the folder to launch in,
    /// starting from the project's own, and launches there. Cancelling
    /// launches nothing.
    func launchInChosenFolder(_ project: ProjectEntry) {
        let panel = NSOpenPanel()
        WorkspaceWindowChrome.adopt(panel)
        panel.canChooseFiles = false
        panel.canChooseDirectories = true
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.prompt = "Launch"
        panel.message = "Choose the folder to launch \(project.title) in."
        if !project.directory.isEmpty {
            panel.directoryURL = URL(fileURLWithPath: ProjectCatalog.expandingTilde(project.directory), isDirectory: true)
        }
        NSApp.activate()
        guard panel.runModal() == .OK, let url = panel.url else { return }
        launch(project, directory: url.path)
    }

    /// Launches a project on the private tmux server and shows the workspace
    /// on it: the session's own view as soon as the daemon lists it, and the
    /// window meanwhile.
    func launchInWorkspace(_ project: ProjectEntry, directory: String?, command: AMXCommand) {
        let arguments = ProjectCatalog.workspaceLaunchArguments(for: project, directory: directory)
        let label = "launch \(project.profile)/\(project.title)"
        let progress = Self.launchingNotice(project.title)
        store.show(notice: progress)
        let change = beginChange(Self.launchingChange(project.title))
        launchRunner.run({
            command.json(ProjectLaunchResult.self, arguments, timeout: AMXCommand.launchTimeout, mutates: true)
        }, onMain: { [weak self] result in
            self?.endChange(change)
            self?.finishOpeningInWorkspace(result.map(\.runtimeSessionID), label: label, progress: progress)
        })
    }

    /// Shows the workspace on the runtime session a tmux launch or continue
    /// reports: its own view as soon as the daemon lists it, and the window
    /// meanwhile.
    func finishOpeningInWorkspace(_ result: AMXCommandResult<String>, label: String, progress: String) {
        store.replace(notice: progress, with: nil)
        switch result {
        case let .failure(error):
            Self.logger.error("\(label, privacy: .public) on tmux: \(error.message, privacy: .public)")
            reportFailure(title: "Could not \(label)", error.message)
        case let .success(runtimeSessionID):
            Self.logger.notice("\(label, privacy: .public) on tmux as \(runtimeSessionID, privacy: .public)")
            showInWorkspace(runtimeSessionID)
        case let .partial(runtimeSessionID, status):
            Self.logger.notice("\(label, privacy: .public) on tmux as \(runtimeSessionID, privacy: .public) exited \(status)")
            report("\(label) finished, but a later step failed.")
            showInWorkspace(runtimeSessionID)
        }
    }

    private func showInWorkspace(_ runtimeSessionID: String) {
        let controller = workspaceController()
        controller.show()
        guard !runtimeSessionID.isEmpty else { return }
        controller.open(WorkspaceViewRequest(
            kind: WorkspaceViewRequest.sessionKind, runtimeSessionID: runtimeSessionID, awaited: true
        ))
    }

    /// Recent focuses a live conversation or resumes it on tmux in the workspace.
    func continueConversation(_ conversation: RecentConversation, destination: LaunchBackendPreference? = nil) {
        if let live = store.managedSessions.first(where: { $0.conversation == conversation.identity }) {
            focus(.focusing(live, title: conversation.displayName))
            return
        }
        guard let command else {
            return reportFailure(title: Self.launchFailedTitle, AMXWording.unavailable(notFound: preferences.binaryMenuProblem))
        }
        let choice = destination ?? preferencesModel.preferences.launchBackend
        if choice == .followCLI {
            resolveLaunchDestination(command) { [weak self] resolved in
                self?.continueConversation(conversation, destination: resolved)
            }
            return
        }
        // The operator reads the name; the selector goes to the log only.
        Self.logger.notice("continuing \(conversation.selector, privacy: .public)")
        let label = "continue \(conversation.displayName)"
        let progress = Self.launchingNotice(conversation.displayName)
        store.show(notice: progress)
        let change = beginChange(Self.launchingChange(conversation.displayName))
        let arguments = RecentSessions.workspaceContinueArguments(for: conversation)
        launchRunner.run({
            command.json(SessionContinueResult.self, arguments, timeout: AMXCommand.launchTimeout, mutates: true)
        }, onMain: { [weak self] result in
            self?.endChange(change)
            self?.finishOpeningInWorkspace(result.map(\.runtimeSessionID), label: label, progress: progress)
        })
    }

    /// ⌥ on a session row toggles mute on its runtime session.
    func toggleMute(_ row: MenuSessionRow) { toggleMute(row, banner: false) }

    /// `banner`: a notification's Mute, whose failures are reported where
    /// the operator sees them now rather than only on the menu line.
    func toggleMute(_ row: MenuSessionRow, banner: Bool) {
        guard command != nil else {
            return actionFailed(Self.muteFailedTitle, AMXWording.unavailable(notFound: preferences.binaryMenuProblem), banner: banner)
        }
        if let reason = gate.unavailableReason(.muteToggle) { return actionFailed(Self.muteFailedTitle, reason, banner: banner) }
        guard !row.runtimeSessionID.isEmpty else {
            return actionFailed(Self.muteFailedTitle, "This session is no longer available.", banner: banner)
        }
        toggleMute(runtimeSessionID: row.runtimeSessionID, banner: banner)
    }

    func settleExpectedMute(_ value: MuteToggleResult, key: AttentionCycler.Key) {
        if value.changed {
            store.expectMute(key, muted: value.muted)
        } else {
            store.dropExpectedMute(key)
        }
    }
}
