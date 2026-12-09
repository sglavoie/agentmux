import AppKit
import SwiftUI
import Combine

extension WorkspaceInspectorView {
    /// Explicit keyboard entry; ordinary inspector clicks still preserve terminal focus.
    func focusReader() {
        guard model.tab == .waiting else { return }
        window?.makeFirstResponder(self)
        if let key = readingKey, let row = visibleWaiting.first(where: { $0.key == key }), rowIsCurrent(row) {
            if expanded?.sameContext(as: row) != true { toggleContext(row) }
        } else { moveReader(0) }
    }

    override var acceptsFirstResponder: Bool { true }
    override func becomeFirstResponder() -> Bool {
        guard super.becomeFirstResponder() else { return false }
        readerHint.isHidden = model.tab != .waiting
        updateReadingLayout()
        return true
    }

    override func resignFirstResponder() -> Bool {
        guard super.resignFirstResponder() else { return false }
        readerHint.isHidden = true
        updateReadingLayout()
        return true
    }
    override func keyDown(with event: NSEvent) {
        guard event.modifierFlags.intersection([.command, .control, .option]).isEmpty else { super.keyDown(with: event); return }
        switch event.keyCode {
        case 125: moveReader(1)
        case 126: moveReader(-1)
        case 53: readerHint.isHidden = true; updateReadingLayout(); onLeaveReader?()
        case 36, 76:
            guard let row = visibleWaiting.first(where: { $0.key == readingKey }), rowIsCurrent(row), !answerWasSent(row), let answer = row.answer else { NSSound.beep(); return }
            onAnswer?(answer)
        case 116, 121:
            guard let row = lines.compactMap({ $0 as? WorkspaceWaitingRowView }).first(where: { $0.row.key == readingKey }),
                  !row.contextScroll.isHidden else { return }
            let scroll = row.contextScroll
            let direction: CGFloat = event.keyCode == 121 ? 1 : -1
            let clip = scroll.contentView
            let proposed = NSRect(origin: NSPoint(x: clip.bounds.minX, y: clip.bounds.minY + direction * clip.bounds.height * 0.85), size: clip.bounds.size)
            clip.scroll(to: clip.constrainBoundsRect(proposed).origin)
            scroll.reflectScrolledClipView(clip)
        case 49:
            if let row = visibleWaiting.first(where: { $0.key == readingKey }) { toggleContext(row) }
        default:
            if event.charactersIgnoringModifiers?.lowercased() == "n" { nextUnansweredInReader() }
            else { super.keyDown(with: event) }
        }
    }

    func nextUnansweredInReader() {
        applyWaitingUpdates(nil)
        let rows = remainingWaiting
        guard !rows.isEmpty else { return }
        let next = readingKey.flatMap { key in rows.firstIndex { $0.key == key } }.map { ($0 + 1) % rows.count } ?? 0
        readingKey = rows[next].key
        if expanded?.sameContext(as: rows[next]) != true { toggleContext(rows[next]) }
        updateReadingLayout()
        if let view = lines.compactMap({ $0 as? WorkspaceWaitingRowView }).first(where: { $0.row.key == readingKey }) { stack.scrollToVisible(view.frame) }
    }

    func moveReader(_ delta: Int) {
        let prior = readingKey.flatMap { key in visibleWaiting.firstIndex { $0.key == key } }
        applyWaitingUpdates(nil)
        let rows = visibleWaiting
        guard model.current, !rows.isEmpty else { return }
        if let index = rows.firstIndex(where: { $0.key == readingKey }) {
            readerIndex = (index + delta + rows.count) % rows.count
        } else { readerIndex = min(prior ?? readerIndex, rows.count - 1) }
        readingKey = rows[readerIndex].key
        if expanded?.sameContext(as: rows[readerIndex]) != true { toggleContext(rows[readerIndex]) }
        updateReadingLayout()
        if let row = lines.compactMap({ $0 as? WorkspaceWaitingRowView }).first(where: { $0.row.key == readingKey }) {
            stack.scrollToVisible(row.frame)
        }
    }

    override func layout() {
        super.layout()
        updateReadingLayout()
    }

    func setSidebarZoom(_ zoom: CGFloat) {
        recapHost.zoom = zoom
    }

    func updateReadingLayout() {
        for case let row as WorkspaceWaitingRowView in lines {
            row.borderWidth = row.row.key == readingKey && !readerHint.isHidden ? 2 : 0
            row.borderColor = .controlAccentColor
            let otherHeight = max(0, stack.fittingSize.height - row.readingHeight)
            let height = row.contextScroll.isHidden ? row.readingHeight : max(120, scroll.contentSize.height - otherHeight)
            row.configureReading(preferences: readingPreferences, height: height)
        }
    }

    func discardContext() {
        clearContext()
        heldWaiting = nil
        rebuild()
    }

    func rowIsCurrent(_ row: WorkspaceWaitingRow) -> Bool {
        model.current && model.waiting.contains { $0.sameContext(as: row) }
    }

    override func mouseEntered(with event: NSEvent) { pointerInside = true }
    override func mouseExited(with event: NSEvent) {
        pointerInside = false
        if expanded == nil { applyWaitingUpdates(nil) }
    }

    @objc func applyWaitingUpdates(_ sender: Any?) {
        heldWaiting = nil
        rebuild()
    }

    func clearContext() {
        contextSequence += 1
        expanded = nil
        preview = WorkspaceWaitingContext.Reading()
    }

    func toggleContext(_ row: WorkspaceWaitingRow) {
        guard rowIsCurrent(row) else { return }
        let closing = expanded?.key == row.key
        clearContext()
        if closing { rebuild(); return }
        expanded = row
        readContext(row)
    }

    func refreshContext(_ row: WorkspaceWaitingRow) {
        guard rowIsCurrent(row), expanded?.sameContext(as: row) == true, !preview.loading else { return }
        readContext(row)
    }
}
