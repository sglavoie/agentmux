// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit

// Keyboard, IME, mouse, and the Edit menu, kept as close to upstream's
// SurfaceView_AppKit as an embedded view allows: agents bind keys only the
// extended keyboard protocol can tell apart (shift+enter, ctrl+enter, ctrl+j), so
// every key reaches `ghostty_surface_key` with the mods, consumed mods, and
// unshifted codepoint Ghostty.app would send.
extension Ghostty.SurfaceView {
    // MARK: Local events

    func localEventHandler(_ event: NSEvent) -> NSEvent? {
        switch event.type {
        case .keyUp: localEventKeyUp(event)
        case .leftMouseDown: localEventLeftMouseDown(event)
        default: event
        }
    }

    private func localEventLeftMouseDown(_ event: NSEvent) -> NSEvent? {
        guard let window, event.window != nil, window == event.window else { return event }
        // Several surfaces share a window here, each with its own monitor, and
        // views such as the Go to… list lie above them: only the surface the
        // window itself finds under the pointer may claim the click. `hitTest`
        // takes a point in the superview's coordinates.
        guard let root = window.contentView else { return event }
        let location = root.superview?.convert(event.locationInWindow, from: nil) ?? event.locationInWindow
        guard root.hitTest(location) === self else { return event }

        suppressNextLeftMouseUp = false
        guard window.firstResponder !== self else { return event }

        // Already key: the click only moves focus back to the terminal, so it
        // is consumed rather than reported.
        if NSApp.isActive && window.isKeyWindow {
            window.makeFirstResponder(self)
            suppressNextLeftMouseUp = true
            return nil
        }

        // Otherwise AppKit must still see it to make the window key.
        window.makeFirstResponder(self)
        return event
    }

    private func localEventKeyUp(_ event: NSEvent) -> NSEvent? {
        // Command key-ups never reach the responder chain.
        guard event.modifierFlags.contains(.command), focused else { return event }
        keyUp(with: event)
        return nil
    }

    // MARK: Keyboard

    override func keyDown(with event: NSEvent) {
        guard let surface else {
            interpretKeyEvents([event])
            return
        }

        if focused, !inKeySequence, !hasMarkedText(), WorkspaceShortcut.perform(event, in: NSApp.mainMenu) { return }

        // The surface may change the translating modifiers (option-as-alt).
        let translationModsGhostty = Ghostty.eventModifierFlags(
            mods: ghostty_surface_key_translation_mods(surface, Ghostty.ghosttyMods(event.modifierFlags))
        )

        // Hidden bits in the event matter for some dead keys, so only the four
        // translating flags are rewritten.
        var translationMods = event.modifierFlags
        for flag in [NSEvent.ModifierFlags.shift, .control, .option, .command] {
            if translationModsGhostty.contains(flag) {
                translationMods.insert(flag)
            } else {
                translationMods.remove(flag)
            }
        }

        // The original event must be reused when nothing changed: input
        // methods such as Korean depend on its identity.
        let translationEvent: NSEvent
        if translationMods == event.modifierFlags {
            translationEvent = event
        } else {
            translationEvent = NSEvent.keyEvent(
                with: event.type,
                location: event.locationInWindow,
                modifierFlags: translationMods,
                timestamp: event.timestamp,
                windowNumber: event.windowNumber,
                context: nil,
                characters: event.characters(byApplyingModifiers: translationMods) ?? "",
                charactersIgnoringModifiers: event.charactersIgnoringModifiers ?? "",
                isARepeat: event.isARepeat,
                keyCode: event.keyCode
            ) ?? event
        }

        let action = event.isARepeat ? GHOSTTY_ACTION_REPEAT : GHOSTTY_ACTION_PRESS

        keyTextAccumulator = []
        defer { keyTextAccumulator = nil }

        let markedTextBefore = markedText.length > 0
        let keyboardIdBefore: String? = markedTextBefore ? nil : KeyboardLayout.id

        // We are in keyDown, so a key equivalent handed back to AppKit has
        // arrived and must not be redispatched.
        lastPerformKeyEvent = nil

        interpretKeyEvents([translationEvent])

        // An input method used the key to switch layouts.
        if !markedTextBefore && keyboardIdBefore != KeyboardLayout.id {
            return
        }

        syncPreedit(clearIfNeeded: markedTextBefore)

        if let list = keyTextAccumulator, !list.isEmpty {
            // Composed text (dead keys, IME commits) is never itself composing.
            for text in list {
                _ = keyAction(action, event: event, translationEvent: translationEvent, text: text)
            }
        } else {
            _ = keyAction(
                action,
                event: event,
                translationEvent: translationEvent,
                text: translationEvent.ghosttyCharacters,
                // A key that just ended a composition (Backspace cancelling a
                // preedit) is composing too, so it is not encoded.
                composing: markedText.length > 0 || markedTextBefore
            )
        }
    }

