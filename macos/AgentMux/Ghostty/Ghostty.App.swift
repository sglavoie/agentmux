// Ported and trimmed from Ghostty's macOS app (MIT); see macos/NOTICE-ghostty.
import AppKit
import GhosttyKit
import UniformTypeIdentifiers

/// Receives what only the application can decide.
protocol GhosttyAppDelegate: AnyObject {
    /// A `quit` binding fired in a terminal. Agent Mux.app outlives its
    /// terminals, so nothing quits unless the delegate does it.
    func ghosttyAppDidRequestQuit(_ app: Ghostty.App)
    func ghosttyAppDidChangeConfig(_ app: Ghostty.App)
}

extension GhosttyAppDelegate {
    func ghosttyAppDidChangeConfig(_ app: Ghostty.App) {}
}

extension Ghostty {
    /// Owns the one `ghostty_app_t`, answers its runtime callbacks, and keeps
    /// track of every surface made from it.
    ///
    /// Ownership runs one way: a live surface holds its app strongly and the
    /// app only lists its surfaces weakly, so the app can never be freed under
    /// a surface. `shutdown()` is the explicit end: it closes every surface,
    /// then frees the app.
    final class App {
        enum Readiness: String {
            /// `closed` is after `shutdown()`: no app object and no surfaces.
            case loading, error, ready, closed
        }

        weak var delegate: GhosttyAppDelegate?

        private(set) var readiness: Readiness = .loading

        private(set) var config: Config

        private var appearanceObserver: NSKeyValueObservation?

        /// Rebuilds the layered config, so a reload re-applies the overrides.
        private let makeConfig: () -> Config

        /// Every surface view made from this app that has not been closed.
        private let registry = NSHashTable<SurfaceView>.weakObjects()

        private(set) var app: ghostty_app_t? {
            didSet {
                guard let old = oldValue else { return }
                ghostty_app_free(old)
            }
        }

        init(makeConfig: @escaping () -> Config = { Config() }) {
            self.makeConfig = makeConfig
            config = makeConfig()
            Self.logDiagnostics(config)
            guard let cfg = config.config else {
                readiness = .error
                return
            }

            var runtime = ghostty_runtime_config_s(
                userdata: Unmanaged.passUnretained(self).toOpaque(),
                supports_selection_clipboard: true,
                wakeup_cb: { userdata in App.wakeup(userdata) },
                action_cb: { app, target, action in App.action(app!, target: target, action: action) },
                read_clipboard_cb: { userdata, loc, state in App.readClipboard(userdata, location: loc, state: state) },
                confirm_read_clipboard_cb: { userdata, str, state, request in
                    App.confirmReadClipboard(userdata, string: str, state: state, request: request)
                },
                write_clipboard_cb: { userdata, loc, content, len, confirm in
                    App.writeClipboard(userdata, location: loc, content: content, len: len, confirm: confirm)
                },
                close_surface_cb: { userdata, needsConfirm in App.closeSurface(userdata, needsConfirm: needsConfirm) }
            )

            guard let app = ghostty_app_new(&runtime, cfg) else {
                Ghostty.logger.critical("ghostty_app_new failed")
                readiness = .error
                return
            }
            self.app = app

            ghostty_app_set_focus(app, NSApp.isActive)
            let center = NotificationCenter.default
            center.addObserver(
                self, selector: #selector(keyboardSelectionDidChange),
                name: NSTextInputContext.keyboardSelectionDidChangeNotification, object: nil)
            center.addObserver(
                self, selector: #selector(applicationDidBecomeActive),
                name: NSApplication.didBecomeActiveNotification, object: nil)
            center.addObserver(
                self, selector: #selector(applicationDidResignActive),
                name: NSApplication.didResignActiveNotification, object: nil)

            // Conditional themes and color-scheme queries follow the system
            // appearance, reported once now and on every change.
            appearanceObserver = NSApplication.shared.observe(\.effectiveAppearance, options: [.initial, .new]) {
                [weak self] application, _ in
                guard let self, let app = self.app else { return }
                ghostty_app_set_color_scheme(app, Ghostty.colorScheme(for: application.effectiveAppearance))
                // A workspace appearance override can hide system changes
                // from viewDidChangeEffectiveAppearance, including on hidden
                // surfaces. Their conditional themes still follow the system.
                for surface in self.surfaces { surface.syncColorScheme() }
            }

            readiness = .ready
        }

