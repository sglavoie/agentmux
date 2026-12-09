import AppKit
import SwiftUI
import os

// Stepping through sessions.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    /// Moves `offset` places through the sessions and the terminals listed
    /// under them, in sidebar order, wrapping; from anywhere else, to the
    /// first (or last) of them. Stepping through the sidebar stays in the app.
    ///
    /// With `raising` the step is from session to session: terminals are
    /// passed over, one of them counts as standing just below its session,
    /// With `sessionsOnly` the step is the same one, as F7 and F9 do.
    func selectNeighbor(_ offset: Int, raising: Bool = false, sessionsOnly: Bool = false) {
        switch neighborStop(offset, skipping: raising || sessionsOnly) {
        case let .row(row)?: go(to: row, raising: raising)
        case let .view(view)?: showView(view.id, focus: true)
        case .navigation?, .section?, .overview?, .group?, nil: break
        }
    }

    /// The project of the active session or one of its terminals. Global
    /// utility views have no project, even if a session was shown before.
    private var tabProject: String? {
        guard !reviewSelected else { return nil }
        if let viewSelection {
            return views.view(viewSelection)?.besideRuntimeSessionID
                .flatMap { state.row(.embedded($0))?.project }
        }
        return state.selectedRow?.project
    }

    var canSelectProjectTab: Bool { tabProject != nil }

    /// ⌘← / ⌘→ wrap through this project's sessions and their terminals in
    /// sidebar order, including pinned, promoted, and collapsed sessions.
    func selectProjectTab(_ offset: Int) {
        guard let project = tabProject else { return }
        let stops = scopedSidebar.rows.filter { $0.project == project }.flatMap { row in
            [Item.row(row)] + views.terminals(beside: row.embeddedRuntimeSessionID).map(Item.view)
        }
        guard let here = stops.firstIndex(where: { item in
            switch item {
            case let .row(row): return viewSelection == nil && row.key == state.selection
            case let .view(view): return view.id == viewSelection
            case .navigation, .section, .overview, .group: return false
            }
        }) else { return }
        let next = stops[((here + offset) % stops.count + stops.count) % stops.count]
        let key: AttentionCycler.Key?
        switch next {
        case let .row(row): key = row.key
        case let .view(view): key = view.besideRuntimeSessionID.map { .embedded($0) }
        case .navigation, .section, .overview, .group: return
        }
        expandGroups(of: key)
        switch next {
        case let .row(row): go(to: row, raising: false)
        case let .view(view): showView(view.id, focus: true)
        case .navigation, .section, .overview, .group: break
        }
    }

    /// ↑ and ↓ in the session list while none of its lines is selected,
    /// because the pane's session, or the terminal beside it, was collapsed
    /// away: the step is from there, and stays in the list as an arrow key
    /// does. False when the pane is on nothing, which leaves the key to the
    /// list.
    func stepFromUnlistedPlace(_ offset: Int) -> Bool {
        guard place != nil else { return false }
        switch neighborStop(offset, skipping: false) {
        case let .row(row)?: select(row.key)
        case let .view(view)?: showView(view.id, focus: false)
        case .navigation?, .section?, .overview?, .group?, nil: return false
        }
        return true
    }

    /// The line `offset` steps from where the pane is; see `selectNeighbor`.
    private func neighborStop(_ offset: Int, skipping: Bool) -> Item? {
        let listed = state.embeddedRuntimeSessionIDs
        // A terminal beside a session counts as standing just below it when
        // terminals are passed over, or when its line was collapsed away.
        let shownView = views.view(viewSelection)
        let viewListed = shownView.map { items.contains(.view($0)) } ?? false
        let beside = skipping || !viewListed ? shownView?.besideRuntimeSessionID : nil
        // A collapsed project lists none of its sessions, but the one the
        // pane is on still stands where its row would be, so the step is from
        // there rather than from the top.
        let stops = items.flatMap { item -> [Item] in
            switch item {
            case .row: return [item]
            case let .view(view): return !skipping && view.besideRuntimeSessionID.map(listed.contains) ?? false ? [item] : []
            case let .group(group) where group.collapsed:
                return scopedSidebar.rows(under: group).filter { row in
                    if let beside { return row.embeddedRuntimeSessionID == beside }
                    return viewSelection == nil && row.key == state.selection
                }.map(Item.row)
            case .navigation, .section, .overview, .group: return []
            }
        }
        guard !stops.isEmpty else { return nil }
        let here = stops.firstIndex { item in
            switch item {
            case let .row(row):
                if let beside { return row.embeddedRuntimeSessionID == beside }
                return viewSelection == nil && row.key == state.selection
            case let .view(view): return view.id == viewSelection
            case .navigation, .section, .overview, .group: return false
            }
        }
        // Up from a terminal, the nearest session is its own.
        let step = beside != nil && offset < 0 ? offset + 1 : offset
        let next = here.map { (($0 + step) % stops.count + stops.count) % stops.count }
            ?? (offset < 0 ? stops.count - 1 : 0)
        return stops[next]
    }

    /// Goes to the first session of a section the overview line counts,
    /// and finds its line as ⌘J does: expanded, scrolled into view, flashed.
    func selectSection(_ count: WorkspaceSectionCount) {
        guard let row = state.row(count.first) else { return }
        expandGroups(of: row.key)
        go(to: row, raising: false)
        revealInSidebar()
    }

    /// Goes to the session at `index` in sidebar order; nothing when fewer
    /// sessions are listed.
    /// Sessions in collapsed groups follow the visible ones; going to one
    /// expands what holds it.
    func selectSession(at index: Int, raising: Bool = false) {
        let rows = sessionShortcutRows
        guard rows.indices.contains(index) else { return }
        let row = rows[index]
        expandGroups(of: row.key)
        go(to: row, raising: raising)
    }

    /// The group a session is listed in.
    func group(of key: AttentionCycler.Key?) -> WorkspaceGroup? {
        guard let key else { return nil }
        return state.groups.first { $0.rows.contains { $0.key == key } }
    }

    /// The name of the session at `index` in sidebar order, which ⌘ and
    /// that digit go to; nil when fewer sessions are listed.
    func sessionName(at index: Int) -> String? {
        let rows = sessionShortcutRows
        return rows.indices.contains(index) ? rows[index].displayName : nil
    }

    /// What the Session menu's place items say: the session they go to, or
    /// only their number when there is none there.
    static func sessionItemTitle(at index: Int, name: String?) -> String {
        let place = "Session \(index + 1)"
        guard let name else { return place }
        return "\(place): \(name)"
    }

    /// The digit that goes to a session with ⌘, which its line shows; nil
    /// past the tenth, which has none.
    func sessionKey(of key: AttentionCycler.Key) -> String? {
        guard let index = sessionShortcutRows.firstIndex(where: { $0.key == key }),
              WorkspaceMenu.sessionKeys.indices.contains(index) else { return nil }
        return WorkspaceMenu.sessionKeys[index]
    }

    /// A session takes the keyboard either way.
    func go(to row: WorkspaceRow, raising: Bool) {
        if raising {
            activate(row)
        } else {
            select(row.key, focus: row.embeddedRuntimeSessionID != nil)
        }
    }
}
