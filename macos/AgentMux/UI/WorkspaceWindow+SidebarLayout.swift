import AppKit
import os

// Clicking rows, collapsing the sidebar, and its width.
// Part of WorkspaceWindowController (WorkspaceWindow.swift).
extension WorkspaceWindowController {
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
