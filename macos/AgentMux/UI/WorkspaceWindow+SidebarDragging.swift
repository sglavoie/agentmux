import AppKit
import os

// Dragging sidebar lines.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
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
}
