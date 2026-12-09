import AppKit
import os

// The sidebar table's data source and delegate.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    func numberOfRows(in tableView: NSTableView) -> Int { items.count }

    var pairsWorkspaceNavigation: Bool {
        showOverviewInSidebar
            && (sidebar.tableColumns.first?.width ?? sidebar.bounds.width) >= WorkspaceNavigationCellView.minimumWidth
    }

    func refreshWorkspaceNavigationLayout() {
        guard sidebar.dataSource != nil, pairsWorkspaceNavigation != items.contains(.navigation) else { return }
        reloadSidebar(force: true, allowReorder: true)
    }

    func selectWorkspaceNavigation(_ overview: Bool, focus: Bool = false) {
        showView(overview ? WorkspaceUtilityView.overview.id : WorkspaceUtilityView.dashboard.id, focus: focus)
    }

    func tableView(_ tableView: NSTableView, isGroupRow row: Int) -> Bool {
        switch items[row] {
        case .section, .group: return true
        case .navigation, .overview, .view, .row: return false
        }
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        switch items[row] {
        case .section, .overview, .group: return false
        case .navigation, .view, .row: return true
        }
    }

    /// What the operator's click or key may select: never a heading, and
    /// never nothing. A click on the list's empty space, or ⌘-click on the
    /// selected line, keeps the line selected, so the pane stays where it
    /// is and so does the place restored at the next launch. The workspace
    /// still clears the selection itself (`syncSidebarSelection`).
    func tableView(_ tableView: NSTableView, selectionIndexesForProposedSelection proposed: IndexSet) -> IndexSet {
        let selectable = proposed.filteredIndexSet { $0 < items.count && self.tableView(tableView, shouldSelectRow: $0) }
        if selectable.isEmpty, !applying { return tableView.selectedRowIndexes }
        return selectable
    }

    /// What typing in the list matches: a line's name. The label a cell
    /// exposes starts with glyphs and, for a session, is not its name.
    func tableView(_ tableView: NSTableView, typeSelectStringFor tableColumn: NSTableColumn?, row: Int) -> String? {
        guard row < items.count else { return nil }
        return Self.typeSelectString(items[row])
    }

    static func typeSelectString(_ item: Item) -> String? {
        switch item {
        case let .row(row): return row.displayName
        case let .view(view): return view.displayName
        case .navigation, .section, .overview, .group: return nil
        }
    }

    /// Snapshot the command on the main actor; only the CLI reads run in the background.
    func updateStories() {
        let command = delegate?.workspaceRecapCommand()
        let unavailable = AMXWording.current
        stories.look = { id in
            guard let command else { return .failure(.launchFailed(binary: "amx", reason: unavailable)) }
            return command.json(PromptLook.self, PromptLook.arguments(runtimeSessionID: id))
        }
        stories.lastMessages = { identity in
            guard let command else { return .failure(.launchFailed(binary: "amx", reason: unavailable)) }
            return command.json(WorkspaceTranscript.self, ["session", "show", "--last", "4", "--json", "--", identity.encoded])
        }
        stories.onChange = { [weak self] key in
            guard let self, let index = self.items.firstIndex(where: {
                if case let .row(row) = $0 { return row.key == key }
                return false
            }), index < self.sidebar.numberOfRows else { return }
            let indexes = IndexSet(integer: index)
            self.reload(indexes)
            NSAnimationContext.runAnimationGroup { context in
                if !self.sidebarMotionEnabled() { context.duration = 0 }
                self.sidebar.noteHeightOfRows(withIndexesChanged: indexes)
            }
        }
        let sessions = delegate?.store.managedSessions ?? []
        let asl = MenuBuilder.waitingBySession(delegate?.store.snapshot?.asl.waiting ?? [], sessions: sessions).bySession
        stories.update(sessions.filter { asl[AttentionCycler.key($0)] == nil }, live: delegate?.store.feed == .live)
    }

    func tableView(_ tableView: NSTableView, heightOfRow row: Int) -> CGFloat {
        switch items[row] {
        case .section, .group: return 34
        case let .overview(counts):
            return WorkspaceOverviewCellView.height(for: counts, width: tableView.tableColumns.first?.width ?? tableView.bounds.width)
        case let .view(view) where compactSidebar && view.kind == .terminal && view.besideRuntimeSessionID != nil:
            return 1
        case let .row(row):
            let contentHeight: CGFloat = row.name.isEmpty ? 38 : 54
            let storyHeight: CGFloat = compactSidebar || stories.text(for: row.key).isEmpty ? 0 : 16
            return contentHeight + storyHeight + 2 * WorkspaceSessionRowView.verticalPadding
        case .navigation, .view: return 38
        }
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row line: Int) -> NSView? {
        switch items[line] {
        case .navigation:
            let cell = tableView.makeView(withIdentifier: WorkspaceNavigationCellView.identifier, owner: nil) as? WorkspaceNavigationCellView
                ?? WorkspaceNavigationCellView()
            cell.select(viewSelection)
            for button in cell.buttons {
                button.show(program: programTitles[button.view.id], bell: ringingViews.contains(button.view.id),
                            progress: progresses[button.view.id])
            }
            cell.onSelect = { [weak self] id in _ = self?.showView(id) }
            cell.onMenu = { [weak self] view in
                guard let self else { return nil }
                let menu = NSMenu()
                for item in self.utilityMenuItems(view) { menu.addItem(item) }
                return menu.items.isEmpty ? nil : menu
            }
            return cell
        case let .section(title):
            let cell = tableView.makeView(withIdentifier: WorkspaceGroupCellView.identifier, owner: nil) as? WorkspaceGroupCellView
                ?? WorkspaceGroupCellView()
            cell.show(section: title)
            return cell
        case let .overview(counts):
            let cell = tableView.makeView(withIdentifier: WorkspaceOverviewCellView.identifier, owner: nil) as? WorkspaceOverviewCellView
                ?? WorkspaceOverviewCellView()
            cell.show(counts)
            cell.onSelect = { [weak self] count in self?.selectSection(count) }
            return cell
        case let .view(view):
            if compactSidebar && view.kind == .terminal && view.besideRuntimeSessionID != nil {
                return NSTableCellView(frame: .zero)
            }
            let cell = tableView.makeView(withIdentifier: WorkspaceRowCellView.identifier, owner: nil) as? WorkspaceRowCellView
                ?? WorkspaceRowCellView()
            cell.showCompactTerminals([], selectedID: nil)
            cell.show(view, session: view.aboutRuntimeSessionID.flatMap { sessionNames[$0] },
                      program: programTitles[view.id], bell: ringingViews.contains(view.id),
                      progress: progresses[view.id])
            cell.onClose = { [weak self] in self?.closeView(view.id) }
            cell.showFocusHint(focusHint(for: items[line]))
            return cell
        case let .group(group):
            let cell = tableView.makeView(withIdentifier: WorkspaceGroupCellView.identifier, owner: nil) as? WorkspaceGroupCellView
                ?? WorkspaceGroupCellView()
            cell.show(group)
            cell.onToggle = !group.canCollapse ? nil : { [weak self] in
                self?.setCollapsed(group, !group.collapsed)
            }
            return cell
        case let .row(row):
            let cell = tableView.makeView(withIdentifier: WorkspaceRowCellView.identifier, owner: nil) as? WorkspaceRowCellView
                ?? WorkspaceRowCellView()
            cell.show(row, muteGlyph: glyphs.mute, closing: row.embeddedRuntimeSessionID.map { closing[$0] != nil } ?? false,
                      sessionKey: sessionKey(of: row.key), bell: row.embeddedRuntimeSessionID.map(ringingSessions.contains) ?? false,
                      away: Item.isAway(at: line, in: items), projectFirstLine: sidebarGrouping == .compact,
                      projectTitleColor: projectTitleColors.background(for: row.projectIdentity),
                      story: compactSidebar ? "" : stories.text(for: row.key), now: now())
            if compactSidebar {
                configureCompactTabs(in: cell, for: row)
            } else {
                cell.showCompactTerminals([], selectedID: nil)
            }
            cell.showFocusHint(focusHint(for: items[line]))
            let current = state.row(row.key) != nil
            cell.alphaValue = current ? 1 : 0.5
            cell.closeButton.isEnabled = current
            if !current { cell.detailLabel.stringValue = "Session ended" }
            cell.onClose = { [weak self] in
                guard let self, self.state.row(row.key) != nil else { return }
                self.closeSession(row.key)
            }
            return cell
        }
    }

    /// Session and child-terminal rows carry a small profile-color marker.
    /// Every selection uses the same system accent.
    func tableView(_ tableView: NSTableView, rowViewForRow row: Int) -> NSTableRowView? {
        if items[row] == .navigation { return WorkspaceUnhighlightedRowView() }
        if compactSidebar, case let .view(utility) = items[row],
           utility.kind == .terminal, utility.besideRuntimeSessionID != nil {
            return WorkspaceUnhighlightedRowView()
        }
        let view: WorkspaceRowView
        if case let .view(utility) = items[row], utility.kind == .terminal {
            view = WorkspaceTerminalRowView()
        } else if case let .row(session) = items[row] {
            let sessionView = WorkspaceSessionRowView()
            sessionView.hasStateGlyph = WorkspaceStateSymbol.name(for: session.iconState) != nil
            view = sessionView
        } else {
            view = WorkspaceRowView()
        }
        view.tabColor = profileColor(of: items[row])
        view.selectionBorder.color = .controlAccentColor
        sidebar.syncBandAppearance(view, row: row)
        return view
    }

    /// Terminals listed beneath a session share its profile marker.
    func profileColor(of item: Item) -> NSColor? {
        if case let .view(view) = item,
           let id = view.besideRuntimeSessionID,
           let row = state.row(.embedded(id)) {
            return Self.tabColor(of: .row(row))
        }
        return Self.tabColor(of: item)
    }

    static func tabColor(of item: Item) -> NSColor? {
        guard case let .row(row) = item, let color = row.tabColor else { return nil }
        return NSColor(srgbRed: color.red, green: color.green, blue: color.blue, alpha: 1)
    }

    func tableView(_ tableView: NSTableView, didAdd rowView: NSTableRowView, forRow row: Int) {
        sidebar.syncProjectDivider(rowView, row: row)
        (rowView as? WorkspaceRowView)?.syncCell()
    }

    /// The arrow keys moved the selection: show it, and stay in the sidebar.
    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !applying else { return }
        let index = sidebar.selectedRow
        // The operator cannot empty the list's selection
        // (`selectionIndexesForProposedSelection`); should it empty anyway,
        // the pane stays where it is rather than going blank.
        guard index >= 0, index < items.count else { return }
        switch items[index] {
        case let .row(row): select(row.key)
        case let .view(view): showView(view.id, focus: false)
        case .navigation:
            selectWorkspaceNavigation(viewSelection == WorkspaceUtilityView.overview.id)
        case .section, .overview, .group: select(nil)
        }
    }
}
