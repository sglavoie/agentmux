// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit

extension Ghostty.SurfaceView {
    // MARK: Mouse

    override func updateTrackingAreas() {
        trackingAreas.forEach { removeTrackingArea($0) }
        addTrackingArea(NSTrackingArea(
            rect: bounds,
            // Mouse reports continue while the window is not key.
            options: [.mouseEnteredAndExited, .mouseMoved, .inVisibleRect, .activeAlways],
            owner: self,
            userInfo: nil))
        super.updateTrackingAreas()
    }

    override func resetCursorRects() {
        addCursorRect(bounds, cursor: pointerCursor)
    }

    func setCursorShape(_ shape: ghostty_action_mouse_shape_e) {
        guard let cursor = Ghostty.cursor(for: shape), cursor != pointerCursor else { return }
        pointerCursor = cursor
        window?.invalidateCursorRects(for: self)
    }

    /// Only mouse-hide-while-typing asks for this, so the pointer returns on
    /// its own at the next move.
    func setCursorVisibility(_ visible: Bool) {
        NSCursor.setHiddenUntilMouseMoves(!visible)
    }

    override func mouseDown(with event: NSEvent) {
        guard let surface else { return }
        // The press says where it is. Ghostty anchors a selection, and
        // reports a click, at the last position it was told, which is only
        // this one when a move happened to precede the press: a click that
        // first had to focus the window, or input from an assistive tool,
        // arrives without one.
        sendMousePosition(event)
        ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_PRESS, GHOSTTY_MOUSE_LEFT, Ghostty.ghosttyMods(event.modifierFlags))
    }

    override func mouseUp(with event: NSEvent) {
        if suppressNextLeftMouseUp {
            suppressNextLeftMouseUp = false
            return
        }
        guard let surface else { return }
        ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_RELEASE, GHOSTTY_MOUSE_LEFT, Ghostty.ghosttyMods(event.modifierFlags))
        ghostty_surface_mouse_pressure(surface, 0, 0)
    }

    override func otherMouseDown(with event: NSEvent) {
        guard let surface else { return }
        sendMousePosition(event)
        let button = Ghostty.mouseButton(fromNSEventButtonNumber: event.buttonNumber)
        ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_PRESS, button, Ghostty.ghosttyMods(event.modifierFlags))
    }

    override func otherMouseUp(with event: NSEvent) {
        guard let surface else { return }
        let button = Ghostty.mouseButton(fromNSEventButtonNumber: event.buttonNumber)
        ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_RELEASE, button, Ghostty.ghosttyMods(event.modifierFlags))
    }

    override func rightMouseDown(with event: NSEvent) {
        sendMousePosition(event)
        guard let surface,
              ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_PRESS, GHOSTTY_MOUSE_RIGHT, Ghostty.ghosttyMods(event.modifierFlags))
        else { return super.rightMouseDown(with: event) }
    }

    /// What a right-click or a Control-click shows, as upstream decides it.
    /// A right-click the program takes never gets here: a program tracking
    /// the mouse, tmux in every session view among them, is sent the click
    /// instead (`rightMouseDown`). AppKit asks about a Control-click before
    /// any mouse event, so while the program tracks the mouse there is no
    /// menu and the click reaches it as a left one; otherwise the program is
    /// sent the right press the menu stands for, since a shown menu keeps
    /// every mouse event from the surface. A plain click has no menu.
    override func menu(for event: NSEvent) -> NSMenu? {
        switch event.type {
        case .rightMouseDown:
            break
        case .leftMouseDown:
            guard event.modifierFlags.contains(.control), let surface,
                  !ghostty_surface_mouse_captured(surface) else { return nil }
            sendMousePosition(event)
            // Upstream sends no release either, as AppKit does not for a
            // right-click that opened a menu.
            ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_PRESS, GHOSTTY_MOUSE_RIGHT, Ghostty.ghosttyMods(event.modifierFlags))
        default:
            return nil
        }
        return contextMenu()
    }

    /// Look Up (a three-finger tap, Control-Command-D, or a force click):
    /// the definition of the word under the pointer, drawn in the
    /// terminal's font, as upstream shows it.
    override func quickLook(with event: NSEvent) {
        guard let (word, point) = lookUpWord() else { return super.quickLook(with: event) }
        showDefinition(for: word, at: point)
    }

    /// The word under the pointer in the terminal's font, and where it
    /// starts in this view; nil over blank cells.
    func lookUpWord() -> (NSAttributedString, NSPoint)? {
        guard let surface else { return nil }
        var text = ghostty_text_s()
        guard ghostty_surface_quicklook_word(surface, &text) else { return nil }
        defer { ghostty_surface_free_text(surface, &text) }
        guard text.text_len > 0 else { return nil }

        var attributes: [NSAttributedString.Key: Any] = [:]
        if let fontRaw = ghostty_surface_quicklook_font(surface) {
            // Ghostty hands over a retained copy of its CTFont; the
            // dictionary retains its own, so the copy is released here.
            let font = Unmanaged<CTFont>.fromOpaque(fontRaw)
            attributes[.font] = font.takeUnretainedValue()
            font.release()
        }
        // Ghostty measures from the top left, AppKit from the bottom left.
        let point = NSPoint(x: text.tl_px_x, y: frame.size.height - text.tl_px_y)
        return (NSAttributedString(string: String(cString: text.text), attributes: attributes), point)
    }

    static let openLinkTitle = "Open Link"
    static let copyLinkTitle = "Copy Link"

    /// Copy, Paste, and Select All, as the Edit menu has them and validated
    /// the same way (Copy is greyed with nothing selected), then Open Link
    /// and Copy Link while the pointer is on a link.
    func contextMenu() -> NSMenu {
        let menu = NSMenu()
        for (title, action) in [("Copy", #selector(NSText.copy(_:))), ("Paste", #selector(NSText.paste(_:))),
                                ("Select All", #selector(NSText.selectAll(_:)))] {
            let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
            item.target = self
            menu.addItem(item)
        }
        guard let link = hoveredLink else { return menu }
        menu.addItem(.separator())
        for (title, action) in [(Self.openLinkTitle, #selector(openContextLink(_:))),
                                (Self.copyLinkTitle, #selector(copyContextLink(_:)))] {
            let item = NSMenuItem(title: title, action: action, keyEquivalent: "")
            item.target = self
            item.representedObject = link
            menu.addItem(item)
        }
        return menu
    }

    /// Opens, reveals, or asks about the link, as a click on it does.
    @objc func openContextLink(_ sender: Any?) {
        guard let link = (sender as? NSMenuItem)?.representedObject as? String else { return }
        Ghostty.App.follow(Ghostty.App.link(from: link))
    }

    @objc func copyContextLink(_ sender: Any?) {
        guard let link = (sender as? NSMenuItem)?.representedObject as? String else { return }
        Self.copyLink(link)
    }

    override func rightMouseUp(with event: NSEvent) {
        guard let surface,
              ghostty_surface_mouse_button(surface, GHOSTTY_MOUSE_RELEASE, GHOSTTY_MOUSE_RIGHT, Ghostty.ghosttyMods(event.modifierFlags))
        else { return super.rightMouseUp(with: event) }
    }

    override func mouseEntered(with event: NSEvent) {
        super.mouseEntered(with: event)
        // Exiting parks the position at -1,-1; mouse reporting depends on it
        // being back inside the viewport.
        sendMousePosition(event)
    }

    override func mouseExited(with event: NSEvent) {
        guard let surface else { return }
        // A drag keeps reporting past the edge through mouseDragged.
        if NSEvent.pressedMouseButtons != 0 { return }
        ghostty_surface_mouse_pos(surface, -1, -1, Ghostty.ghosttyMods(event.modifierFlags))
    }

    override func mouseMoved(with event: NSEvent) {
        sendMousePosition(event)
    }

    override func mouseDragged(with event: NSEvent) {
        sendMousePosition(event)
    }

    override func rightMouseDragged(with event: NSEvent) {
        sendMousePosition(event)
    }

    override func otherMouseDragged(with event: NSEvent) {
        sendMousePosition(event)
    }

    /// Ghostty's origin is the top left, in points.
    private func sendMousePosition(_ event: NSEvent) {
        guard let surface else { return }
        let pos = convert(event.locationInWindow, from: nil)
        ghostty_surface_mouse_pos(surface, pos.x, bounds.height - pos.y, Ghostty.ghosttyMods(event.modifierFlags))
    }

    override func scrollWheel(with event: NSEvent) {
        guard let surface else { return }
        var x = event.scrollingDeltaX
        var y = event.scrollingDeltaY
        let precision = event.hasPreciseScrollingDeltas
        if precision {
            // Upstream's subjective 2x for trackpads.
            x *= 2
            y *= 2
        }
        ghostty_surface_mouse_scroll(surface, x, y, Ghostty.scrollMods(precision: precision, momentum: event.momentumPhase))
    }

    override func pressureChange(with event: NSEvent) {
        guard let surface else { return }
        ghostty_surface_mouse_pressure(surface, UInt32(event.stage), Double(event.pressure))
    }
}
