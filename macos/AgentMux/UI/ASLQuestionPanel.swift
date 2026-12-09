import AppKit
import SwiftUI

// The ASL answer panel: a floating panel that answers one run's supervisor
// questions through the daemon, `asl_snapshot` (for the row and its token),
// then `asl_question` per body, then `asl_action` per submission. The rules
// live in `ASLResponseState`; `ASLQuestionFlow` runs the requests they ask
// for, and the controller owns the window.

/// A panel that can take keyboard focus without the app being active first.
final class ASLPanel: NSPanel {
    override var canBecomeKey: Bool { true }

    /// The panel is being moved by the app rather than dragged.
    private(set) var isPlacing = false

    /// Opens on the workspace window's screen while it is open, else the
    /// pointer's, unless the operator dragged the panel somewhere that is
    /// still on a connected screen.
    func place(saved: CGRect?, workspace: CGRect?) {
        let placement = PanelPlacement(screens: NSScreen.screens.map {
            PanelPlacement.Screen(frame: $0.frame, visibleFrame: $0.visibleFrame)
        })
        guard let target = placement.frame(
            size: frame.size, saved: saved, workspace: workspace, pointer: NSEvent.mouseLocation
        ) else { return center() }
        isPlacing = true
        setFrame(target, display: false)
        isPlacing = false
    }
}

extension PanelNoticeKind {
    /// The colour a panel's notice is shown in: only an error is red.
    var color: Color {
        switch self {
        case .info: return .secondary
        case .confirm: return .orange
        case .error: return .red
        }
    }
}

/// The app the operator was in before an answer panel took the keyboard.
/// The panels activate Agent Mux to be typed in; when one goes, the keyboard
/// goes back there instead of staying with an app that has no window in
/// front. Coming from the app itself, AppKit already gives it back to the
/// window that had it.
struct KeyboardReturn {
    private var app: NSRunningApplication?
    private weak var window: NSWindow?
    private weak var responder: NSResponder?

    /// Called before a panel that is not yet shown activates the app.
    mutating func note(frontmost: NSRunningApplication? = NSWorkspace.shared.frontmostApplication) {
        app = Self.returnTarget(frontmost: frontmost, own: ProcessInfo.processInfo.processIdentifier)
        window = app == nil ? NSApp.keyWindow : nil
        responder = window?.firstResponder
    }

    /// Called once the panel is gone. Only while the app is still active:
    /// an operator who went elsewhere meanwhile keeps the app they chose.
    mutating func giveBack() {
        let app = self.app
        self.app = nil
        if app == nil, NSApp.isActive, let window, window.isVisible,
           NSApp.keyWindow == nil || NSApp.keyWindow === window {
            window.makeKey()
            if let responder, (responder as? NSView)?.isHiddenOrHasHiddenAncestor != true {
                window.makeFirstResponder(responder)
            }
        }
        window = nil
        responder = nil
        guard let app, !app.isTerminated, NSApp.isActive, !AppDelegate.isRunningTests else { return }
        app.activate()
    }

    nonisolated static func returnTarget(frontmost: NSRunningApplication?, own: pid_t) -> NSRunningApplication? {
        guard let frontmost, frontmost.processIdentifier != own else { return nil }
        return frontmost
    }
}

/// What an answer panel's notice says, said aloud as it appears: VoiceOver
/// does not read a line of text that changes under it. "Press the key again
/// to confirm" and a failure interrupt; what happened waits its turn.
enum PanelAnnouncement {
    static func priority(_ kind: PanelNoticeKind) -> NSAccessibilityPriorityLevel {
        kind == .info ? .medium : .high
    }

    static func post(_ notice: String, kind: PanelNoticeKind) {
        guard !notice.isEmpty, let element = NSApp.keyWindow ?? NSApp.mainWindow else { return }
        NSAccessibility.post(element: element, notification: .announcementRequested,
                             userInfo: [.announcement: notice, .priority: priority(kind).rawValue])
    }
}

/// A reply is read by an agent, often as a command or a path: typing
/// `"amx doctor --strict"` must reach it as typed, not as
/// `“amx doctor —strict”`. SwiftUI's `TextEditor` takes the system's smart
/// quotes, dashes, and replacements, so each is turned off on the text view
/// behind it.
enum PlainTextEditing {
    static func apply(in view: NSView) {
        if let text = view as? NSTextView {
            text.isAutomaticQuoteSubstitutionEnabled = false
            text.isAutomaticDashSubstitutionEnabled = false
            text.isAutomaticTextReplacementEnabled = false
            text.isAutomaticSpellingCorrectionEnabled = false
            text.isAutomaticTextCompletionEnabled = false
        }
        view.subviews.forEach(apply(in:))
    }
}

