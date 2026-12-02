import AppKit
import os

// The sidebar: its rows, dragging them, and its width.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    // MARK: Sidebar

    /// Filtering is a presentation of the complete state. Hidden sessions
    /// still own their terminals and saved ordering.
    var scopedSidebar: WorkspaceState {
        guard selectedGroup != nil || sidebarWaitingOnly else { return state }
        var scoped = WorkspaceState()
        let rows = ProjectCatalog.rows(state.rows, in: selectedGroup, projects: delegate?.workspaceProjects ?? [])
            .filter { !sidebarWaitingOnly || $0.attention }
        scoped.apply(WorkspaceSidebar.groups(rows, order: order, grouping: sidebarGrouping, sorting: sidebarSort))
        if !state.current { scoped.apply(nil) }
        return scoped
    }

    private func refreshGroupFilter() {
        let projects = delegate?.workspaceProjects ?? []
        var groups = ProjectCatalog.groups(projects)
        if let selectedGroup, !groups.contains(selectedGroup) {
            if delegate?.workspaceProjectsLoaded == true, reviewCanClose() { switchGroup(to: nil) }
            else { groups.append(selectedGroup); groups.sort() }
        }
        if delegate?.workspaceProjectsLoaded == true {
            let valid = Set([WorkspaceRestoration.contextKey(nil)] + groups.map { WorkspaceRestoration.contextKey($0) })
            let kept = groupContexts.filter { valid.contains($0.key) }
            if kept != groupContexts {
                groupContexts = kept
                onGroupContextsChanged(kept)
            }
        }
        let waiting = state.rows.filter(\.attention)
        let counts = state.current
            ? Dictionary(uniqueKeysWithValues: ProjectCatalog.groups(projects).map { ($0, ProjectCatalog.rows(waiting, in: $0, projects: projects).count) })
            : [:]
        groupFilter.show(groups: groups, selected: selectedGroup, waiting: counts,
                         totalWaiting: state.current ? waiting.count : nil)
    }

    func selectGroup(_ group: String?) {
        switchGroup(to: selectedGroup == group ? nil : group)
    }

    func reloadSidebar(force: Bool = false, allowReorder: Bool = false) {
        refreshGroupFilter()
        projectTitleColors.update(projects: Set(state.rows.lazy.filter(\.hasProject).map(\.project)))
        let scoped = scopedSidebar
        // A session's terminals follow its row and are closed with it by refresh.
        let listed = state.embeddedRuntimeSessionIDs
        for row in state.rows {
            if let id = row.embeddedRuntimeSessionID {
                sessionNames[id] = row.displayName
                (terminals[id]?.view as? Ghostty.SurfaceView)?.hostName = row.displayName
            }
        }
        let about = Set(views.all.compactMap(\.aboutRuntimeSessionID))
        sessionNames = sessionNames.filter { listed.contains($0.key) || about.contains($0.key) }
        // A closed terminal's ordinal can be reused; never mark its successor.
        groupFocus = groupFocus.filter { views.view($0.value) != nil }
        let own = views.all.filter { view in
            (showOverviewInSidebar || view.kind != .overview)
                && (view.besideRuntimeSessionID.map { !listed.contains($0) } ?? true)
        }
        let counts = sidebarGrouping == .stateThenProject || sidebarGrouping == .projectThenState ? [] : scoped.sectionCounts
        let paired = pairsWorkspaceNavigation
        let navigation = paired ? [Item.navigation] : []
        let separate = own.filter { !paired || ($0.kind != .dashboard && $0.kind != .overview) }
        var wanted = [Item.section(Self.viewsSection)] + navigation + separate.map(Item.view)
            + (counts.isEmpty ? [] : [Item.overview(counts)])
            + scoped.listedGroups.flatMap { group in
                // A collapsed project lists its header only, which still
                // counts what waits under it; so does a state section.
                [Item.group(group)] + (group.collapsed ? [] : group.rows).flatMap { row in
                    [Item.row(row)] + views.terminals(beside: row.embeddedRuntimeSessionID).map(Item.view)
                }
            }
        if sidebarWaitingOnly, scoped.rows.isEmpty {
            wanted.append(.section(state.current ? "No waiting sessions" : "No cached waiting sessions"))
        }
        let holdingHover = sidebar.pointerInside && !Self.hasNewSidebarTargets(wanted, comparedTo: items)
        if !allowReorder, !items.isEmpty, holdingHover || sidebarMenuOpen || dragged != nil {
            if holdingHover, wanted != items, hoverReorderTask == nil {
                hoverReorderTask = Task { [weak self] in
                    try? await Task.sleep(for: .milliseconds(500))
                    guard let self else { return }
                    self.hoverReorderTask = nil
                    guard !self.sidebarMenuOpen, self.dragged == nil else { return }
                    self.reloadSidebar(allowReorder: true)
                }
            }
            wanted = Self.holdingSidebar(items, latest: wanted)
        }
        // Held rows can have a different order from the latest state. Number
        // the physical rows, using current values and omitting ended sessions.
        // Collapsed sessions remain reachable after the visible ones, without
        // leaving gaps in the digits displayed on screen.
        let liveRows = scoped.rows
        let byKey = Dictionary(liveRows.map { ($0.key, $0) }, uniquingKeysWith: { first, _ in first })
        let visible = wanted.compactMap { item -> WorkspaceRow? in
            guard case let .row(row) = item else { return nil }
            return byKey[row.key]
        }
        let visibleKeys = Set(visible.map(\.key))
        sessionShortcutRows = visible + liveRows.filter { !visibleKeys.contains($0.key) }
        let dimmed: CGFloat = state.current ? 1 : 0.5
        let decorations = wanted.map(decoration)
        let ended = IndexSet(wanted.indices.filter { index in
            if case let .row(row) = wanted[index] { return state.row(row.key) == nil }
            return false
        })
        if force || wanted != items || sidebar.alphaValue != dimmed || decorations != drawnDecorations || !ended.isEmpty {
            // A snapshot mostly moves ages and glyphs: only those lines are
            // drawn again, and the pointer's × stays where it is. A line
            // whose ⌘ digit or session name moved is one of them, though
            // its own item is the same: a session started above it, in a
            // collapsed project, or the session beside it was renamed.
            let changedDecorations = IndexSet(decorations.indices.filter {
                $0 >= drawnDecorations.count || decorations[$0] != drawnDecorations[$0]
            })
            var changed = force ? nil : Self.changedLines(from: items, to: wanted)
            changed?.formUnion(ended)
            changed?.formUnion(changedDecorations)
            let previous = items
            let changes = changed == nil && !force && sidebarMotionEnabled() && sidebar.window != nil
                ? Item.structuralChanges(from: previous, to: wanted) : nil
            items = wanted
            sidebar.projectDividers = sidebarGrouping == .compact ? Item.projectDividers(in: wanted) : []
            sidebar.sessionDividers = sidebarGrouping == .compact ? Item.sessionDividers(in: wanted) : []
            drawnDecorations = decorations
            sidebar.alphaValue = dimmed
            if let changed {
                if !changed.isEmpty { reload(changed) }
            } else if let changes, !changes.isEmpty, changes.count <= 12 {
                animateSidebar(from: previous, to: wanted, changes: changes, changedDecorations: changedDecorations)
            } else {
                applying = true
                sidebar.reloadData()
                applying = false
                syncHover(IndexSet(integersIn: 0..<sidebar.numberOfRows))
            }
        }
        updateStories()
        syncSidebarSelection()
        updateWorkingTimer()
        reloadInspector()
        if isSwitching { switcher.update(switcherEntries()) }
        continueChoosingGroupPlace()
    }

    /// State changes pulse the session's current line without moving the
    /// keyboard, scrolling, or opening collapsed groups. First sightings and
    /// changes to names, ages, or other metadata do not flash.
    func flashStateChanges(from previous: [WorkspaceRow]) {
        let states = Dictionary(previous.map { ($0.key, $0.iconState) }, uniquingKeysWith: { first, _ in first })
        for item in items {
            guard case let .row(row) = item, let before = states[row.key], before != row.iconState else { continue }
            pendingSidebarFlashes[row.key] = row.iconState
        }
        flushSidebarFlashes()
    }

    private func flushSidebarFlashes() {
        guard sidebarAnimations == 0 else { return }
        let pending = pendingSidebarFlashes
        pendingSidebarFlashes.removeAll()
        for (index, item) in items.enumerated() {
            guard case let .row(row) = item, pending[row.key] == row.iconState else { continue }
            (sidebar.rowView(atRow: index, makeIfNecessary: true) as? WorkspaceRowView)?.flash(color: sidebarFlashColor(at: index), pulseDuration: 0.35, pulses: 1)
        }
    }

    private func animateSidebar(from previous: [Item], to wanted: [Item], changes: [Item.Change],
                                changedDecorations: IndexSet) {
        let position = sidebar.enclosingScrollView?.contentView.bounds.origin
        // A row can inherit a different project label after a move even when
        // its own content is unchanged. Refresh shifted rows, group counts,
        // and decorations compared before the drawn snapshot was replaced.
        let changed = IndexSet(wanted.indices.filter { index in
            index >= previous.count || previous[index] != wanted[index]
        }).union(changedDecorations)
        sidebarAnimations += 1
        NSAnimationContext.runAnimationGroup { context in
            context.duration = WorkspaceMotion.disclosure
            applying = true
            items = previous
            sidebar.beginUpdates()
            for change in changes {
                switch change {
                case let .remove(index):
                    items.remove(at: index)
                    sidebar.removeRows(at: IndexSet(integer: index), withAnimation: .effectFade)
                case let .insert(index, target):
                    items.insert(wanted[target], at: index)
                    sidebar.insertRows(at: IndexSet(integer: index), withAnimation: .effectFade)
                case let .move(source, destination):
                    items.insert(items.remove(at: source), at: destination)
                    sidebar.moveRow(at: source, to: destination)
                }
            }
            items = wanted
            sidebar.endUpdates()
            sidebar.projectDividers = sidebarGrouping == .compact ? Item.projectDividers(in: wanted) : []
            sidebar.sessionDividers = sidebarGrouping == .compact ? Item.sessionDividers(in: wanted) : []
            applying = false
            if !changed.isEmpty { reload(changed) }
            syncSidebarSelection()
            if let position, let scroll = sidebar.enclosingScrollView {
                scroll.contentView.scroll(to: position)
                scroll.reflectScrolledClipView(scroll.contentView)
            }
        } completionHandler: { [weak self] in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.sidebarAnimations -= 1
                self.syncHover(IndexSet(integersIn: 0..<self.sidebar.numberOfRows))
                self.flushSidebarFlashes()
            }
        }
    }

    /// Follow the displayed section, including Pinned and Needs attention.
    /// While reordering is held, that section may differ from the new state.
    private func sidebarFlashColor(at index: Int) -> NSColor {
        Item.bands(in: items).last { $0.lines.lowerBound <= index }?.band.color
            ?? NSColor.controlAccentColor.withAlphaComponent(0.35)
    }

    /// What a line draws that its item does not carry: a session's ⌘ digit,
    /// or the name and profile marker inherited by a view.
    private func decoration(_ item: Item) -> LineDecoration {
        let label: String?
        switch item {
        case let .row(row): label = sessionKey(of: row.key)
        case let .view(view): label = view.aboutRuntimeSessionID.flatMap { sessionNames[$0] }
        case .navigation, .section, .overview, .group: label = nil
        }
        return LineDecoration(label: label, profileColor: profileColor(of: item))
    }

    func syncSidebarSelection() {
        for (index, item) in items.enumerated() where item == .navigation {
            (sidebar.view(atColumn: 0, row: index, makeIfNecessary: false) as? WorkspaceNavigationCellView)?.select(viewSelection)
        }
        noteGroupFocus()
        syncCompactTerminalTabs()
        syncFocusHints()
        let wanted = shownLine.map { IndexSet(integer: $0) } ?? IndexSet()
        guard sidebar.selectedRowIndexes != wanted else { return }
        applying = true
        sidebar.selectRowIndexes(wanted, byExtendingSelection: false)
        applying = false
    }

    private func syncCompactTerminalTabs() {
        guard compactSidebar else { return }
        for (index, item) in items.enumerated() {
            guard index < sidebar.numberOfRows, case let .row(row) = item,
                  let cell = sidebar.view(atColumn: 0, row: index, makeIfNecessary: false) as? WorkspaceRowCellView
            else { continue }
            configureCompactTabs(in: cell, for: row)
        }
    }

    /// Remembers which line of the shown session's group has focus: one of
    /// its terminals, or the harness itself.
    func noteGroupFocus() {
        if let viewSelection {
            guard let session = views.view(viewSelection)?.besideRuntimeSessionID else { return }
            groupFocus[session] = viewSelection
        } else if let session = state.selection?.runtimeSessionID, !reviewSelected {
            groupFocus[session] = nil
        }
    }

    /// Where a line's focus hint goes, if the line belongs to a session group.
    func focusHint(for item: Item) -> WorkspaceRowCellView.FocusHint? {
        switch item {
        case let .row(row):
            guard let session = row.embeddedRuntimeSessionID else { return nil }
            guard let terminal = groupFocus[session], views.view(terminal) != nil else { return .session }
            // A terminal listed on a line of its own carries the hint instead.
            return compactSidebar ? .terminal(terminal) : nil
        case let .view(view):
            guard !compactSidebar, let session = view.besideRuntimeSessionID,
                  groupFocus[session] == view.id else { return nil }
            return .session
        case .navigation, .section, .overview, .group:
            return nil
        }
    }

    private func syncFocusHints() {
        for (index, item) in items.enumerated() where index < sidebar.numberOfRows {
            (sidebar.view(atColumn: 0, row: index, makeIfNecessary: false) as? WorkspaceRowCellView)?
                .showFocusHint(focusHint(for: item))
        }
    }

    private func configureCompactTabs(in cell: WorkspaceRowCellView, for row: WorkspaceRow) {
        let terminals = views.terminals(beside: row.embeddedRuntimeSessionID)
        var details: [String: String] = [:]
        for terminal in terminals {
            let program = terminal.detail(session: nil, program: programTitles[terminal.id])
            if let progress = progresses[terminal.id] {
                let status = WorkspaceRowCellView.progressText(progress)
                details[terminal.id] = program.isEmpty ? status : "\(status) · \(program)"
            } else {
                details[terminal.id] = program
            }
        }
        cell.onSelectTerminal = { [weak self] id in _ = self?.showView(id) }
        cell.onCloseTerminal = { [weak self] id in self?.closeView(id) }
        cell.onTerminalMenu = { [weak self] id in
            guard let self, let index = self.items.firstIndex(where: {
                if case let .view(view) = $0 { return view.id == id }
                return false
            }) else { return nil }
            let menu = NSMenu()
            for item in self.contextMenuItems(forRow: index) { menu.addItem(item) }
            return menu.items.isEmpty ? nil : menu
        }
        cell.showCompactTerminals(terminals, selectedID: viewSelection, ringing: ringingViews, details: details)
    }

    /// The line of what the pane is on, if the list has it.
    private var shownLine: Int? {
        items.firstIndex { item in
            switch item {
            case let .view(view): return view.id == viewSelection
            case let .row(row): return viewSelection == nil && row.key == state.selection
            case .navigation: return viewSelection == WorkspaceUtilityView.dashboard.id || viewSelection == WorkspaceUtilityView.overview.id
            case .section, .overview, .group: return false
            }
        }
    }

    /// The session the pane is on, or the one a terminal it is on is beside.
    private var shownSessionKey: AttentionCycler.Key? {
        guard let viewSelection else { return state.selection }
        return views.all.first { $0.id == viewSelection }?.besideRuntimeSessionID.map { .embedded($0) }
    }

    /// Finds what the pane is on in the list: a hidden sidebar is shown, a
    /// collapsed project or state section holding the line is expanded, and the line is
    /// scrolled into view and flashes. The keyboard stays where it is.
    /// False when the list has no line for it.
    @discardableResult
    func revealInSidebar(emphasized: Bool = true) -> Bool {
        if let key = shownSessionKey, let row = state.row(key), sidebarWaitingOnly, !row.attention {
            setSidebarWaitingOnly(false)
        }
        if let key = shownSessionKey, state.row(key) != nil, scopedSidebar.row(key) == nil {
            selectedGroup = nil
            reloadSidebar(allowReorder: true)
        }
        if isSidebarCollapsed {
            setSidebarCollapsed(false)
            window.layoutIfNeeded()
        }
        if shownLine == nil, let key = shownSessionKey { expandGroups(of: key) }
        guard let index = shownLine else { return false }
        syncSidebarSelection()
        sidebar.scrollRowToVisible(index)
        (sidebar.rowView(atRow: index, makeIfNecessary: true) as? WorkspaceRowView)?.flash(color: sidebarFlashColor(at: index), pulseDuration: emphasized ? 0.32 : 0.16, pulses: 1)
        if emphasized, !isInspectorCollapsed, let key = shownSessionKey { inspector.revealWaiting(key) }
        return true
    }

    /// The overview line wraps its chips to the sidebar's width, so its
    /// height follows a new width or new counts.
    func noteOverviewHeight(in indexes: IndexSet? = nil) {
        guard let line = items.firstIndex(where: { if case .overview = $0 { return true } else { return false } }),
              indexes?.contains(line) ?? true else { return }
        sidebar.noteHeightOfRows(withIndexesChanged: IndexSet(integer: line))
    }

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
    private func updateStories() {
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
                      projectTitleColor: row.hasProject ? projectTitleColors.background(for: row.project) : nil,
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

    // MARK: Dragging

    static let dragType = NSPasteboard.PasteboardType("io.github.sglavoie.agentmux.workspace-line")

    /// Where the line at `index` may be dropped, as the lines it would land
    /// above; the last is the line after its last sibling. A session goes
    /// among the sessions of its project and a terminal among the ones
    /// beside its session; no other line moves.
    func dropSlots(forItemAt index: Int) -> [Int] {
        if sidebarSort != .manual, items.indices.contains(index), case .row = items[index] { return [] }
        return Item.dropSlots(forItemAt: index, in: items)
    }

    /// The slot a line dragged from `index` takes when it is let go over
    /// `proposed`: the first one at or below it. Nil outside the line's
    /// project or session, and where it would land back where it is.
    func dropSlot(forItemAt index: Int, proposed: Int) -> Int? {
        guard !dropSlots(forItemAt: index).isEmpty else { return nil }
        return Item.dropSlot(forItemAt: index, proposed: proposed, in: items)
    }

    /// Moves the line at `index` to above the line at `proposed`; false when
    /// it may not go there.
    @discardableResult
    func moveItem(at index: Int, to proposed: Int) -> Bool {
        guard let slot = dropSlot(forItemAt: index, proposed: proposed) else { return false }
        switch items[index] {
        case .navigation, .section, .overview, .group:
            return false
        case let .row(row):
            guard let group = scopedSidebar.groups.first(where: { $0.rows.contains { $0.key == row.key } }),
                  !group.needsAttention else { return false }
            var keys = group.rows.map(\.key).filter { $0 != row.key }
            var at = keys.count
            if slot < items.count, case let .row(next) = items[slot] { at = keys.firstIndex(of: next.key) ?? at }
            keys.insert(row.key, at: at)
            // Keep the saved places of siblings temporarily in Needs
            // attention, and of sessions in other states or group scopes.
            let separatePin = row.pinned
            let base = separatePin
                ? WorkspaceSidebar.groups(state.rows, order: order, prioritizeAttention: false).first(where: \.pinned)?.rows
                : sidebarGrouping == .compact ? state.rows.filter { !$0.pinned }
                : WorkspaceSidebar.projectRows(state.rows, in: row.project, order: order)
            let moved = Set(keys)
            var next = keys.makeIterator()
            let saved = (base?.map(\.key) ?? keys).map { moved.contains($0) ? next.next() ?? $0 : $0 }
            if separatePin {
                order.setPinned(saved)
            } else if sidebarGrouping == .compact {
                order.setFlat(saved)
            } else {
                order.set(saved, for: row.project)
            }
            state.arrange(order, grouping: sidebarGrouping, sorting: sidebarSort)
            delegate?.workspaceOrderChanged(order)
        case let .view(view):
            var next: String?
            if slot < items.count, case let .view(other) = items[slot], other.besideRuntimeSessionID == view.besideRuntimeSessionID {
                next = other.id
            }
            views.moveTerminal(view.id, before: next)
        }
        reloadSidebar(allowReorder: true)
        // The waiting sessions are listed in the order they have here.
        reloadInspector()
        return true
    }

    private func draggedIndex() -> Int? {
        guard let dragged else { return nil }
        return items.firstIndex { item in
            switch item {
            case let .row(row): return dragged == .session(row.key)
            case let .view(view): return dragged == .view(view.id)
            case .navigation, .section, .overview, .group: return false
            }
        }
    }

    /// A line is dragged only when there is somewhere else for it to go.
    func tableView(_ tableView: NSTableView, pasteboardWriterForRow row: Int) -> NSPasteboardWriting? {
        guard dropSlots(forItemAt: row).count > 2 else { return nil }
        let item = NSPasteboardItem()
        item.setString("", forType: Self.dragType)
        return item
    }

    func tableView(_ tableView: NSTableView, draggingSession session: NSDraggingSession, willBeginAt screenPoint: NSPoint, forRowIndexes rowIndexes: IndexSet) {
        dragged = nil
        guard let index = rowIndexes.first, items.indices.contains(index) else { return }
        switch items[index] {
        case let .row(row): dragged = .session(row.key)
        case let .view(view): dragged = .view(view.id)
        case .navigation, .section, .overview, .group: break
        }
    }

    func tableView(_ tableView: NSTableView, draggingSession session: NSDraggingSession, endedAt screenPoint: NSPoint, operation: NSDragOperation) {
        dragged = nil
        reloadSidebar()
    }

    func tableView(_ tableView: NSTableView, validateDrop info: NSDraggingInfo, proposedRow row: Int, proposedDropOperation dropOperation: NSTableView.DropOperation) -> NSDragOperation {
        guard info.draggingSource as? NSTableView === sidebar, let index = draggedIndex(),
              let slot = dropSlot(forItemAt: index, proposed: row) else { return [] }
        tableView.setDropRow(slot, dropOperation: .above)
        return .move
    }

    func tableView(_ tableView: NSTableView, acceptDrop info: NSDraggingInfo, row: Int, dropOperation: NSTableView.DropOperation) -> Bool {
        guard info.draggingSource as? NSTableView === sidebar, let index = draggedIndex() else { return false }
        return moveItem(at: index, to: row)
    }

    /// A click on a row focuses it and scrolls the whole line into view; one
    /// on a project's header collapses or expands the project.
    @objc func rowClicked(_ sender: Any?) {
        let index = sidebar.clickedRow
        focusItem(at: index)
        guard index >= 0, index < items.count, tableView(sidebar, shouldSelectRow: index) else { return }
        // Focusing may have reloaded the list: scroll to where the line is now.
        let selected = sidebar.selectedRow
        sidebar.scrollRowToVisible(selected >= 0 ? selected : index)
        // NSTableView can reclaim first responder after its action returns.
        // Finish the explicit click's focus transfer once mouse tracking ends.
        // Only return focus while the clicked place is still shown and the
        // table still has the keyboard.
        guard let clickedPlace = place else { return }
        DispatchQueue.main.async { [weak self] in
            guard let self, self.isOpen, self.place == clickedPlace,
                  self.window.firstResponder === self.sidebar else { return }
            self.updateContent(focus: true)
        }
    }

    /// Gives the keyboard to the session list: the arrow keys then move the
    /// selection and Return goes into what is selected. A hidden list is
    /// shown first.
    func focusSidebar() {
        setSidebarCollapsed(false)
        window.makeFirstResponder(sidebar)
    }

    /// Whether the sidebar is hidden and the pane has the whole window.
    var isSidebarCollapsed: Bool {
        _ = window
        return sidebarItem?.isCollapsed ?? false
    }

    @objc func toggleSidebar(_ sender: Any? = nil) {
        setSidebarCollapsed(!isSidebarCollapsed, animated: true)
    }

    func setSidebarCollapsed(_ collapsed: Bool, animated: Bool = false) {
        guard collapsed != isSidebarCollapsed, let sidebarItem else { return }
        WorkspaceMotion.collapse(sidebarItem, to: collapsed, animated: animated)
    }

    /// The sidebar was hidden or shown, by its buttons, the menu, or a drag
    /// of the divider.
    func sidebarCollapseChanged() {
        let collapsed = sidebarItem?.isCollapsed ?? false
        guard collapsed != reportedCollapsed else { return }
        reportedCollapsed = collapsed
        if collapsed, window.firstResponder === window
            || (window.firstResponder as? NSView)?.isDescendant(of: sidebar) == true {
            // A list that cannot be seen does not keep the keyboard.
            focusListOrPane()
        }
        delegate?.workspaceSidebarCollapsedChanged(collapsed)
    }

    /// Gives the keyboard to the session list, so the arrow keys work; while
    /// the list is hidden, to what the pane shows instead: its terminal, the
    /// placeholder's button, or else the window. A list that cannot be seen
    /// must not switch sessions under keys typed into it.
    func focusListOrPane() {
        guard isSidebarCollapsed else {
            window.makeFirstResponder(sidebar)
            return
        }
        var shown: NSView?
        if case let .terminal(id) = content { shown = terminals[id]?.view }
        if case let .view(id) = content { shown = viewTerminals[id]?.view }
        if case .review = content { shown = reviewView }
        if let shown, !shown.isHidden, window.makeFirstResponder(shown) { return }
        if !placeholder.isHidden, !placeholder.button.isHidden, window.makeFirstResponder(placeholder.button) { return }
        window.makeFirstResponder(nil)
    }

    // MARK: Widths

    static let sidebarWidths: ClosedRange<CGFloat> = 180...720

    static let inspectorWidths: ClosedRange<CGFloat> = 220...720

    static let defaultSidebarWidth: CGFloat = 240

    static let defaultInspectorWidth: CGFloat = 260

    /// The width to open at: the saved one, kept within what the item
    /// allows, else the default.
    static func width(_ saved: CGFloat?, default fallback: CGFloat, in range: ClosedRange<CGFloat>) -> CGFloat {
        guard let saved, saved.isFinite, saved > 0 else { return fallback }
        return min(max(saved, range.lowerBound), range.upperBound)
    }

    /// The split view was laid out again: by a drag of a divider, a hidden
    /// item shown, or the window resized. The width of what is shown is
    /// reported when it changed; a hidden one reports nothing.
    func splitResized() {
        if isOpen && isSplit { fitPanes() }
        let sidebarShown = sidebarItem.flatMap { $0.isCollapsed ? nil : $0.viewController.view.frame.width }
        let inspectorShown = inspectorItem.flatMap { $0.isCollapsed ? nil : $0.viewController.view.frame.width }
        // Mid-animation an item is narrower than it may be, so a width is
        // kept only within its limits.
        let sidebar = sidebarShown.flatMap { Self.sidebarWidths.contains($0) ? $0 : nil }
        let inspector = inspectorShown.flatMap { Self.inspectorWidths.contains($0) ? $0 : nil }
        let sidebarChanged = sidebar != nil && sidebar != reportedSidebarWidth
        let inspectorChanged = inspector != nil && inspector != reportedInspectorWidth
        guard sidebarChanged || inspectorChanged else { return }
        if sidebarChanged {
            reportedSidebarWidth = sidebar
            noteOverviewHeight()
        }
        if inspectorChanged { reportedInspectorWidth = inspector }
        delegate?.workspaceLayoutChanged(sidebarWidth: sidebarChanged ? sidebar : nil,
                                         inspectorWidth: inspectorChanged ? inspector : nil)
    }
}
