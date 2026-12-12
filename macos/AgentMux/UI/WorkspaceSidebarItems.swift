import AppKit

/// One line of the workspace sidebar. Line identity is separate from its
/// current label and decoration, so a changed state can update a row in place.
enum WorkspaceSidebarItem: Equatable {
    case section(String)
    /// Dashboard and Overview share a line when both labels fit.
    case navigation
    /// The line above the sessions that counts each section's.
    case overview([WorkspaceSectionCount])
    case view(WorkspaceUtilityView)
    case group(WorkspaceGroup)
    case row(WorkspaceRow)

    func isSameLine(as other: Self) -> Bool {
        switch (self, other) {
        case let (.section(a), .section(b)): return a == b
        case (.navigation, .navigation), (.overview, .overview): return true
        case let (.view(a), .view(b)): return a.id == b.id
        case let (.group(a), .group(b)):
            return a.project == b.project && a.pinned == b.pinned && a.needsAttention == b.needsAttention
                && a.stateSection == b.stateSection && a.isSectionHeading == b.isSectionHeading
                && a.isProjectHeading == b.isProjectHeading && a.isNestedState == b.isNestedState
                && a.branch == b.branch && a.isFlat == b.isFlat
        case let (.row(a), .row(b)): return a.key == b.key && a.name.isEmpty == b.name.isEmpty
        default: return false
        }
    }

    /// The lines that changed in place, or nil when the list must be loaded
    /// again because a line appeared, vanished, or moved.
    static func changedLines(from old: [Self], to new: [Self]) -> IndexSet? {
        guard old.count == new.count, zip(old, new).allSatisfy({ $0.isSameLine(as: $1) }) else { return nil }
        return IndexSet(old.indices.filter { old[$0] != new[$0] })
    }

    /// Sequential table operations. Tokens name old lines independently of
    /// their content; inferred moves retain the existing row views.
    enum Change: Equatable {
        case remove(Int)
        case insert(Int, Int) // current table index, final model index
        case move(Int, Int)
    }

    static func structuralChanges(from old: [Self], to new: [Self]) -> [Change]? {
        // Ambiguous identities cannot safely retain a particular row view.
        func unique(_ items: [Self]) -> Bool {
            items.indices.allSatisfy { index in
                !items[..<index].contains { $0.isSameLine(as: items[index]) }
            }
        }
        guard unique(old), unique(new) else { return nil }
        let target = new.enumerated().map { index, item in
            old.firstIndex { $0.isSameLine(as: item) } ?? old.count + index
        }
        let difference = target.difference(from: Array(old.indices)).inferringMoves()
        var current = Array(old.indices)
        var changes: [Change] = []
        for removal in difference.removals.reversed() {
            guard case let .remove(index, _, associated) = removal, associated == nil else { continue }
            current.remove(at: index)
            changes.append(.remove(index))
        }
        let inserted = Set(difference.insertions.compactMap { change -> Int? in
            if case let .insert(_, token, _) = change { return token }
            return nil
        })
        // Work backwards, placing each inserted/moved line before its next
        // neighbor. Coordinates follow the table after every operation.
        for index in target.indices.reversed() where inserted.contains(target[index]) {
            let source = current.firstIndex(of: target[index])
            if let source { current.remove(at: source) }
            let destination = index + 1 < target.count
                ? current.firstIndex(of: target[index + 1])! : current.count
            current.insert(target[index], at: destination)
            if let source {
                if source != destination { changes.append(.move(source, destination)) }
            } else {
                changes.append(.insert(destination, index))
            }
        }
        return changes
    }

    /// Keep physical targets steady during hover or a menu interaction while
    /// refreshing each target's latest values.
    static func holding(_ old: [Self], latest: [Self]) -> [Self] {
        old.map { previous in latest.first { previous.isSameLine(as: $0) } ?? previous }
    }

    /// Hover may delay reordering, but must show a newly opened target.
    static func hasNewTargets(_ latest: [Self], comparedTo old: [Self]) -> Bool {
        latest.contains { item in
            switch item {
            case let .row(row):
                return !old.contains { if case let .row(previous) = $0 { return previous.key == row.key }; return false }
            case let .view(view):
                return !old.contains { if case let .view(previous) = $0 { return previous.id == view.id }; return false }
            case .navigation, .section, .overview, .group: return false
            }
        }
    }

    /// Whether the session at `index` is listed away from its project, under
    /// Pinned or Needs attention, and so names the project. Read from where
    /// the line is, not from the row: a held line keeps its place after the
    /// row's state that put it there has changed.
    static func isAway(at index: Int, in items: [Self]) -> Bool {
        guard items.indices.contains(index),
              let group = items[..<index].last(where: { if case .group = $0 { return true } else { return false } }),
              case let .group(group) = group
        else { return false }
        return group.pinned || group.needsAttention || group.isFlat
    }

