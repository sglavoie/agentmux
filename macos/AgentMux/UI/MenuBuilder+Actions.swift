import AppKit

extension MenuBuilder {
    // MARK: Actions

    /// The action items after the sessions: Open Workspace, Open Dashboard,
    /// and Next Waiting Session, then the Launch Project, Recent, and
    /// Notifications submenus.
    static func actionEntries(_ input: ActionsInput) -> [MenuEntry] {
        var entries: [MenuEntry] = [.separator, .action(.openWorkspace, "Open Workspace")]
        entries.append(.action(.openDashboard, "Open Dashboard"))
        if !input.feedLive {
            entries.append(.unavailableAction(.nextAttention, HotKeyPreference.nextAttention.label, reason: DaemonPhrase.notConnected))
        } else if input.waiting == 0 {
            entries.append(.unavailableAction(.nextAttention, HotKeyPreference.nextAttention.label, reason: "No session is waiting"))
        } else {
            entries.append(.action(.nextAttention, HotKeyPreference.nextAttention.label))
        }
        entries.append(.submenuRef(.projects, "Launch Project", reason: input.gate.unavailableReason(.project)))
        entries.append(.submenuRef(.recent, "Recent", reason: input.gate.unavailableReason(.sessions)))
        // A daemon too old to snooze leaves the submenu open, to say so and
        // offer the Restart Daemon its reason names.
        let notifications = input.feedLive ? nil : DaemonPhrase.notConnected
        entries.append(.submenuRef(.notifications, "Notifications", reason: notifications))
        return entries
    }

    static let snoozeUnsupported = "Daemon too old to snooze — \(restartHint)"
    /// Why a timed snooze is greyed out while a longer one is in force.
    static let snoozeLonger = "Already snoozed for longer"
    /// The end of every notice that sends the operator to Restart Daemon;
    /// wherever one is shown, the menu offers the item it names.
    static let restartHint = "choose Restart Daemon"

    static func entries(for submenu: MenuSubmenu, _ input: ActionsInput) -> [MenuEntry] {
        switch submenu {
        case .projects:
            return [.info("Launch in \(input.launchBackend.destination(cliBackend: input.cliLaunchBackend)) · \(input.launchBackend.source(cliSource: input.cliLaunchBackendSource))"),
                    .action(.launchSettings, "Launch Settings…"), .separator]
                + scopedProjectEntries(input)
        case .recent: return recentEntries(input)
        case .notifications: return notificationEntries(input)
        }
    }

    /// The longest a line of text in the menu runs before it is cut.
    static let menuLineLimit = 100

