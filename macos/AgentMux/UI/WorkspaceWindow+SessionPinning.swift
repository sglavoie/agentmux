import AppKit
import SwiftUI
import os

// Pinning sessions, pickers, and the remembered place.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
    // MARK: Pinning

    static let pinSessionTitle = "Pin to Top"

    static let unpinSessionTitle = "Unpin"

    /// The Session menu's item, which says which of the two it does.
    static let pinShownSessionTitle = "Pin Session"

    static let unpinShownSessionTitle = "Unpin Session"

    /// What the Session menu's pin item does to the session the pane is on.
    var pinShownTitle: String {
        shownSessionRow?.pinned == true ? Self.unpinShownSessionTitle : Self.pinShownSessionTitle
    }

    /// Pins a listed session, which then leaves its project for the Pinned
    /// group above them all, or unpins it, which puts it back. Any session
    /// can be pinned. The pin is the session's own (the ★
    /// in its title), so the dashboard lists it above Needs you as well;
    /// what is kept here is only where it goes among the pinned.
    func setPinned(_ key: AttentionCycler.Key, _ pinned: Bool) {
        guard let row = state.row(key), row.pinned != pinned else { return }
        // Only a live snapshot says a session is gone, and its place with it.
        if state.current { order.forgetPins(notAmong: state.rows.map(\.key)) }
        order.setPinned(key, pinned)
        delegate?.workspaceOrderChanged(order)
        // The store shows the pin at once, which refreshes the sidebar.
        delegate?.workspaceSetPinned(row, pinned)
    }

    /// Pins the session the pane is on, or unpins it when it is pinned, and
    /// reports whether there was one.
    @discardableResult
    func togglePinOfShownSession() -> Bool {
        guard let row = shownSessionRow else { return false }
        setPinned(row.key, !row.pinned)
        return true
    }

    @objc func nameClickedSession(_ sender: Any?) {
        guard let key = (sender as? NSMenuItem)?.representedObject as? AttentionCycler.Key else { return }
        nameSession(key)
    }

    /// F5 and F6: opens the icon or color picker for the embedded session the
    /// pane is on, and reports whether there was one.
    @discardableResult
    func openPicker(_ kind: WorkspaceUtilityView.Kind) -> Bool {
        guard let row = shownSessionRow, openPicker(kind, for: row) else {
            Self.logger.notice("workspace: no embedded session is shown; no picker opened")
            return false
        }
        return true
    }

    /// Opens the icon or color picker for a listed embedded session, and
    /// reports whether it is one.
    @discardableResult
    func openPicker(_ kind: WorkspaceUtilityView.Kind, for row: WorkspaceRow) -> Bool {
        guard let id = row.embeddedRuntimeSessionID,
              let picker = WorkspaceUtilityView.picker(kind, runtimeSessionID: id) else { return false }
        open(picker)
        return true
    }

    /// Notes where the pane is, keeping where it was before.
    func notePlace() {
        guard let here = place, here != recent.here else { return }
        if case let .view(id) = here, views.view(id)?.isOverlay == true { return }
        recent = (here, recent.here)
        let key: AttentionCycler.Key?
        switch here {
        case let .session(session): key = session
        case let .view(id): key = views.view(id)?.besideRuntimeSessionID.map(AttentionCycler.Key.embedded)
        case .review: key = nil
        }
        if let key, state.row(key) != nil, order.visited.first != WorkspaceOrder.token(key) {
            order.visit(key)
            delegate?.workspaceOrderChanged(order)
            if sidebarSort == .recentlyVisited {
                state.arrange(order, grouping: sidebarGrouping, sorting: sidebarSort)
                reloadSidebar()
            }
        }
    }

    /// ⌘L: goes back to where the pane was before it came here, so that
    /// pressing it again returns. Reports whether that place is still there.
    @discardableResult
    func toggleRecentPlace() -> Bool {
        switch recent.before {
        case let .session(key)?:
            guard let row = state.row(key) else { return false }
            go(to: row, raising: false)
        case let .view(id)?:
            guard showView(id, focus: true) else { return false }
        case .review?:
            guard reviewView != nil else { return false }
            if otherPlace == .review { return focusOtherPane() }
            reviewSelected = true
            state.select(nil)
            viewSelection = nil
            updateContent(focus: true)
        case nil:
            return false
        }
        return true
    }

    /// Where the pane is now.
    var place: Place? {
        if reviewSelected { return .review }
        if let viewSelection { return .view(viewSelection) }
        return state.selection.map(Place.session)
    }

    /// Unlists an opened view and goes back to where the pane was before it.
    func retire(_ view: WorkspaceUtilityView) {
        views.close(view.id)
        let back = returnPlaces.removeValue(forKey: view.id)
        reloadSidebar()
        if otherPlace == .view(view.id) {
            otherPlace = nil
            otherContent = .empty
            updateContent(focus: false)
        }
        guard viewSelection == view.id else { return }
        viewSelection = nil
        switch back {
        case let .session(key)? where state.row(key) != nil:
            select(key, focus: true)
        case let .view(id)? where views.view(id) != nil:
            showView(id, focus: true)
        default:
            if view.kind == .setup { updateContent(focus: false) }
            else { showView(WorkspaceUtilityView.dashboard.id, focus: true) }
        }
    }

    func discardViewTerminal(_ id: String) {
        guard let terminal = viewTerminals.removeValue(forKey: id) else { return }
        ringingViews.remove(id)
        rendererFailedViews.remove(id)
        programTitles[id] = nil
        searches[id] = nil
        searchGenerations[id] = nil
        scrollbars[id] = nil
        progresses[id] = nil
        if isOpen, let responder = window.firstResponder as? NSView, responder.isDescendant(of: terminal.view) {
            focusListOrPane()
        }
        terminal.view.removeFromSuperview()
        terminal.close()
    }
}