        deinit {
            shutdown()
        }

        // MARK: Surfaces

        /// The surfaces made from this app that are still open.
        var surfaces: [SurfaceView] {
            registry.allObjects.filter { $0.surface != nil }
        }

        /// A new terminal running `configuration`, or nil when the app is not
        /// ready or Ghostty could not create the surface. The caller owns the
        /// view; closing or releasing it frees the surface and ends what it ran.
        func makeSurface(_ configuration: SurfaceConfiguration = SurfaceConfiguration()) -> SurfaceView? {
            guard readiness == .ready, app != nil else { return nil }
            let view = SurfaceView(app: self, configuration: configuration)
            guard view.surface != nil else { return nil }
            return view
        }

        func register(_ view: SurfaceView) {
            registry.add(view)
        }

        func unregister(_ view: SurfaceView) {
            registry.remove(view)
        }

        /// The open surface view hosting `surface`, if this app made it.
        func surfaceView(for surface: ghostty_surface_t?) -> SurfaceView? {
            guard let surface,
                  let view = Ghostty.surfaceHost(from: ghostty_surface_userdata(surface)) as? SurfaceView,
                  view.surface == surface else {
                return nil
            }
            return view
        }

        /// Closes every surface, then frees the app. Idempotent; afterwards
        /// the app makes no surfaces and its views are inert.
        func shutdown() {
            for view in registry.allObjects {
                view.close()
            }
            registry.removeAllObjects()
            NotificationCenter.default.removeObserver(self)
            appearanceObserver = nil
            app = nil
            if readiness == .ready {
                readiness = .closed
            }
        }

        // MARK: App operations

        func appTick() {
            guard let app else { return }
            ghostty_app_tick(app)
        }

        /// Reloads the layered config from disk and hands it to the app, which
        /// passes it to every surface; the applied value comes back through
        /// `GHOSTTY_ACTION_CONFIG_CHANGE`. Every surface has taken it by the
        /// time this returns. `resetFontSize` also moves manually zoomed
        /// surfaces to the new default. Returns whether the config applied.
        @discardableResult
        func reloadConfig(resetFontSize: Bool = false) -> Bool {
            guard let app else { return false }
            let fresh = makeConfig()
            Self.logDiagnostics(fresh)
            guard let cfg = fresh.config else {
                Ghostty.logger.warning("config reload failed; keeping the current config")
                return false
            }
            // Ghostty clones what it keeps, so the old config can go.
            config = fresh
            // The callback replaces this with the applied conditional theme.
            withExtendedLifetime(fresh) { ghostty_app_update_config(app, cfg) }
            if resetFontSize {
                for surface in surfaces { surface.resetZoom(nil) }
            }
            return true
        }

        /// Opens the Agent Mux Ghostty config file, creating an empty one on
        /// first use.
        static func openConfig(at url: URL = Config.userConfigURL()) {
            guard ensureConfigFile(at: url) else { return }
            // A .conf file often has no default app; TextEdit always can.
            if NSWorkspace.shared.urlForApplication(toOpen: url) != nil {
                NSWorkspace.shared.open(url)
            } else if let textEdit = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.apple.TextEdit") {
                NSWorkspace.shared.open([url], withApplicationAt: textEdit, configuration: NSWorkspace.OpenConfiguration())
            }
        }