    /// A line of text as a menu item shows it: its first line, cut at a word
    /// within `menuLineLimit` with an ellipsis, and the whole text as the
    /// tooltip when anything was left out. An error from amx can run to
    /// several lines and hundreds of characters, which would otherwise widen
    /// the whole menu.
    static func menuLine(_ text: String) -> (title: String, toolTip: String?) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let first = trimmed.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        guard first.count > menuLineLimit || first != trimmed else { return (trimmed, nil) }
        guard first.count > menuLineLimit else { return (first + " …", trimmed) }
        var cut = String(first.prefix(menuLineLimit))
        if let space = cut.lastIndex(of: " "), cut.distance(from: cut.startIndex, to: space) > menuLineLimit / 2 {
            cut = String(cut[..<space])
        }
        return (cut.trimmingCharacters(in: .whitespaces.union(.punctuationCharacters)) + "…", trimmed)
    }

    /// Projects under one header per profile. A project whose directory is
    /// missing stays listed, greyed out, with the directory as the reason.
    static func projectEntries(_ state: FetchState<[ProjectEntry]>, missing: Set<String> = [], group: String? = nil) -> [MenuEntry] {
        guard let all = state.value else {
            if let error = state.error { return [.info("Could not list projects: \(error)")] }
            return [.info("Loading…")]
        }
        let projects = group.map { name in all.filter { $0.groups.contains(name) } } ?? all
        var entries: [MenuEntry] = []
        if projects.isEmpty {
            entries.append(.info(group.map { "No projects in \($0)" } ?? "No configured projects"))
        }
        for (profile, members) in ProjectCatalog.grouped(projects) {
            entries.append(.header(profile.isEmpty ? "(no profile)" : profile))
            entries += members.map { project in
                missing.contains(project.directory)
                    ? .unavailableProject(project, reason: "Directory not found: \(project.directory)")
                    : .action(.launchProject(project), project.title)
            }
        }
        if let error = state.error {
            entries.append(.separator)
            entries.append(.info("Last refresh failed: \(error)"))
        }
        return entries
    }

    static func scopedProjectEntries(_ input: ActionsInput) -> [MenuEntry] {
        guard let group = input.projectGroup else {
            return projectEntries(input.projects, missing: input.missingProjectDirectories)
        }
        return [.header("Group: \(group)")]
            + projectEntries(input.projects, missing: input.missingProjectDirectories, group: group)
            + [.separator, .actionSubmenu("All projects", projectEntries(input.projects, missing: input.missingProjectDirectories))]
    }

    /// The most recently active conversations, newest first.
    static func recentEntries(_ input: ActionsInput) -> [MenuEntry] {
        let state = input.recent
        guard let conversations = state.value else {
            if let error = state.error { return [.info("Could not list conversations: \(error)")] }
            return [.info("Loading…")]
        }
        var entries: [MenuEntry] = []
        let top = RecentSessions.top(conversations, limit: input.recentLimit)
        if top.isEmpty {
            entries.append(.info(input.recentDays == 1 ? "No conversations in the last day" : "No conversations in the last \(input.recentDays) days"))
        }
        for conversation in top {
            let live = input.liveConversations.contains(conversation.identity)
            entries.append(.action(.continueConversation(conversation), recentTitle(conversation, live: live, now: input.now)))
        }
        if state.loading {
            entries.append(.info("Refreshing…"))
        } else if let error = state.error {
            entries.append(.separator)
            entries.append(.info("Last refresh failed: \(error)"))
        }
        return entries
    }

    /// `api · claude · 3h · fix the flaky retry test`, with `· live` for a
    /// conversation a session is running now.
    static func recentTitle(_ conversation: RecentConversation, live: Bool, now: Date) -> String {
        var parts: [String] = []
        parts.append(recentProjectName(conversation))
        if !conversation.harness.isEmpty { parts.append(conversation.harness) }
        if live {
            parts.append("live")
        } else if let lastAt = conversation.lastAt {
            parts.append(AgeFormatter.string(since: lastAt, now: now, style: .compact))
        }
        let snippet = conversation.snippet
            .split(whereSeparator: \.isNewline).first.map(String.init)?
            .trimmingCharacters(in: .whitespaces) ?? ""
        if !snippet.isEmpty {
            parts.append(snippet.count > snippetLimit ? String(snippet.prefix(snippetLimit - 1)) + "…" : snippet)
        }
        return parts.joined(separator: " · ")
    }

    static func recentProjectName(_ conversation: RecentConversation) -> String {
        let name = conversation.project.isEmpty
            ? (conversation.cwd as NSString).lastPathComponent : conversation.project
        return name.isEmpty ? conversation.id : name
    }

    static func quickStartTitle(_ conversation: RecentConversation, now: Date) -> String {
        let title = menuLine(conversation.conversationTitle).title
        let age = conversation.lastAt.map { AgeFormatter.string(since: $0, now: now, style: .compact) }
        return ([title, recentProjectName(conversation)] + (age.map { [$0] } ?? [])).joined(separator: " · ")
    }

    static let snippetLimit = 48

    /// The snooze line and choices, then the read-only quiet hours.
    static func notificationEntries(_ input: ActionsInput) -> [MenuEntry] {
        guard let notification = input.notification else {
            return [.info(DaemonPhrase.notConnected)]
        }
        guard input.snoozeSupported else {
            return [.info(snoozeUnsupported), daemonAction(.restartDaemon, "Restart Daemon", busy: input.daemonBusy)]
        }
        let snooze = SnoozeState(notification)
        let snoozed = snooze.isSnoozed(now: input.now)
        var entries: [MenuEntry] = [.info(snooze.description(now: input.now))]
        for choice in SnoozeChoice.allCases {
            let title = choice.title(now: input.now)
            if choice == .resume, !snoozed {
                entries.append(.unavailable(title, reason: SnoozeChoice.notSnoozed))
            } else if choice == .untilResumed, snooze.indefinite {
                entries.append(.unavailable(title, reason: "Already snoozed until resumed"))
            } else if snooze.wouldShorten(to: choice, now: input.now) {
                entries.append(.unavailable(title, reason: Self.snoozeLonger))
            } else {
                entries.append(.action(.snooze(choice), title))
            }
        }
        entries.append(.separator)
        if notification.quietHours.isEmpty {
            entries.append(.info("Quiet hours: off"))
        } else {
            entries.append(.info("Quiet hours: \(notification.quietHours)\(notification.quietNow ? " (now)" : "")"))
        }
        if !input.configPath.isEmpty {
            entries.append(.info("Set in \(input.configPath)"))
        }
        return entries
    }
}
