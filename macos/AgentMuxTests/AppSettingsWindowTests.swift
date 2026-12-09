import SwiftUI
import XCTest
@testable import AgentMux

/// The settings model and the settings window.
final class AppSettingsWindowTests: AppPreferencesTestCase {
    @MainActor
    func testCloseConfirmationPersistsAndChangesImmediately() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var changes: [Bool] = []
        model.onChange = { _, new in changes.append(new.confirmBeforeClosing) }
        model.preferences.confirmBeforeClosing = false
        XCTAssertFalse(AppPreferences.load(from: defaults).confirmBeforeClosing)
        XCTAssertFalse(PreferencesModel(defaults: defaults).preferences.confirmBeforeClosing)
        model.preferences.confirmBeforeClosing = true
        XCTAssertTrue(AppPreferences.load(from: defaults).confirmBeforeClosing)
        XCTAssertEqual(changes, [false, true])

        for invalid: Any in ["false", 0, 1] {
            defaults.set(invalid, forKey: AppPreferences.Key.confirmBeforeClosing)
            XCTAssertTrue(AppPreferences.load(from: defaults).confirmBeforeClosing)
        }
    }

    @MainActor
    func testModelSavesEachChangeAndReportsIt() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var changes: [(AppPreferences, AppPreferences)] = []
        model.onChange = { changes.append(($0, $1)) }
        model.preferences.hotKeyNextAttention = HotKeyCombo(string: "ctrl+opt+cmd+m")
        XCTAssertEqual(defaults.string(forKey: "amxHotKeyNextAttention"), "ctrl+opt+cmd+m")
        XCTAssertEqual(changes.count, 1)
        XCTAssertEqual(changes.first?.0.hotKeyNextAttention, HotKeyPreference.nextAttention.default)
        model.preferences.hotKeyNextAttention = HotKeyCombo(string: "ctrl+opt+cmd+m")
        XCTAssertEqual(changes.count, 1, "an unchanged value is not reported")

        defaults.set("iconOnly", forKey: "amxStatusStyle")
        model.refresh()
        XCTAssertEqual(model.preferences.statusStyle, .iconOnly, "refresh reads a defaults write")
    }

    @MainActor
    func testBinaryPathIsCommittedOnlyWhenEditingEnds() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var changes: [(AppPreferences, AppPreferences)] = []
        model.onChange = { changes.append(($0, $1)) }

        for prefix in ["/", "/us", "/usr/loc"] {
            model.binaryPathDraft = prefix
        }
        XCTAssertTrue(changes.isEmpty, "typing changes nothing the app runs")
        XCTAssertEqual(model.preferences.binaryPath, "")
        XCTAssertNil(defaults.object(forKey: AMXBinaryResolver.overrideDefaultsKey))
        XCTAssertNil(model.binaryOverrideProblem, "a partial path is not judged until it is committed")

        model.binaryPathDraft = "/no/such/amx"
        model.commitBinaryPath()
        XCTAssertEqual(changes.count, 1)
        XCTAssertEqual(changes.first?.1.binaryPath, "/no/such/amx")
        XCTAssertEqual(defaults.string(forKey: AMXBinaryResolver.overrideDefaultsKey), "/no/such/amx")
        XCTAssertEqual(model.binaryOverrideProblem, "Not an executable file.")
        model.commitBinaryPath()
        XCTAssertEqual(changes.count, 1, "committing again changes nothing")

        // A path chosen in the panel, or written elsewhere, shows in the field.
        model.preferences.binaryPath = "/bin/ls"
        XCTAssertEqual(model.binaryPathDraft, "/bin/ls")
        defaults.set("/bin/cat", forKey: AMXBinaryResolver.overrideDefaultsKey)
        model.refresh()
        XCTAssertEqual(model.binaryPathDraft, "/bin/cat")
    }

    @MainActor
    func testEnvironmentIsCommittedOnlyWhenEditingEnds() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var changes: [(AppPreferences, AppPreferences)] = []
        model.onChange = { changes.append(($0, $1)) }

        for prefix in ["/", "/us", "/usr/bi"] {
            model.environmentDrafts["PATH"] = prefix
        }
        XCTAssertTrue(changes.isEmpty, "typing a PATH changes nothing amx runs with")
        XCTAssertEqual(model.preferences.environment, [:])
        XCTAssertNil(defaults.object(forKey: EnvironmentOverrides.defaultsKey))

        model.environmentDrafts["PATH"] = "/usr/bin:/bin"
        model.commitEnvironment()
        XCTAssertEqual(changes.count, 1)
        XCTAssertEqual(changes.first?.1.environment, ["PATH": "/usr/bin:/bin"])
        XCTAssertEqual(EnvironmentOverrides.load(from: defaults), ["PATH": "/usr/bin:/bin"])
        model.commitEnvironment()
        XCTAssertEqual(changes.count, 1, "committing again changes nothing")

        model.environmentDrafts["PATH"] = ""
        model.commitEnvironment()
        XCTAssertEqual(model.preferences.environment, [:], "an emptied field removes the override")
        XCTAssertEqual(model.environmentDrafts, [:])

        // An override written elsewhere shows in the field.
        EnvironmentOverrides.save(["AMX_CONFIG": "~/x.toml"], to: defaults)
        model.refresh()
        XCTAssertEqual(model.environmentDrafts, ["AMX_CONFIG": "~/x.toml"])
    }

    @MainActor
    func testWordingOfTheMenuBarSection() {
        XCTAssertEqual(PreferencesModel.recentDaysLabel(1), "Recent: last day")
        XCTAssertEqual(PreferencesModel.recentDaysLabel(7), "Recent: last 7 days")
        XCTAssertEqual(PreferencesModel.recentLimitLabel(1), "Recent: at most 1 conversation")
        XCTAssertEqual(PreferencesModel.recentLimitLabel(10), "Recent: at most 10 conversations")
        XCTAssertNil(PreferencesModel.workingCountNote(.glyphs))
        XCTAssertEqual(PreferencesModel.workingCountNote(.compact), "Only the “Glyphs and counts” status shows a working count.")
        XCTAssertNotNil(PreferencesModel.workingCountNote(.iconOnly))
    }

    @MainActor
    func testSettingsSaysWhenNotificationsAreNotAllowed() {
        XCTAssertEqual(PreferencesModel.notificationPermissionNote(.denied),
                       "Not allowed — macOS blocks Agent Mux's notifications.")
        XCTAssertNil(PreferencesModel.notificationPermissionNote(.authorized))
        XCTAssertNil(PreferencesModel.notificationPermissionNote(.notDetermined), "never asked is not denied")
        XCTAssertEqual(PreferencesModel.notificationSettingsURL.absoluteString,
                       "x-apple.systempreferences:com.apple.Notifications-Settings.extension")

        let model = PreferencesModel(defaults: freshDefaults())
        var refreshes = 0
        model.onRefreshAuthorization = { refreshes += 1 }
        model.refresh()
        XCTAssertEqual(refreshes, 1, "opening Settings reads the permission again")
    }

    @MainActor
    func testModelDescribesTheSnooze() {
        let model = PreferencesModel(defaults: freshDefaults())
        XCTAssertEqual(model.snoozeDescription, "Not snoozed")
        var notification = CompanionNotification()
        notification.indefinite = true
        model.daemonNotification = notification
        XCTAssertEqual(model.snoozeDescription, "Snoozed until resumed")
        notification.indefinite = false
        notification.snoozedUntil = Int64(Date().timeIntervalSince1970) + 3600
        model.daemonNotification = notification
        XCTAssertTrue(model.snoozeDescription.hasPrefix("Snoozed until "), "snoozed_until is a Unix second")
        XCTAssertNotEqual(model.snoozeDescription, "Not snoozed")
        XCTAssertTrue(model.isSnoozed)
    }

    @MainActor
    func testResumeClearsTheSnoozePreferencesShows() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        var asked = 0
        model.onResumeSnooze = { asked += 1 }
        XCTAssertFalse(model.isSnoozed)

        // With the feed live the snooze is the daemon's, and the app clears it.
        var notification = CompanionNotification()
        notification.indefinite = true
        model.daemonNotification = notification
        model.preferences.snoozeUntil = .distantFuture
        XCTAssertTrue(model.isSnoozed)
        model.resumeSnooze()
        XCTAssertEqual(asked, 1)
        XCTAssertEqual(model.preferences.snoozeUntil, .distantFuture, "the daemon's answer is what gets mirrored")
        model.daemonNotification = CompanionNotification()
        XCTAssertFalse(model.isSnoozed, "the daemon's snooze outranks the stored one")

        // With no feed there is only the stored snooze to forget.
        model.daemonNotification = nil
        XCTAssertTrue(model.isSnoozed)
        model.resumeSnooze()
        XCTAssertEqual(asked, 1, "nothing is sent to a daemon that is not there")
        XCTAssertNil(model.preferences.snoozeUntil)
        XCTAssertNil(defaults.object(forKey: "amxSnoozeUntil"), "so a restarted daemon is not snoozed again")
        XCTAssertTrue(defaults.bool(forKey: SnoozeMirror.resumeQueuedKey),
                      "and the same daemon, still snoozed when the feed is back, is asked to resume")
        XCTAssertFalse(model.isSnoozed)
        XCTAssertEqual(model.snoozeDescription, "Not snoozed")

        model.preferences.snoozeUntil = Date().addingTimeInterval(-60)
        XCTAssertFalse(model.isSnoozed, "a snooze that ran out is not one to clear")
    }

    @MainActor
    func testResumeWithTheFeedLiveQueuesNothing() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        model.onResumeSnooze = {}
        var notification = CompanionNotification()
        notification.indefinite = true
        model.daemonNotification = notification
        model.resumeSnooze()
        XCTAssertFalse(defaults.bool(forKey: SnoozeMirror.resumeQueuedKey))
    }

    @MainActor
    func testOpeningSettingsReadsTheBackendStatusAgain() {
        let model = PreferencesModel(defaults: freshDefaults())
        var reads = 0
        model.onRefreshBackend = { reads += 1 }
        model.refresh()
        XCTAssertEqual(reads, 1)
        let controller = PreferencesWindowController(model: model)
        controller.show()
        defer { controller.window.close() }
        XCTAssertEqual(reads, 2, "showing Settings re-reads it rather than showing the launch-time status")
    }

    func testDaemonSettingsButtonsAreTitleCase() {
        XCTAssertEqual(DaemonSettingsView.checkTitle, "Check Settings")
        XCTAssertEqual(DaemonSettingsView.restartTitle, "Restart Daemon to Apply")
    }

    @MainActor
    func testSettingsWindowHasAFixedSize() {
        let controller = PreferencesWindowController(model: PreferencesModel(defaults: freshDefaults()))
        defer { controller.window.close() }
        XCTAssertFalse(controller.window.styleMask.contains(.resizable),
                       "the content is laid out at a fixed width, so the window does not resize")
        XCTAssertEqual(controller.window.contentLayoutRect.width, PreferencesWindowController.contentWidth, accuracy: 1)
    }

    @MainActor
    func testSettingsUsesToolbarTabsWithTitlesAndSymbols() throws {
        let controller = PreferencesWindowController(model: PreferencesModel(defaults: freshDefaults()))
        defer { controller.window.close() }
        let tabs = try XCTUnwrap(controller.window.contentViewController as? PreferencesTabViewController)
        XCTAssertTrue(tabs === controller.tabViewController)
        XCTAssertEqual(tabs.tabStyle, .toolbar)
        XCTAssertEqual(controller.window.toolbarStyle, .preference)
        XCTAssertEqual(tabs.tabViewItems.map(\.label), ["General", "Shortcuts", "Appearance", "Workspace", "Advanced"])
        for (item, tab) in zip(tabs.tabViewItems, PreferencesTab.allCases) {
            XCTAssertEqual(item.identifier as? String, tab.rawValue)
            XCTAssertNotNil(item.image, "\(tab.title) has an SF Symbol")
            XCTAssertNotNil(NSImage(systemSymbolName: tab.symbolName, accessibilityDescription: nil), tab.symbolName)
            XCTAssertTrue(item.viewController is NSHostingController<PreferencesView>)
        }
        XCTAssertEqual(controller.selectedTab, .general, "a first open shows General")
    }

    @MainActor
    func testSettingsRemembersTheSelectedTab() {
        let defaults = freshDefaults()
        let model = PreferencesModel(defaults: defaults)
        XCTAssertEqual(model.selectedTab, .general)
        model.selectedTab = .appearance
        XCTAssertEqual(PreferencesModel(defaults: defaults).selectedTab, .appearance, "the next launch opens on the same tab")
        defaults.set("retired", forKey: PreferencesTab.defaultsKey)
        XCTAssertEqual(PreferencesModel(defaults: defaults).selectedTab, .general, "an unknown tab falls back to General")

        model.selectedTab = .shortcuts
        let controller = PreferencesWindowController(model: model)
        let window = controller.window // made on first show
        defer { window.close() }
        XCTAssertEqual(controller.selectedTab, .shortcuts, "the window opens on the remembered tab")
        let tabs = controller.tabViewController!
        tabs.selectedTabViewItemIndex = PreferencesTab.allCases.firstIndex(of: .advanced)!
        XCTAssertEqual(model.selectedTab, .advanced, "picking a tab in the toolbar is remembered")
        XCTAssertEqual(defaults.string(forKey: PreferencesTab.defaultsKey), PreferencesTab.advanced.rawValue)
    }

    @MainActor
    func testRequestsOpenSettingsAtTheirTab() {
        let model = PreferencesModel(defaults: freshDefaults())
        let controller = PreferencesWindowController(model: model)
        let window = controller.window
        defer { window.close() }
        XCTAssertEqual(controller.selectedTab, .general)
        model.amxBinarySettingsRequest += 1
        XCTAssertEqual(model.selectedTab, .advanced, "Open Settings on an amx-not-found alert shows Advanced")
        XCTAssertEqual(controller.selectedTab, .advanced)
        model.launchSettingsRequest += 1
        XCTAssertEqual(model.selectedTab, .workspace, "Launch Settings shows Workspace")
        XCTAssertEqual(controller.selectedTab, .workspace)
    }

    @MainActor
    func testTabChangeEndsRecordingAndCommitsTheBinaryPath() {
        let model = PreferencesModel(defaults: freshDefaults())
        let controller = PreferencesWindowController(model: model)
        let window = controller.window
        defer { window.close() }
        controller.dashboardRecorder.addMonitor = { _ in NSObject() }
        controller.dashboardRecorder.removeMonitor = { _ in }
        controller.dashboardRecorder.start(onStateChange: { _ in }, onRecord: { _ in })
        model.binaryPathDraft = "/opt/amx"
        model.selectedTab = .appearance
        XCTAssertFalse(controller.dashboardRecorder.isRecording, "leaving Shortcuts stops a recording")
        XCTAssertEqual(model.preferences.binaryPath, "/opt/amx", "leaving a tab applies the typed binary path")
    }

    @MainActor
    func testSettingsWindowTakesEachPanesHeight() {
        let model = PreferencesModel(defaults: freshDefaults())
        let controller = PreferencesWindowController(model: model)
        defer { controller.window.close() }
        let appearance = controller.idealHeight(of: .appearance)
        let shortcuts = controller.idealHeight(of: .shortcuts)
        XCTAssertGreaterThan(appearance, PreferencesWindowController.minimumContentHeight)
        XCTAssertGreaterThan(shortcuts, appearance, "Shortcuts lists every workspace command; Appearance has one section")

        let window = controller.window
        let chrome = { window.frame.height - window.contentView!.frame.height }
        let available = { (window.screen ?? NSScreen.main).map { $0.visibleFrame.height - PreferencesWindowController.screenMargin - chrome() } }
        for tab in [PreferencesTab.appearance, .shortcuts, .general] {
            model.selectedTab = tab
            let expected = PreferencesWindowController.contentHeight(ideal: controller.idealHeight(of: tab), available: available())
            XCTAssertEqual(window.contentView!.frame.height, expected, accuracy: 1, "\(tab.title) sets the height")
            XCTAssertEqual(window.contentLayoutRect.width, PreferencesWindowController.contentWidth, accuracy: 1, "every tab keeps the width")
            XCTAssertFalse(window.styleMask.contains(.resizable))
        }
    }

    func testPaneHeightsStayOnScreen() {
        typealias Controller = PreferencesWindowController
        XCTAssertEqual(Controller.contentHeight(ideal: 300.2, available: 900), 301)
        XCTAssertEqual(Controller.contentHeight(ideal: 1500, available: 700), 700, "a tall pane scrolls within the screen")
        XCTAssertEqual(Controller.contentHeight(ideal: 40, available: 900), Controller.minimumContentHeight)
        XCTAssertEqual(Controller.contentHeight(ideal: 0, available: nil), Controller.fallbackContentHeight, "an unmeasured pane")
        XCTAssertEqual(Controller.contentHeight(ideal: .infinity, available: 500), 500)
        XCTAssertEqual(Controller.contentHeight(ideal: 900, available: 20), Controller.minimumContentHeight, "never below the minimum")
    }

    func testASharedRecorderRecordsForOneRowAtATime() {
        let recorder = HotKeyRecorder()
        recorder.addMonitor = { _ in NSObject() }
        recorder.removeMonitor = { _ in }
        recorder.start(scope: .application, owner: WorkspaceShortcut.runs, onStateChange: { _ in }, onRecord: { _ in })
        XCTAssertEqual(recorder.owner, AnyHashable(WorkspaceShortcut.runs))
        recorder.start(scope: .application, owner: WorkspaceShortcut.history, onStateChange: { _ in }, onRecord: { _ in })
        XCTAssertEqual(recorder.owner, AnyHashable(WorkspaceShortcut.history), "starting another row moves the recording there")
        recorder.stop()
        XCTAssertNil(recorder.owner)
        XCTAssertFalse(recorder.isRecording)
    }
}