        /// Whether a config file exists at `url` afterwards. An existing file
        /// is never rewritten.
        @discardableResult
        static func ensureConfigFile(at url: URL) -> Bool {
            let fm = FileManager.default
            if fm.fileExists(atPath: url.path) { return true }
            do {
                try fm.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
                try "# Ghostty settings for Agent Mux.app's terminals. See https://ghostty.org/docs/config\n"
                    .write(to: url, atomically: true, encoding: .utf8)
                return true
            } catch {
                Ghostty.logger.warning("creating \(url.path, privacy: .public) failed: \(error.localizedDescription, privacy: .public)")
                return false
            }
        }

        static func logDiagnostics(_ config: Config) {
            for message in config.diagnostics {
                Ghostty.logger.warning("config: \(message, privacy: .public)")
            }
        }

        // MARK: Notifications

        @objc private func keyboardSelectionDidChange(_ notification: Notification) {
            guard let app else { return }
            ghostty_app_keyboard_changed(app)
        }

        @objc private func applicationDidBecomeActive(_ notification: Notification) {
            guard let app else { return }
            ghostty_app_set_focus(app, true)
        }

        @objc private func applicationDidResignActive(_ notification: Notification) {
            guard let app else { return }
            ghostty_app_set_focus(app, false)
        }

        // MARK: Runtime callbacks

        private static func appState(from userdata: UnsafeMutableRawPointer?) -> App? {
            guard let userdata else { return nil }
            return Unmanaged<App>.fromOpaque(userdata).takeUnretainedValue()
        }

        private static func appState(from app: ghostty_app_t) -> App? {
            appState(from: ghostty_app_userdata(app))
        }

        static func wakeup(_ userdata: UnsafeMutableRawPointer?) {
            guard let state = appState(from: userdata) else { return }
            // Wakeup may arrive on any thread; the tick belongs to the main one.
            DispatchQueue.main.async { state.appTick() }
        }

        static func action(_ app: ghostty_app_t, target: ghostty_target_s, action: ghostty_action_s) -> Bool {
            switch target.tag {
            case GHOSTTY_TARGET_APP, GHOSTTY_TARGET_SURFACE:
                break
            default:
                Ghostty.logger.warning("unknown action target=\(target.tag.rawValue)")
                return false
            }

            switch Ghostty.disposition(of: action.tag) {
            case .ignored:
                Ghostty.logger.debug("ignored action=\(action.tag.rawValue)")
                return false

            case .surface:
                // The view is found now, while the target is certainly alive;
                // what it does with the action may happen later.
                guard target.tag == GHOSTTY_TARGET_SURFACE,
                      let view = appState(from: app)?.surfaceView(for: target.target.surface) else {
                    return false
                }
                return view.perform(action)

            case .app:
                return performAppAction(app, target: target, action: action)
            }
        }

        private static func performAppAction(_ app: ghostty_app_t, target: ghostty_target_s, action: ghostty_action_s) -> Bool {
            switch action.tag {
            case GHOSTTY_ACTION_QUIT:
                guard let state = appState(from: app) else { return false }
                Ghostty.onMain { [weak state] in
                    guard let state else { return }
                    state.delegate?.ghosttyAppDidRequestQuit(state)
                }
                return true

            case GHOSTTY_ACTION_OPEN_URL:
                return openURL(action.action.open_url)

            case GHOSTTY_ACTION_OPEN_CONFIG:
                Ghostty.onMain { openConfig() }
                return true

            case GHOSTTY_ACTION_RELOAD_CONFIG:
                appState(from: app)?.reloadConfig()
                return true

            case GHOSTTY_ACTION_CONFIG_CHANGE:
                // This is the resolved conditional theme, including changes
                // driven by NSApplication's system appearance. Surface config
                // and OSC color changes never recolor the workspace chrome.
                guard target.tag == GHOSTTY_TARGET_APP else { return true }
                guard let state = appState(from: app),
                      let raw = action.action.config_change.config,
                      let applied = Config(cloning: raw) else { return false }
                Ghostty.onMain { [weak state] in
                    guard let state else { return }
                    state.config = applied
                    state.delegate?.ghosttyAppDidChangeConfig(state)
                }
                return true

            default:
                return false
            }
        }
    }
}