    override func keyUp(with event: NSEvent) {
        _ = keyAction(GHOSTTY_ACTION_RELEASE, event: event)
    }

    /// Cmd and Ctrl chords reach here before `keyDown`. A Ghostty binding
    /// (Cmd+C, Cmd+V, Cmd+Q, ...) runs the main menu item owning the same
    /// shortcut, else is performed by the surface; Ctrl+Return and
    /// Ctrl+/ are encoded rather than left to AppKit's context menu and beep;
    /// any other chord goes back to AppKit once, so the main menu can claim
    /// it, and if nothing does `doCommand` sends it round to `keyDown`.
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard event.type == .keyDown else { return false }
        // AppKit sends some equivalents (Ctrl+/) to the first view in the
        // hierarchy rather than the first responder.
        guard focused, let surface else { return false }
        if !inKeySequence, !hasMarkedText(), WorkspaceShortcut.perform(event, in: NSApp.mainMenu) { return true }

        var keyEvent = event.ghosttyKeyEvent(GHOSTTY_ACTION_PRESS)
        var flags = ghostty_binding_flags_e(0)
        let isBinding = (event.characters ?? "").withCString { ptr in
            keyEvent.text = ptr
            return ghostty_surface_key_is_binding(surface, keyEvent, &flags)
        }
        if isBinding {
            // A consumed binding the main menu also owns is the menu's:
            // Cmd+, is Ghostty's open_config and the app's Preferences. Not
            // mid-sequence, though: there the key continues what Ghostty
            // started.
            if !inKeySequence, Ghostty.menuMayClaim(flags),
               let menu = NSApp.mainMenu,
               Ghostty.MenuShortcut.perform(for: event, in: menu) {
                return true
            }
            keyDown(with: event)
            return true
        }

        let equivalent: String
        switch event.charactersIgnoringModifiers {
        case "\r":
            guard event.modifierFlags.contains(.control) else { return false }
            equivalent = "\r"

        case "/":
            // Ctrl+/ is Ctrl+_, which AppKit would otherwise beep at.
            guard event.modifierFlags.contains(.control),
                  event.modifierFlags.isDisjoint(with: [.shift, .command, .option])
            else { return false }
            equivalent = "_"

        default:
            // AppKit synthesizes zero-timestamp events (Cmd+. as cancel's
            // Escape); those are never ours.
            if event.timestamp == 0 { return false }

            if !event.modifierFlags.contains(.command) && !event.modifierFlags.contains(.control) {
                lastPerformKeyEvent = nil
                return false
            }

            // The same event coming back after AppKit declined it is encoded.
            if let last = lastPerformKeyEvent {
                lastPerformKeyEvent = nil
                if last == event.timestamp {
                    equivalent = event.characters ?? ""
                    break
                }
            }

            lastPerformKeyEvent = event.timestamp
            return false
        }

        guard let finalEvent = NSEvent.keyEvent(
            with: .keyDown,
            location: event.locationInWindow,
            modifierFlags: event.modifierFlags,
            timestamp: event.timestamp,
            windowNumber: event.windowNumber,
            context: nil,
            characters: equivalent,
            charactersIgnoringModifiers: equivalent,
            isARepeat: event.isARepeat,
            keyCode: event.keyCode
        ) else { return false }
        keyDown(with: finalEvent)
        return true
    }

    override func flagsChanged(with event: NSEvent) {
        guard let action = Ghostty.modifierKeyAction(keyCode: event.keyCode, flags: event.modifierFlags) else {
            return
        }
        // Mid-preedit, modifiers belong to the input method.
        if hasMarkedText() { return }
        _ = keyAction(action, event: event)
    }

    @discardableResult
    func keyAction(
        _ action: ghostty_input_action_e,
        event: NSEvent,
        translationEvent: NSEvent? = nil,
        text: String? = nil,
        composing: Bool = false
    ) -> Bool {
        guard let surface else { return false }

        var keyEvent = event.ghosttyKeyEvent(action, translationMods: translationEvent?.modifierFlags)
        keyEvent.composing = composing

        // A lone control character is Ghostty's to encode; sending it as text
        // is what would turn ctrl+enter into plain Enter.
        if let text, !text.isEmpty, let first = text.utf8.first, first >= 0x20 {
            return text.withCString { ptr in
                keyEvent.text = ptr
                return ghostty_surface_key(surface, keyEvent)
            }
        }
        return ghostty_surface_key(surface, keyEvent)
    }
}
