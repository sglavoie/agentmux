import AppKit
import SwiftUI
import os

// The sidebar's context menus.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    /// The menu a right-click on the session list shows: what can be done to
    /// the line under the pointer. A line with nothing to offer shows no menu
    /// (`WorkspaceSidebarView.hasMenu`).
    func menuWillOpen(_ menu: NSMenu) { sidebarMenuOpen = true }

    func menuDidClose(_ menu: NSMenu) {
        sidebarMenuOpen = false
        reloadSidebar()
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        for item in contextMenuItems(forRow: sidebar.clickedRow) { menu.addItem(item) }
    }

    static let newTerminalTitle = "New Terminal Below"
    static let newSessionTitle = "New Session Below…"

    static let copyRuntimeSessionIDTitle = "Copy Runtime Session ID"

    func contextMenuItems(forRow index: Int) -> [NSMenuItem] {
        if index < 0 { return listMenuItems() }
        guard index < items.count else { return [] }
        switch items[index] {
        case let .row(row): return state.row(row.key).map(sessionMenuItems) ?? []
        case let .view(view): return utilityMenuItems(view)
        case let .group(group): return groupMenuItems(group)
        case .navigation, .section, .overview: return []
        }
    }

    func utilityMenuItems(_ view: WorkspaceUtilityView) -> [NSMenuItem] {
        // The Dashboard and the Overview have nothing to close until their
        // program runs.
        guard !view.isPermanent || viewTerminals[view.id] != nil else { return [] }
        let close = NSMenuItem(title: Self.closeTitle, action: #selector(closeClickedView(_:)), keyEquivalent: "")
        close.representedObject = view.id
        close.target = self
        var items: [NSMenuItem] = []
        if view.canName {
            let name = NSMenuItem(title: Self.nameTerminalTitle, action: #selector(nameClickedTerminal(_:)), keyEquivalent: "")
            name.representedObject = view.id
            name.target = self
            items.append(name)
        }
        if compactSidebar, view.kind == .terminal, let beside = view.besideRuntimeSessionID {
            let terminals = views.terminals(beside: beside)
            if let position = terminals.firstIndex(where: { $0.id == view.id }), terminals.count > 1 {
                for (title, offset) in [("Move Terminal Left", -1), ("Move Terminal Right", 1)] {
                    let move = NSMenuItem(title: title, action: #selector(moveClickedTerminal(_:)), keyEquivalent: "")
                    move.representedObject = [view.id, offset] as [Any]
                    move.target = self
                    move.isEnabled = terminals.indices.contains(position + offset)
                    items.append(move)
                }
            }
        }
        return items + [close]
    }

    @objc private func nameClickedTerminal(_ sender: Any?) {
        guard let id = (sender as? NSMenuItem)?.representedObject as? String else { return }
        nameTerminal(id)
    }

    @objc private func moveClickedTerminal(_ sender: Any?) {
        guard let values = (sender as? NSMenuItem)?.representedObject as? [Any],
              values.count == 2, let id = values[0] as? String, let offset = values[1] as? Int,
              let view = views.view(id), let beside = view.besideRuntimeSessionID else { return }
        let terminals = views.terminals(beside: beside)
        guard let index = terminals.firstIndex(where: { $0.id == id }),
              terminals.indices.contains(index + offset) else { return }
        let destination = offset < 0 ? terminals[index - 1].id
            : terminals.indices.contains(index + 2) ? terminals[index + 2].id : nil
        views.moveTerminal(id, before: destination)
        reloadSidebar(allowReorder: true)
    }

    /// The list's empty space: where to go, and what to open, as the main
    /// menu offers them. Each goes to the app, as the main menu's do.
    private func listMenuItems() -> [NSMenuItem] {
        let entries: [(String, Selector)] = [
            ("Go to…", #selector(AppDelegate.showSwitcher(_:))),
            ("New Shell", #selector(AppDelegate.newShellFromMenu(_:))),
            ("Dashboard", #selector(AppDelegate.openDashboardFromMenu(_:))),
            ("Overview", #selector(AppDelegate.openOverviewFromMenu(_:))),
        ]
        return entries.map { title, action in
            let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
            item.target = delegate
            return item
        }
    }

    static let collapseProjectTitle = "Collapse Project"

    static let expandProjectTitle = "Expand Project"

    static let collapsePinnedTitle = "Collapse Pinned"

    static let expandPinnedTitle = "Expand Pinned"

    static let collapseSectionTitle = "Collapse Section"

    static let expandSectionTitle = "Expand Section"


    static let reattachTitle = "Reattach"

    private func groupMenuItems(_ group: WorkspaceGroup) -> [NSMenuItem] {
        guard group.canCollapse else { return [] }
        let title = group.branch != nil
            ? (group.collapsed ? "Expand Branch" : "Collapse Branch")
            : group.isSectionHeading
            ? (group.collapsed ? Self.expandSectionTitle : Self.collapseSectionTitle)
            : group.pinned
            ? (group.collapsed ? Self.expandPinnedTitle : Self.collapsePinnedTitle)
            : (group.collapsed ? Self.expandProjectTitle : Self.collapseProjectTitle)
        let toggle = NSMenuItem(title: title, action: #selector(toggleClickedGroup(_:)), keyEquivalent: "")
        toggle.representedObject = WorkspaceOrder.groupToken(group)
        toggle.target = self
        return [toggle] + (group.isSectionHeading || group.pinned || group.isFlat ? [] : reviewMenuItems(rows: state.rows.filter { $0.project == group.project }, project: group.project))
    }

    @objc private func toggleClickedGroup(_ sender: Any?) {
        guard let token = (sender as? NSMenuItem)?.representedObject as? String,
              let group = state.groups.first(where: { $0.canCollapse && WorkspaceOrder.groupToken($0) == token })
        else { return }
        setCollapsed(group, !group.collapsed)
    }

    /// Collapses a project's group, or the pinned one, to its header, or
    /// expands it. It is kept with the order sessions were dragged into, so
    /// it outlasts the window and the app. The pane stays where it is, even
    /// on a session the collapse took off the list.
    func setCollapsed(project: String, pinned: Bool, _ collapsed: Bool) {
        changeCollapsed { $0.setCollapsed(project: project, pinned: pinned, collapsed) }
    }

    /// Collapses or expands a listed group: a project's, the pinned one, or
    /// a state section.
    func setCollapsed(_ group: WorkspaceGroup, _ collapsed: Bool) {
        guard group.canCollapse else { return }
        changeCollapsed { $0.setCollapsed(group, collapsed) }
    }

    /// Expands what keeps a session's line off the list: its project's
    /// group, the pinned one, and the state section it is in.
    func expandGroups(of key: AttentionCycler.Key?) {
        guard let group = group(of: key), group.canCollapse else { return }
        changeCollapsed { order in
            order.setCollapsed(group, false)
            order.setCollapsed(project: group.project, pinned: group.pinned, false)
            if !group.isNestedState, let section = group.stateSection { order.setCollapsed(section, false) }
        }
    }

    private func changeCollapsed(_ change: (inout WorkspaceOrder) -> Void) {
        var changed = order
        change(&changed)
        guard changed != order else { return }
        order = changed
        state.arrange(order, grouping: sidebarGrouping, sorting: sidebarSort)
        delegate?.workspaceOrderChanged(order)
        reloadSidebar(allowReorder: true)
    }

    private func sessionMenuItems(_ row: WorkspaceRow) -> [NSMenuItem] {
        guard let id = row.embeddedRuntimeSessionID else { return [] }
        let peek = NSMenuItem(title: "Peek at Session", action: #selector(peekClickedSession(_:)), keyEquivalent: "")
        peek.representedObject = row.key; peek.target = self
        let name = NSMenuItem(title: Self.nameSessionTitle, action: #selector(nameClickedSession(_:)), keyEquivalent: "")
        name.representedObject = row.key
        name.target = self
        // The inspector's Color…, Icon…, and Mute, for the line under the
        // pointer rather than the session the pane is on.
        let looks = [WorkspaceInspectorAction.color, .icon, .mute].map { action in
            let item = NSMenuItem(title: action.title(muted: row.muted), action: #selector(clickedSessionAction(_:)), keyEquivalent: "")
            item.representedObject = [row.key, action] as [Any]
            item.target = self
            return item
        }
        let pinTitle = sidebarGrouping == .stateThenProject ? Self.pinSessionTitle : Self.pinShownSessionTitle
        let pin = NSMenuItem(title: row.pinned ? Self.unpinSessionTitle : pinTitle,
                             action: #selector(pinClickedSession(_:)), keyEquivalent: "")
        pin.representedObject = row.key
        pin.target = self
        let handoff = NSMenuItem(title: WorkspaceHandoffModel.title, action: #selector(handoffClickedSession(_:)), keyEquivalent: "")
        handoff.representedObject = row.key; handoff.target = self
        handoff.isEnabled = row.conversation != nil
        // Session actions for the line under the pointer.
        let terminal = NSMenuItem(title: Self.newTerminalTitle, action: #selector(openTerminalBesideClickedSession(_:)), keyEquivalent: "")
        terminal.representedObject = id
        terminal.target = self
        let session = NSMenuItem(title: Self.newSessionTitle, action: #selector(newSessionBelowClickedSession(_:)), keyEquivalent: "")
        session.representedObject = row.key
        session.target = self
        session.isEnabled = closing[id] == nil
        handoff.isEnabled = handoff.isEnabled && closing[id] == nil
        let copy = NSMenuItem(title: Self.copyRuntimeSessionIDTitle, action: #selector(copyClickedRuntimeSessionID(_:)), keyEquivalent: "")
        copy.representedObject = id
        copy.target = self
        let end = NSMenuItem(title: Self.endSessionTitle, action: #selector(endClickedSession(_:)), keyEquivalent: "")
        end.representedObject = row.key
        end.target = self
        end.isEnabled = closing[id] == nil
        guard detached.contains(id) else { return [peek, name] + looks + [pin, .separator(), terminal, session, handoff, copy, .separator(), end] + reviewMenuItems(rows: [row]) }
        // What a click or Return on the line does: attach again, taking the
        // session from whichever terminal has it.
        let reattach = NSMenuItem(title: Self.reattachTitle, action: #selector(reattachClickedSession(_:)), keyEquivalent: "")
        reattach.representedObject = row.key
        reattach.target = self
        return [peek, name] + looks + [pin, .separator(), reattach, terminal, session, handoff, copy, .separator(), end] + reviewMenuItems(rows: [row])
    }

    @objc private func clickedSessionAction(_ sender: Any?) {
        guard let named = (sender as? NSMenuItem)?.representedObject as? [Any],
              let key = named.first as? AttentionCycler.Key, let action = named.last as? WorkspaceInspectorAction,
              let row = state.row(key)
        else { return }
        switch action {
        case .color: openPicker(.colorPicker, for: row)
        case .icon: openPicker(.iconPicker, for: row)
        case .mute: delegate?.workspaceToggleMute(row)
        case .name, .clearState, .markActive, .reviewChanges: return
        }
    }

    @objc private func activateClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key, let row = state.row(key) else { return }
        activate(row)
    }

    @objc private func reattachClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key, let row = state.row(key) else { return }
        activate(row, reattaching: true)
    }

    @objc private func closeClickedView(_ sender: Any?) {
        guard let id = (sender as? NSMenuItem)?.representedObject as? String else { return }
        closeView(id)
    }

    @objc private func openTerminalBesideClickedSession(_ sender: Any?) {
        guard let id = (sender as? NSMenuItem)?.representedObject as? String, state.row(.embedded(id)) != nil else { return }
        open(views.openTerminal(beside: id))
    }

    @objc private func copyClickedRuntimeSessionID(_ sender: Any?) {
        guard let id = (sender as? NSMenuItem)?.representedObject as? String else { return }
        copyToPasteboard(id)
    }

    @objc private func handoffClickedSession(_ sender: Any?) {
        guard state.current, let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key,
              let row = state.row(key), row.conversation != nil else { return }
        if let id = row.embeddedRuntimeSessionID, closing[id] != nil { return }
        delegate?.workspaceHandoff(from: row)
    }

    @objc private func newSessionBelowClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key,
              let row = state.row(key), let id = row.embeddedRuntimeSessionID, closing[id] == nil else { return }
        delegate?.workspaceNewSession(below: row)
    }

    @objc private func endClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key else { return }
        closeSession(key)
    }

    @objc private func pinClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key, let row = state.row(key) else { return }
        setPinned(key, !row.pinned)
    }
}
