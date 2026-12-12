import AppKit
import os

// The sidebar: its rows and their reload.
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
        projectTitleColors.update(projects: Set(state.rows.lazy.compactMap(\.projectIdentity)))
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
        groupFocus = groupFocus.filter { views.view($0.value)?.besideRuntimeSessionID == $0.key }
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

    func configureCompactTabs(in cell: WorkspaceRowCellView, for row: WorkspaceRow) {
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
        for button in cell.compactTerminalButtons { button.dragSource = self }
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
}
