// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit

extension Ghostty.SurfaceView {
    // MARK: Edit menu

    @IBAction func copy(_ sender: Any?) {
        performBindingAction("copy_to_clipboard")
    }

    @IBAction func paste(_ sender: Any?) {
        performBindingAction("paste_from_clipboard")
    }

    @IBAction override func selectAll(_ sender: Any?) {
        performBindingAction("select_all")
    }

    /// Undo and Redo stop here, disabled, rather than reaching the window's
    /// undo manager: ⌘Z and ⌘⇧Z are the program's in a terminal, and an
    /// enabled item would take them (`Ghostty.MenuShortcut.perform`).
    @IBAction func undo(_ sender: Any?) {}

    @IBAction func redo(_ sender: Any?) {}

    // MARK: View menu

    /// Zooms the running session only; the default zoom is Preferences'.
    @IBAction func zoomIn(_ sender: Any?) {
        performBindingAction("increase_font_size:1")
    }

    @IBAction func zoomOut(_ sender: Any?) {
        performBindingAction("decrease_font_size:1")
    }

    /// Back to the default zoom.
    @IBAction func resetZoom(_ sender: Any?) {
        performBindingAction("reset_font_size")
    }

    /// Runs a Ghostty keybind action by name, as the menu's items do.
    @discardableResult
    func performBindingAction(_ action: String) -> Bool {
        guard let surface else { return false }
        let performed = ghostty_surface_binding_action(surface, action, UInt(action.utf8.count))
        if !performed {
            Ghostty.logger.warning("binding action failed: \(action, privacy: .public)")
        }
        return performed
    }
}

extension Ghostty.SurfaceView: NSMenuItemValidation {
    func validateMenuItem(_ item: NSMenuItem) -> Bool {
        switch item.action {
        case #selector(copy(_:)):
            guard let surface else { return false }
            return ghostty_surface_has_selection(surface)
        case #selector(find(_:)), #selector(findNext(_:)), #selector(findPrevious(_:)):
            if item.action == #selector(find(_:)) {
                item.title = scrollback == .server ? "Find in Terminal…" : "Find in Terminal History…"
                item.toolTip = scrollback == .server
                    ? "Full-screen agents: visible screen only. Use Search Conversation for recorded messages. The search prompt names the current scope."
                    : "Search this terminal’s output and scrollback."
            }
            return surface != nil && Ghostty.HistoryRequest.find.bindingAction(for: scrollback) != nil
        case #selector(undo(_:)), #selector(redo(_:)):
            return false
        case #selector(toggleMarkers(_:)):
            // Disabled, F3 is the program's own key in a utility view.
            return surface != nil && Ghostty.HistoryRequest.markers.bindingAction(for: scrollback) != nil
        default:
            return true
        }
    }
}