    /// The owner of a terminal inserted immediately after this line.
    var terminalSlotOwner: String? {
        switch self {
        case let .row(row): return row.embeddedRuntimeSessionID
        case let .view(view): return view.besideRuntimeSessionID
        default: return nil
        }
    }

    /// Sessions move within their group. Terminals can follow a session
    /// header or any of its terminal rows.
    static func dropSlots(forItemAt index: Int, in items: [Self]) -> [Int] {
        guard items.indices.contains(index) else { return [] }
        switch items[index] {
        case .navigation, .section, .overview, .group:
            return []
        case .row:
            guard let group = items[..<index].lastIndex(where: { if case .group = $0 { return true } else { return false } }),
                  case let .group(parent) = items[group],
                  !parent.needsAttention else { return [] }
            let end = items[(group + 1)...].firstIndex { item in
                switch item {
                case .navigation, .section, .overview, .group: return true
                case .view, .row: return false
                }
            } ?? items.count
            return (group + 1 ..< end).filter { if case .row = items[$0] { return true } else { return false } } + [end]
        case let .view(view):
            guard view.besideRuntimeSessionID != nil else { return [] }
            return items.indices.compactMap { items[$0].terminalSlotOwner == nil ? nil : $0 + 1 }
        }
    }

    /// The first allowed slot at or below the pointer, excluding a drop that
    /// would leave the line where it already is.
    static func dropSlot(forItemAt index: Int, proposed: Int, in items: [Self]) -> Int? {
        let slots = dropSlots(forItemAt: index, in: items)
        guard let first = slots.first, proposed >= first, let slot = slots.first(where: { $0 >= proposed }) else { return nil }
        if case .view = items[index], slot != proposed { return nil }
        let after = slots.first { $0 > index }
        return slot == index || slot == after ? nil : slot
    }

    /// Boundaries between sessions, keeping attached terminals with their
    /// session and omitting the space after the final session.
    static func sessionDividers(in items: [Self]) -> IndexSet {
        var boundaries = IndexSet()
        var hasSession = false
        for (index, item) in items.enumerated() {
            switch item {
            case .row:
                if hasSession { boundaries.insert(index) }
                hasSession = true
            case let .view(view) where view.besideRuntimeSessionID != nil:
                break
            default:
                hasSession = false
            }
        }
        return boundaries
    }

    /// Boundaries around consecutive sessions of the same project in the
    /// compact list. Child terminals stay inside their session's block,
    /// and the last block has no trailing divider.
    static func projectDividers(in items: [Self]) -> IndexSet {
        var boundaries = IndexSet()
        var project: String?
        var start = 0
        var count = 0
        func finish(at end: Int) {
            if count > 1 {
                boundaries.insert(start)
                if end < items.count { boundaries.insert(end) }
            }
        }
        for (index, item) in items.enumerated() {
            if case let .row(row) = item {
                if row.project != project {
                    finish(at: index)
                    project = row.project
                    start = index
                    count = 0
                }
                count += 1
            } else if case let .view(view) = item, view.besideRuntimeSessionID != nil {
                continue
            } else {
                finish(at: index)
                project = nil
                count = 0
            }
        }
        finish(at: items.count)
        return boundaries
    }

    /// Section colors identify heading dots and the rows' transient flashes.
    static func bands(in items: [Self]) -> [(lines: Range<Int>, band: WorkspaceSidebarBand)] {
        items.enumerated().compactMap { index, item in
            guard case let .group(group) = item else { return nil }
            guard let band = WorkspaceSidebarBand(group: group) else { return nil }
            return (index..<index + 1, band)
        }
    }

}

/// State colors are confined to section headings, with native text contrast
/// in both appearances. Profile markers and selection remain independent.
enum WorkspaceSidebarBand: Equatable {
    case attention, pinned, stopped, running, idle

    init?(group: WorkspaceGroup) {
        if group.needsAttention { self = .attention }
        else if group.pinned { self = .pinned }
        else if group.isSectionHeading, let state = group.stateSection {
            switch state {
            case .waiting: self = .attention
            case .done: self = .stopped
            case .working: self = .running
            case .idle: self = .idle
            }
        } else { return nil }
    }

    init(state: String) {
        switch WorkspaceStateSection(iconState: state) {
        case .idle: self = .idle
        case .done: self = .stopped
        case .waiting: self = .attention
        case .working: self = .running
        }
    }

    var headingColor: NSColor {
        switch self {
        case .attention: return .systemOrange
        case .pinned: return .systemPurple
        case .stopped: return .systemGreen
        case .running: return .systemBlue
        case .idle: return .secondaryLabelColor
        }
    }

    var color: NSColor {
        let base = headingColor
        return NSColor(name: nil) { appearance in
            let dark = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
            return base.withAlphaComponent(dark ? 0.22 : 0.14)
        }
    }
}
