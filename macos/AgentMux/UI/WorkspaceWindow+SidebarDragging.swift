import AppKit
import os

// Dragging sidebar lines.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController: NSDraggingSource {
    // MARK: Dragging

    static let dragType = NSPasteboard.PasteboardType("io.github.sglavoie.agentmux.workspace-line")

    /// Insertion positions in the sidebar's backing rows, including the
    /// terminal rows represented by tabs in compact mode.
    func dropSlots(forItemAt index: Int) -> [Int] {
        if sidebarSort != .manual, items.indices.contains(index), case .row = items[index] { return [] }
        return Item.dropSlots(forItemAt: index, in: items)
    }

    /// The slot a line dragged from `index` takes when it is let go over
    /// `proposed`, excluding its current position and unavailable sessions.
    func dropSlot(forItemAt index: Int, proposed: Int) -> Int? {
        guard items.indices.contains(index),
              let slot = Item.dropSlot(forItemAt: index, proposed: proposed, in: items) else { return nil }
        if case .row = items[index], sidebarSort != .manual { return nil }
        if case let .view(view) = items[index] {
            guard views.view(view.id) != nil, let owner = items[slot - 1].terminalSlotOwner,
                  state.row(.embedded(owner)) != nil, closing[owner] == nil else { return nil }
            if slot < items.count, case let .view(next) = items[slot], next.besideRuntimeSessionID == owner,
               views.view(next.id)?.besideRuntimeSessionID != owner { return nil }
        }
        return slot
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
            guard let owner = items[slot - 1].terminalSlotOwner else { return false }
            var next: String?
            if slot < items.count, case let .view(other) = items[slot], other.besideRuntimeSessionID == owner {
                next = other.id
            }
            views.moveTerminal(view.id, beside: owner, before: next)
            if owner != view.besideRuntimeSessionID {
                returnPlaces[view.id] = .session(.embedded(owner))
                if viewSelection == view.id || otherPlace == .view(view.id) { updateContent(focus: false) }
            }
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
        endSidebarDrag()
    }

    // The controller owns tab drags because AppKit can recycle their cells.
    func draggingSession(_ session: NSDraggingSession, willBeginAt screenPoint: NSPoint) {
        dragged = session.draggingPasteboard.string(forType: Self.dragType).map(Place.view)
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        context == .withinApplication ? .move : []
    }

    func draggingSession(_ session: NSDraggingSession, endedAt screenPoint: NSPoint, operation: NSDragOperation) {
        endSidebarDrag()
    }

    private func endSidebarDrag() {
        sidebar.showTerminalDropMarker(nil)
        dragged = nil
        reloadSidebar()
    }

    /// AppKit proposes whole table rows. Resolve a terminal drag against the
    /// actual tab frames (or the upper/lower halves of expanded terminal rows).
    func terminalDrop(at point: NSPoint) -> (slot: Int, row: Int, operation: NSTableView.DropOperation, marker: NSRect?)? {
        let row = sidebar.row(at: point)
        guard items.indices.contains(row) else { return nil }
        switch items[row] {
        case let .row(session):
            guard let owner = session.embeddedRuntimeSessionID else { return nil }
            let children = items[(row + 1)...].prefix {
                if case let .view(view) = $0 { return view.besideRuntimeSessionID == owner }
                return false
            }
            if compactSidebar, let cell = sidebar.view(atColumn: 0, row: row, makeIfNecessary: true) as? WorkspaceRowCellView {
                let frames = cell.compactTerminalButtons.map { $0.convert($0.bounds, to: sidebar) }
                let index = frames.firstIndex { point.x < $0.midX } ?? frames.count
                var slot = children.endIndex
                if index < frames.count {
                    let next = cell.compactTerminalButtons[index].terminalID
                    guard let position = children.firstIndex(where: {
                        if case let .view(view) = $0 { return view.id == next }
                        return false
                    }) else { return nil }
                    slot = position
                }
                let marker = frames.last.map { last in
                    let x = index < frames.count ? frames[index].minX - 2 : last.maxX + 1
                    return NSRect(x: x, y: last.minY, width: 2, height: last.height)
                }
                return (slot, row, .on, marker)
            }
            return (children.endIndex, row, .on, nil)
        case let .view(view) where view.besideRuntimeSessionID != nil:
            let slot = point.y < sidebar.rect(ofRow: row).midY ? row : row + 1
            return (slot, slot, .above, nil)
        default: return nil
        }
    }

    private func sourceIndex(for info: NSDraggingInfo) -> Int? {
        let source = info.draggingSource as AnyObject?
        guard source === self || source === sidebar else { return nil }
        return draggedIndex()
    }

    func tableView(_ tableView: NSTableView, validateDrop info: NSDraggingInfo, proposedRow row: Int, proposedDropOperation dropOperation: NSTableView.DropOperation) -> NSDragOperation {
        sidebar.showTerminalDropMarker(nil)
        guard let index = sourceIndex(for: info) else { return [] }
        if case .view = items[index] {
            guard let drop = terminalDrop(at: sidebar.convert(info.draggingLocation, from: nil)),
                  dropSlot(forItemAt: index, proposed: drop.slot) != nil else { return [] }
            tableView.setDropRow(drop.row, dropOperation: drop.operation)
            sidebar.showTerminalDropMarker(drop.marker)
        } else {
            guard let slot = dropSlot(forItemAt: index, proposed: row) else { return [] }
            tableView.setDropRow(slot, dropOperation: .above)
        }
        return .move
    }

    func tableView(_ tableView: NSTableView, acceptDrop info: NSDraggingInfo, row: Int, dropOperation: NSTableView.DropOperation) -> Bool {
        sidebar.showTerminalDropMarker(nil)
        guard let index = sourceIndex(for: info) else { return false }
        if case .view = items[index] {
            guard let drop = terminalDrop(at: sidebar.convert(info.draggingLocation, from: nil)) else { return false }
            return moveItem(at: index, to: drop.slot)
        }
        return moveItem(at: index, to: row)
    }
}
