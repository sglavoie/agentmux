import SwiftUI
import XCTest
@testable import AgentMux

final class AppPreferencesTests: AppPreferencesTestCase {

    func testLegacyLaunchDestinationMigratesAndFollowingCLIRoundTrips() {
        let defaults = freshDefaults()
        defaults.set("automatic", forKey: "amxLaunchBackend")
        var preferences = AppPreferences.load(from: defaults)
        XCTAssertEqual(preferences.launchBackend, .workspace)
        preferences.save(to: defaults)
        XCTAssertEqual(defaults.string(forKey: "amxLaunchBackend"), "workspace")
        preferences.launchBackend = .followCLI
        preferences.save(to: defaults)
        XCTAssertEqual(AppPreferences.load(from: defaults).launchBackend, .followCLI)
    }

    func testSidebarGroupingPersistsAndDefaultsToStateFirst() {
        let defaults = freshDefaults()
        defer { defaults.removeObject(forKey: AppPreferences.Key.sidebarGrouping) }
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarGrouping, .stateThenProject)
        for grouping in WorkspaceSidebarGrouping.allCases {
            var preferences = AppPreferences()
            preferences.sidebarGrouping = grouping
            preferences.save(to: defaults)
            XCTAssertEqual(AppPreferences.load(from: defaults).sidebarGrouping, grouping)
        }
        defaults.set("unknown", forKey: AppPreferences.Key.sidebarGrouping)
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarGrouping, .stateThenProject)
    }

    func testDefaults() {
        let preferences = AppPreferences.load(from: freshDefaults())
        XCTAssertEqual(preferences, AppPreferences())
        XCTAssertEqual(preferences.binaryPath, "")
        XCTAssertFalse(preferences.launchAtLogin)
        XCTAssertEqual(preferences.hotKeyDashboard?.displayString, "⌃⌥⌘A")
        XCTAssertEqual(preferences.hotKeyNextAttention?.displayString, "⌃⌥⌘N")
        XCTAssertEqual(preferences.statusStyle, .glyphs)
        XCTAssertTrue(preferences.showWorkingCount)
        XCTAssertEqual(preferences.recentDays, 7)
        XCTAssertEqual(preferences.recentLimit, 15)
        XCTAssertTrue(preferences.useAppNotifications)
        XCTAssertTrue(preferences.playSounds)
        XCTAssertNil(preferences.snoozeUntil)
        XCTAssertEqual(preferences.environment, [:])
        XCTAssertEqual(preferences.launchBackend, .workspace)
        XCTAssertFalse(preferences.showWelcomeBack)
        XCTAssertTrue(preferences.matchWindowToTerminal)
        XCTAssertTrue(preferences.continueToNextWaiting)
        XCTAssertFalse(preferences.showOverviewInSidebar)
        XCTAssertFalse(preferences.openWorkspaceAtLaunch)
        XCTAssertTrue(preferences.confirmBeforeClosing)
        XCTAssertNil(preferences.defaultFontSize)
    }

    func testSoundPreferencePersistsAndRejectsMistypedValues() {
        let defaults = freshDefaults()
        XCTAssertTrue(AppPreferences.load(from: defaults).playSounds)
        var preferences = AppPreferences()
        preferences.playSounds = false
        preferences.save(to: defaults)
        XCTAssertFalse(AppPreferences.load(from: defaults).playSounds)
        XCTAssertFalse(defaults.bool(forKey: "amxPlaySounds"))
        defaults.set("false", forKey: AppPreferences.Key.playSounds)
        XCTAssertTrue(AppPreferences.load(from: defaults).playSounds)
        preferences.playSounds = true
        preferences.save(to: defaults)
        XCTAssertTrue(AppPreferences.load(from: defaults).playSounds)
        XCTAssertTrue(AppPreferences.Key.all.contains("amxPlaySounds"))
    }

    func testSidebarSortingPersistsSeparatelyFromGrouping() {
        let defaults = freshDefaults()
        var preferences = AppPreferences()
        preferences.sidebarGrouping = .projectThenBranch
        preferences.sidebarSort = .recentlyVisited
        preferences.save(to: defaults)
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarGrouping, .projectThenBranch)
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarSort, .recentlyVisited)
        defaults.set("unknown", forKey: AppPreferences.Key.sidebarSort)
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarSort, .manual)
    }

    func testWorkspacePreferencesRoundTripAndRejectUnknownValues() {
        let defaults = freshDefaults()
        var preferences = AppPreferences()
        preferences.launchBackend = .workspace
        preferences.openWorkspaceAtLaunch = true
        preferences.showWelcomeBack = true
        preferences.matchWindowToTerminal = false
        preferences.continueToNextWaiting = false
        preferences.showOverviewInSidebar = true
        defaults.set("unsupported", forKey: "amxDashboardPlace")
        preferences.save(to: defaults)
        XCTAssertEqual(defaults.string(forKey: "amxLaunchBackend"), "workspace")
        XCTAssertNil(defaults.string(forKey: "amxDashboardPlace"))
        XCTAssertEqual(AppPreferences.load(from: defaults), preferences)

        // The hidden default earlier builds read is the same key, so an
        // operator who set it by hand keeps the window opening at launch.
        let earlier = freshDefaults()
        earlier.set(true, forKey: "amxOpenWorkspaceAtLaunch")
        XCTAssertTrue(AppPreferences.load(from: earlier).openWorkspaceAtLaunch)

        defaults.set("ghostty", forKey: "amxLaunchBackend")
        defaults.set("yes", forKey: "amxOpenWorkspaceAtLaunch")
        defaults.set("yes", forKey: AppPreferences.Key.matchWindowToTerminal)
        XCTAssertTrue(AppPreferences.load(from: defaults).matchWindowToTerminal)
        defaults.set("yes", forKey: AppPreferences.Key.continueToNextWaiting)
        XCTAssertTrue(AppPreferences.load(from: defaults).continueToNextWaiting)
        defaults.set("yes", forKey: "amxShowWelcomeBack")
        defaults.set("yes", forKey: "amxShowOverviewInSidebar")
        defaults.set("ghostty", forKey: "amxDashboardPlace")
        let stray = AppPreferences.load(from: defaults)
        XCTAssertEqual(stray.launchBackend, .workspace)
        XCTAssertFalse(stray.openWorkspaceAtLaunch)
        XCTAssertFalse(stray.showWelcomeBack)
        XCTAssertFalse(stray.showOverviewInSidebar)
    }

    func testKeysAreThePlannedNames() {
        XCTAssertEqual(AppPreferences.Key.all, [
            "amxBinaryPath", "amxLaunchAtLogin", "amxHotKeyDashboard", "amxHotKeyNextAttention", "amxStatusStyle",
            "amxShowWorkingCount", "amxRecentDays", "amxRecentLimit", "amxUseAppNotifications", "amxPlaySounds", "amxSnoozeUntil",
            "amxEnvironment", "amxLaunchBackend", "amxOpenWorkspaceAtLaunch", "amxDefaultFontSize",
            "amxSidebarZoomPercent", "amxCompactSidebar", "amxSidebarGrouping", "amxSidebarSort", "amxDashboardPlace", "amxTerminalTheme", "amxMatchWindowToTerminal", "amxWorkspaceShortcuts", "amxConfirmBeforeClosing", "amxConfirmationPolicy", "amxShowWelcomeBack", "amxShowOverviewInSidebar", "amxContinueToNextWaiting", "amxBriefingShortcutMigrated",
        ])
    }

    func testRoundTrip() {
        let defaults = freshDefaults()
        var preferences = AppPreferences()
        preferences.binaryPath = " ~/bin/amx "
        preferences.launchAtLogin = true
        preferences.confirmBeforeClosing = false
        preferences.hotKeyDashboard = nil
        preferences.hotKeyNextAttention = HotKeyCombo(string: "ctrl+opt+j")
        preferences.statusStyle = .compact
        preferences.showWorkingCount = false
        preferences.recentDays = 30
        preferences.recentLimit = 5
        preferences.useAppNotifications = false
        preferences.snoozeUntil = Date(timeIntervalSince1970: 1_800_000_000)
        preferences.environment = ["AMX_CONFIG": "~/x.toml", "PATH": "/bin"]
        preferences.save(to: defaults)

        var expected = preferences
        expected.binaryPath = "~/bin/amx"
        XCTAssertEqual(AppPreferences.load(from: defaults), expected)
        XCTAssertEqual(defaults.string(forKey: "amxStatusStyle"), "compact")

        preferences.binaryPath = ""
        preferences.snoozeUntil = nil
        preferences.environment = [:]
        preferences.save(to: defaults)
        XCTAssertNil(defaults.object(forKey: "amxBinaryPath"))
        XCTAssertNil(defaults.object(forKey: "amxSnoozeUntil"))
        XCTAssertNil(defaults.object(forKey: "amxEnvironment"))
    }

    func testMistypedAndOutOfRangeValuesReadAsDefaults() {
        let defaults = freshDefaults()
        defaults.set("loud", forKey: "amxStatusStyle")
        defaults.set("yes", forKey: "amxShowWorkingCount")
        defaults.set(0, forKey: "amxRecentDays")
        defaults.set(5_000, forKey: "amxRecentLimit")
        defaults.set(true, forKey: "amxRecentLimit")
        defaults.set("tomorrow", forKey: "amxSnoozeUntil")
        defaults.set(["PATH": "/bin", "HOME": "/nope", "AMX_CONFIG": "a\nb", "XDG_DATA_HOME": "  "], forKey: "amxEnvironment")
        let preferences = AppPreferences.load(from: defaults)
        XCTAssertEqual(preferences.statusStyle, .glyphs)
        XCTAssertTrue(preferences.showWorkingCount)
        XCTAssertEqual(preferences.recentDays, 7)
        XCTAssertEqual(preferences.recentLimit, 15)
        XCTAssertNil(preferences.snoozeUntil)
        XCTAssertEqual(preferences.environment, ["PATH": "/bin"], "only overridable, single-line, non-blank values")
    }

    func testSaveClampsCounts() {
        let defaults = freshDefaults()
        var preferences = AppPreferences()
        preferences.recentDays = 500
        preferences.recentLimit = -3
        preferences.save(to: defaults)
        XCTAssertEqual(defaults.integer(forKey: "amxRecentDays"), AppPreferences.recentDaysRange.upperBound)
        XCTAssertEqual(defaults.integer(forKey: "amxRecentLimit"), AppPreferences.recentLimitRange.lowerBound)
    }

    func testDefaultZoomPersistsFractionalPointsAndResetRemovesOverride() {
        let defaults = freshDefaults()
        var preferences = AppPreferences()
        preferences.defaultFontSize = 17.5
        preferences.save(to: defaults)
        XCTAssertEqual(AppPreferences.load(from: defaults).defaultFontSize, 17.5)
        preferences.defaultFontSize = nil
        preferences.save(to: defaults)
        XCTAssertNil(defaults.object(forKey: AppPreferences.Key.defaultFontSize))
    }

    func testDefaultZoomRejectsInvalidStoredValuesAndClampsSavedValues() {
        let defaults = freshDefaults()
        for value: Any in ["17", true, 0, 73, Float.nan, Float.infinity] {
            defaults.set(value, forKey: AppPreferences.Key.defaultFontSize)
            XCTAssertNil(AppPreferences.load(from: defaults).defaultFontSize)
        }
        for (value, expected): (Float, Float?) in [(1, 6), (100, 72), (.nan, nil), (.infinity, nil)] {
            var preferences = AppPreferences()
            preferences.defaultFontSize = value
            preferences.save(to: defaults)
            XCTAssertEqual(AppPreferences.load(from: defaults).defaultFontSize, expected)
        }
    }

    @MainActor
    func testDefaultZoomChangesAreSavedAndReportedImmediately() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var sizes: [Float?] = []
        model.onChange = { _, new in sizes.append(new.defaultFontSize) }
        model.preferences.defaultFontSize = 18
        XCTAssertEqual(AppPreferences.load(from: defaults).defaultFontSize, 18)
        model.preferences.defaultFontSize = nil
        XCTAssertNil(AppPreferences.load(from: defaults).defaultFontSize)
        XCTAssertEqual(sizes, [18, nil])
    }

    func testSidebarZoomPersistsAndRejectsOrClampsOutOfRangeValues() {
        let defaults = freshDefaults()
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarZoomPercent, 100)
        var preferences = AppPreferences()
        preferences.sidebarZoomPercent = 130
        preferences.save(to: defaults)
        XCTAssertEqual(AppPreferences.load(from: defaults).sidebarZoomPercent, 130)
        for value: Any in ["130", true, 50, 300] {
            defaults.set(value, forKey: AppPreferences.Key.sidebarZoomPercent)
            XCTAssertEqual(AppPreferences.load(from: defaults).sidebarZoomPercent, 100)
        }
        for (value, expected) in [(10, 70), (500, 200)] {
            preferences.sidebarZoomPercent = value
            preferences.save(to: defaults)
            XCTAssertEqual(AppPreferences.load(from: defaults).sidebarZoomPercent, expected)
        }
    }

    func testCompactSidebarPersistsAndRejectsMistypedValues() {
        let defaults = freshDefaults()
        XCTAssertFalse(AppPreferences.load(from: defaults).compactSidebar)
        var preferences = AppPreferences()
        preferences.compactSidebar = true
        preferences.save(to: defaults)
        XCTAssertTrue(AppPreferences.load(from: defaults).compactSidebar)
        defaults.set("true", forKey: AppPreferences.Key.compactSidebar)
        XCTAssertFalse(AppPreferences.load(from: defaults).compactSidebar)
    }

    func testTerminalThemePersistsAsGhosttysValue() {
        let defaults = freshDefaults()
        XCTAssertNil(AppPreferences.load(from: defaults).terminalTheme)
        var preferences = AppPreferences()
        preferences.terminalTheme = TerminalTheme("Dracula")
        preferences.save(to: defaults)
        XCTAssertEqual(defaults.string(forKey: AppPreferences.Key.terminalTheme), "Dracula")
        preferences.terminalTheme = TerminalTheme(" Night Owl ", dark: "Dracula")
        preferences.save(to: defaults)
        XCTAssertEqual(defaults.string(forKey: AppPreferences.Key.terminalTheme), "light:Night Owl,dark:Dracula")
        XCTAssertEqual(AppPreferences.load(from: defaults).terminalTheme, preferences.terminalTheme)
        preferences.terminalTheme = nil
        preferences.save(to: defaults)
        XCTAssertNil(defaults.object(forKey: AppPreferences.Key.terminalTheme))
    }

    func testTerminalThemeReadsOnlyWhatGhosttyCanCarry() {
        XCTAssertEqual(TerminalTheme(configValue: "dark: B , light:A"), TerminalTheme("A", dark: "B"))
        for refused in ["", " ", "a,b", "light:A", "light:A,light:B", "light:A,dark:", "x:A,dark:B", "A\nB", "light:A,dark:B,c"] {
            XCTAssertNil(TerminalTheme(configValue: refused), refused)
        }
        let defaults = freshDefaults()
        defaults.set(true, forKey: AppPreferences.Key.terminalTheme)
        XCTAssertNil(AppPreferences.load(from: defaults).terminalTheme)
    }

    func testAvailableThemesMergeBundledAndUserThemes() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("amx-themes-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: root) }
        let bundled = root.appendingPathComponent("bundled"), user = root.appendingPathComponent("user")
        for (dir, names) in [(bundled, ["Dracula", "3024 Day", ".DS_Store"]), (user, ["Dracula", "mine", "bad,name"])] {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            for name in names { FileManager.default.createFile(atPath: dir.appendingPathComponent(name).path, contents: Data()) }
        }
        XCTAssertEqual(TerminalTheme.available(bundled: bundled, user: user), ["3024 Day", "Dracula", "mine"])
        XCTAssertEqual(TerminalTheme.available(bundled: bundled, user: root.appendingPathComponent("missing")),
                       ["3024 Day", "Dracula"])
        XCTAssertTrue(TerminalTheme.available().contains("Catppuccin Mocha"), "the app bundles Ghostty's themes")
    }

    @MainActor
    func testThemeChoicesAreSavedAndReportedImmediately() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var themes: [TerminalTheme?] = []
        model.onChange = { old, new in if old.terminalTheme != new.terminalTheme { themes.append(new.terminalTheme) } }

        model.separateDarkTheme = true
        XCTAssertNil(model.preferences.terminalTheme, "no Dark Mode theme without a theme")
        model.themeName = "Night Owl"
        model.separateDarkTheme = true
        XCTAssertEqual(model.darkThemeName, "Night Owl", "starts from the theme in use")
        model.darkThemeName = "Dracula"
        model.themeName = "3024 Day"
        XCTAssertEqual(AppPreferences.load(from: defaults).terminalTheme, TerminalTheme("3024 Day", dark: "Dracula"))
        model.separateDarkTheme = false
        model.themeName = nil
        XCTAssertNil(defaults.object(forKey: AppPreferences.Key.terminalTheme))
        XCTAssertEqual(themes, [
            TerminalTheme("Night Owl"), TerminalTheme("Night Owl", dark: "Night Owl"),
            TerminalTheme("Night Owl", dark: "Dracula"), TerminalTheme("3024 Day", dark: "Dracula"),
            TerminalTheme("3024 Day"), nil,
        ])

        model.availableThemes = ["Dracula"]
        model.themeName = "Gone"
        XCTAssertEqual(model.themeChoices, ["Dracula", "Gone"], "a chosen theme stays listed")
    }

    /// A Settings theme reaches the config every terminal is built from, and
    /// changing it reloads the open ones without resetting their zoom.
    func testATerminalThemeChangeReloadsOpenTerminals() {
        var old = AppPreferences()
        XCTAssertNil(AppDelegate.terminalOverrides(old).theme)
        var new = old
        new.terminalTheme = TerminalTheme("Night Owl", dark: "Dracula")
        XCTAssertEqual(AppDelegate.terminalOverrides(new).lines.last, "theme = light:Night Owl,dark:Dracula")
        XCTAssertEqual(AppDelegate.terminalReload(from: old, to: new), .keepZoom)
        XCTAssertEqual(AppDelegate.terminalReload(from: new, to: old), .keepZoom)
        new.defaultFontSize = 18
        XCTAssertEqual(AppDelegate.terminalReload(from: old, to: new), .resetFontSize, "a reset reloads the theme too")
        old = new
        new.recentDays = 3
        XCTAssertNil(AppDelegate.terminalReload(from: old, to: new))
    }

    func testEnvironmentOverridesApply() {
        let shell = LaunchEnvironment(home: "/Users/me", path: "/usr/bin", forwarded: ["AMX_CONFIG": "/a", "XDG_RUNTIME_DIR": "/r"])
        let applied = shell.applying(["PATH": "/opt/bin", "AMX_CONFIG": "/b", "HOME": "/ignored"])
        XCTAssertEqual(applied.path, "/opt/bin")
        XCTAssertEqual(applied.home, "/Users/me")
        XCTAssertEqual(applied.forwarded, ["AMX_CONFIG": "/b", "XDG_RUNTIME_DIR": "/r"])
        XCTAssertEqual(applied.value(of: "PATH"), "/opt/bin")
        XCTAssertEqual(EnvironmentOverrides.names(detected: shell),
                       EnvironmentOverrides.commonNames + ["XDG_RUNTIME_DIR"])
    }
}