/// Owns the one answer panel. It floats above other windows. Every opening
/// is the operator's (Answer…, a banner, the menu), so it takes the keyboard:
/// the reply editor is focused, and Esc closes the panel rather than reaching
/// the terminal that had the keyboard before.
@MainActor
final class ASLQuestionPanelController: NSObject, NSWindowDelegate {
    let flow: ASLQuestionFlow
    private var panel: ASLPanel?
    var isVisible: Bool { panel?.isVisible == true }
    /// The form closed itself, its answer accepted; `notice` says so, and
    /// the menu should be refreshed.
    var onFinish: (_ notice: String?) -> Void = { _ in }
    /// The workspace window's frame while it is open, to open on its screen.
    var workspaceFrame: () -> CGRect? = { nil }
    private let frames: PanelFrameStore
    private var keyboardReturn = KeyboardReturn()

    init(flow: ASLQuestionFlow? = nil, defaults: UserDefaults? = AppDelegate.isRunningTests ? nil : .standard) {
        let flow = flow ?? ASLQuestionFlow()
        self.flow = flow
        frames = PanelFrameStore(key: "AgentMuxASLPanelFrame", defaults: defaults)
        super.init()
        flow.onClose = { [weak self] notice in self?.finish(notice) }
        flow.onLateResult = { [weak self] notice in self?.onFinish(notice) }
    }

    func show(_ target: ASLAnswerTarget) {
        flow.open(target)
        let panel = self.panel ?? makePanel()
        if !panel.isVisible {
            keyboardReturn.note()
            panel.place(saved: frames.load(), workspace: workspaceFrame())
        }
        panel.orderFrontRegardless()
        NSApp.activate()
        panel.makeKey()
    }

    /// A successful queue submission retires this panel without returning
    /// the keyboard to a terminal between answer panels.
    func dismissForQueue() {
        flow.cancel()
        keyboardReturn = KeyboardReturn()
        panel?.orderOut(nil)
    }

    /// The operator dragged the panel: it opens there next time.
    func windowDidMove(_ notification: Notification) {
        guard let panel, !panel.isPlacing, panel.isVisible else { return }
        frames.save(panel.frame)
    }

    /// The operator resized the panel: it opens at that size next time.
    func windowDidEndLiveResize(_ notification: Notification) {
        guard let panel, !panel.isPlacing, panel.isVisible else { return }
        frames.save(panel.frame)
    }

    /// An answer on its way keeps the panel open, so its result is shown.
    func windowShouldClose(_ sender: NSWindow) -> Bool {
        Self.mayClose(flow)
    }

    static func mayClose(_ flow: ASLQuestionFlow) -> Bool {
        !(flow.phase == .open && flow.state.inFlight)
    }

    /// The operator closed the panel: the body goes with it, and unsent
    /// drafts are kept for this run.
    func windowWillClose(_ notification: Notification) {
        flow.cancel()
        keyboardReturn.giveBack()
    }

    private func finish(_ notice: String?) {
        // orderOut does not send windowWillClose; the flow has already reset.
        panel?.orderOut(nil)
        keyboardReturn.giveBack()
        onFinish(notice)
    }

    private func makePanel() -> ASLPanel {
        let panel = ASLPanel(
            contentRect: NSRect(x: 0, y: 0, width: 520, height: 440),
            styleMask: [.titled, .closable, .resizable, .nonactivatingPanel, .utilityWindow],
            backing: .buffered,
            defer: true
        )
        WorkspaceWindowChrome.adopt(panel)
        panel.title = "Agent Mux — Supervisor Question"
        panel.isFloatingPanel = true
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.isReleasedWhenClosed = false
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.delegate = self
        panel.contentView = NSHostingView(rootView: ASLQuestionView(
            flow: flow,
            onClose: { [weak panel] in panel?.close() },
            onEditorFocus: { [weak panel] in
                // Typing needs the app active and the panel key.
                NSApp.activate()
                panel?.makeKey()
                if let content = panel?.contentView { PlainTextEditing.apply(in: content) }
            }
        ))
        self.panel = panel
        return panel
    }
}
