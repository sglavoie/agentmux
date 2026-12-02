import AppKit
import XCTest
@testable import AgentMux

/// What the workspace says when the daemon is away, what it calls sessions
/// and the views about them, and what a right-click on a line offers.
@MainActor
final class WorkspacePolishTests: XCTestCase {
    private typealias F = WorkspaceFixture
    private var app: FakeWorkspaceApp!
    private var workspace: WorkspaceWindowController!

    private let sessions = [
        F.tmux(1, project: "api", profile: "work"),
        F.tmux(2, project: "api", profile: "personal"),
        F.tmux(4, project: "web"),
    ]

    override func setUp() async throws {
        app = FakeWorkspaceApp()
        workspace = WorkspaceWindowController(delegate: app, glyphs: .fallback)
        app.store.onChange = { [weak self] in self?.workspace.refresh() }
        workspace.openForTesting()
    }

    override func tearDown() async throws {
        workspace.window.close()
        workspace = nil
        app = nil
    }

    private func index(of key: AttentionCycler.Key) throws -> Int {
        try XCTUnwrap(workspace.items.firstIndex { item in
            if case let .row(row) = item { return row.key == key }
            return false
        })
    }

    private func index(ofView id: String) throws -> Int {
        try XCTUnwrap(workspace.items.firstIndex { item in
            if case let .view(view) = item { return view.id == id }
            return false
        })
    }

    private func perform(_ item: NSMenuItem) throws {
        _ = try XCTUnwrap(item.target).perform(try XCTUnwrap(item.action), with: item)
    }

    private var waitingNote: String? {
        (workspace.inspector.lines.first as? NSTextField)?.stringValue
    }

    func testStoryCellVisibilityAccessibilityAndUtilityReuse() {
        let cell = WorkspaceRowCellView()
        let row = WorkspaceSidebar.row(sessions[0], now: .now, glyphs: .fallback)
        cell.show(row, muteGlyph: "", projectTitleColor: .yellow)
        XCTAssertTrue(cell.storyLabel.isHidden)
        XCTAssertEqual(cell.titleLabel.chip, .yellow)
        cell.show(row, muteGlyph: "", story: "Allow creating notes?")
        XCTAssertFalse(cell.storyLabel.isHidden)
        XCTAssertEqual(cell.storyLabel.stringValue, "Allow creating notes?")
        XCTAssertEqual(cell.storyLabel.font, cell.detailLabel.font)
        XCTAssertEqual(cell.storyLabel.maximumNumberOfLines, 1)
        XCTAssertTrue(cell.toolTip?.contains("Allow creating notes?") == true)
        XCTAssertTrue(cell.accessibilityLabel()?.contains("Allow creating notes?") == true)
        cell.show(row, muteGlyph: "")
        XCTAssertTrue(cell.storyLabel.isHidden)
        XCTAssertFalse(cell.toolTip?.contains("Allow creating notes?") == true)
        cell.show(row, muteGlyph: "", projectTitleColor: .yellow, story: "Done")
        cell.show(WorkspaceUtilityView.dashboard)
        XCTAssertTrue(cell.storyLabel.isHidden)
        XCTAssertEqual(cell.storyLabel.stringValue, "")
        XCTAssertNil(cell.titleLabel.chip)
        XCTAssertEqual(cell.titleLabel.textColor, .labelColor)
    }

    func testProjectTitleColorFollowsTheSessionAcrossSidebarLayouts() throws {
        var live = sessions + [F.tmux(5, project: "")]
        live[0].pinned = true
        live[1].name = "Fix authentication"
        live[1].iconState = "key"
        live[1].attention = true
        app.store.apply(snapshot: F.snapshot(live))

        func cell(_ id: Int) throws -> WorkspaceRowCellView {
            let line = try index(of: .embedded(F.runtimeID(id)))
            return try XCTUnwrap(workspace.sidebar.view(atColumn: 0, row: line, makeIfNecessary: true) as? WorkspaceRowCellView)
        }

        let api = try XCTUnwrap(cell(1).titleLabel.chip)
        let web = try XCTUnwrap(cell(4).titleLabel.chip)
        XCTAssertNotEqual(api, web)
        for grouping in WorkspaceSidebarGrouping.allCases {
            workspace.setSidebarGrouping(grouping)
            for compact in [false, true] {
                workspace.setCompactSidebar(compact)
                XCTAssertEqual(try cell(1).titleLabel.chip, api)
                let named = try cell(2)
                XCTAssertEqual(named.nameLabel.chip, api)
                XCTAssertNil(named.titleLabel.chip)
                XCTAssertNil(named.detailLabel.chip)
                XCTAssertEqual(named.nameLabel.textColor, WorkspaceProjectTitleColors.foreground)
                XCTAssertEqual(try cell(4).titleLabel.chip, web)
                XCTAssertNil(try cell(5).titleLabel.chip)
            }
        }
        workspace.setSidebarWaitingOnly(true)
        XCTAssertEqual(try cell(2).nameLabel.chip, api)
    }

    func testProjectTitlePaletteKeepsColorsDistinctAndReadable() throws {
        let projects = Set((1...12).map { "project-\($0)" })
        var colors = WorkspaceProjectTitleColors()
        colors.update(projects: projects)
        let backgrounds = try Dictionary(uniqueKeysWithValues: projects.map { project in
            (project, try XCTUnwrap(colors.background(for: project)))
        })
        XCTAssertEqual(Set(backgrounds.values).count, projects.count)

        func luminance(_ color: NSColor) -> CGFloat {
            func linear(_ channel: CGFloat) -> CGFloat {
                channel <= 0.04045 ? channel / 12.92 : pow((channel + 0.055) / 1.055, 2.4)
            }
            return 0.2126 * linear(color.redComponent) + 0.7152 * linear(color.greenComponent)
                + 0.0722 * linear(color.blueComponent)
        }

        for name: NSAppearance.Name in [.aqua, .darkAqua, .accessibilityHighContrastAqua, .accessibilityHighContrastDarkAqua] {
            try XCTUnwrap(NSAppearance(named: name)).performAsCurrentDrawingAppearance {
                guard let text = WorkspaceProjectTitleColors.foreground.usingColorSpace(.sRGB) else {
                    return XCTFail("Could not resolve the title foreground in \(name)")
                }
                for background in backgrounds.values {
                    guard let fill = background.usingColorSpace(.sRGB) else {
                        XCTFail("Could not resolve the title background in \(name)")
                        continue
                    }
                    let a = luminance(text)
                    let b = luminance(fill)
                    XCTAssertEqual(fill.alphaComponent, 1)
                    XCTAssertGreaterThanOrEqual((max(a, b) + 0.05) / (min(a, b) + 0.05), 7, "\(name): \(fill)")
                }
            }
        }
        colors.update(projects: projects.union(["another-project"]))
        for (project, background) in backgrounds {
            XCTAssertEqual(colors.background(for: project), background)
        }
    }

    func testMuteAndBellLeadTheTitleSoTruncationKeepsThem() {
        var session = WorkspaceFixture.tmux(1, project: "Lyzma", profile: "personal")
        session.muted = true
        let row = WorkspaceSidebar.row(session, now: .now, glyphs: .fallback)
        let cell = WorkspaceRowCellView()
        cell.show(row, muteGlyph: "🔇", bell: true)
        let title = cell.titleLabel.stringValue
        XCTAssertTrue(title.hasPrefix("🔔 🔇 "), title)
        XCTAssertTrue(title.hasSuffix(row.sessionLabel), title)
    }

    func testStoriesGrowOnlyExpandedSessionRowsAndUseDelegateCommand() throws {
        workspace.window.close()
        let sidebar = PolishStoriesSidebar()
        workspace = WorkspaceWindowController(delegate: app, glyphs: .fallback, sidebar: sidebar)
        workspace.openForTesting()
        let runner = PolishStoriesRunner()
        workspace.stories = WorkspaceStories(runner: runner)
        var calls: [[String]] = []
        var command = AMXCommand(binary: URL(fileURLWithPath: "/amx"), launchEnvironment: LaunchEnvironment(home: "/fixture", path: "/bin"))
        command.runner = { _, args, _, _ in
            calls.append(args)
            let payload = Data(#"{"schema_version":1,"data":{"screen":"blocked","prompt":{"summary":"Allow creating notes?"}}}"#.utf8)
            return .finished(.init(status: 0, stdout: payload, stderr: Data()))
        }
        app.recapCommand = command
        var session = F.tmux(1, project: "api", icon: "key")
        app.store.apply(snapshot: F.snapshot([session]))
        var line = try index(of: .embedded(F.runtimeID(1)))
        XCTAssertEqual(workspace.tableView(workspace.sidebar, heightOfRow: line), 42)
        sidebar.fullReloads = 0
        sidebar.reloadedRows = []
        sidebar.heightChanges = []
        runner.release()
        XCTAssertEqual(sidebar.fullReloads, 0)
        XCTAssertEqual(sidebar.reloadedRows, [IndexSet(integer: line)])
        XCTAssertTrue(sidebar.heightChanges.contains(IndexSet(integer: line)))
        XCTAssertEqual(calls, [["send", F.runtimeID(1), "--look", "--json"]])
        XCTAssertEqual(workspace.tableView(workspace.sidebar, heightOfRow: line), 58)
        let cell = try XCTUnwrap(workspace.tableView(workspace.sidebar, viewFor: nil, row: line) as? WorkspaceRowCellView)
        XCTAssertEqual(cell.storyLabel.stringValue, "Allow creating notes?")
        session.name = "Named session"
        app.store.apply(snapshot: F.snapshot([session]))
        line = try index(of: .embedded(F.runtimeID(1)))
        XCTAssertEqual(workspace.tableView(workspace.sidebar, heightOfRow: line), 74)
        workspace.setCompactSidebar(true)
        line = try index(of: .embedded(F.runtimeID(1)))
        XCTAssertEqual(workspace.tableView(workspace.sidebar, heightOfRow: line), 58)
        let compact = try XCTUnwrap(workspace.tableView(workspace.sidebar, viewFor: nil, row: line) as? WorkspaceRowCellView)
        XCTAssertTrue(compact.storyLabel.isHidden)
        workspace.setCompactSidebar(false)
        session.iconState = "bolt"
        app.store.apply(snapshot: F.snapshot([session]))
        line = try index(of: .embedded(F.runtimeID(1)))
        XCTAssertEqual(workspace.tableView(workspace.sidebar, heightOfRow: line), 58)
        XCTAssertEqual(workspace.stories.text(for: .embedded(F.runtimeID(1))), "")
        XCTAssertTrue(runner.pending.isEmpty)
    }

    func testFinishedStoryReadsLastFourMessagesThroughDelegate() {
        let runner = PolishStoriesRunner()
        workspace.stories = WorkspaceStories(runner: runner)
        var calls: [[String]] = []
        var command = AMXCommand(binary: URL(fileURLWithPath: "/amx"), launchEnvironment: LaunchEnvironment(home: "/fixture", path: "/bin"))
        command.runner = { _, args, _, _ in
            calls.append(args)
            let payload = Data(###"{"schema_version":1,"data":{"session":{"id":"conversation","harness":"codex"},"messages":[{"role":"assistant","text":"## Tests passed"}]}}"###.utf8)
            return .finished(.init(status: 0, stdout: payload, stderr: Data()))
        }
        app.recapCommand = command
        let session = F.tmux(1, project: "api", harness: "codex", icon: "stop", conversation: "conversation")
        app.store.apply(snapshot: F.snapshot([session]))
        runner.release()
        XCTAssertEqual(calls, [["session", "show", "--last", "4", "--json", "--", "codex:conversation"]])
        XCTAssertEqual(workspace.stories.text(for: .embedded(F.runtimeID(1))), "Tests passed")
    }

    func testASLQuestionsRemoveStoriesWithoutStartingReads() throws {
        let runner = PolishStoriesRunner()
        workspace.stories = WorkspaceStories(runner: runner)
        var session = F.tmux(1, project: "api", icon: "question")
        session.aslRunID = "run"
        var snapshot = F.snapshot([session])
        var waiting = CompanionASLWaiting()
        waiting.runID = "run"
        waiting.runtimeSessionID = F.runtimeID(1)
        waiting.latestQuestionID = "question"
        waiting.unanswered = 1
        snapshot.asl.waiting = [waiting]
        app.store.apply(snapshot: snapshot)
        XCTAssertTrue(runner.pending.isEmpty)
        XCTAssertEqual(workspace.stories.text(for: .embedded(F.runtimeID(1))), "")
    }

    // MARK: A daemon that is away

    func testADownDaemonIsWhatThePaneAndTheInspectorSay() throws {
        app.store.apply(.disconnected(.notRunning, retryIn: 0.5))
        XCTAssertEqual(workspace.placeholder.titleLabel.stringValue, "Daemon not running")
        XCTAssertEqual(workspace.placeholder.button.title, WorkspaceWindowController.startDaemonTitle)
        XCTAssertFalse(workspace.placeholder.button.isHidden)
        XCTAssertEqual(waitingNote, "Daemon not running", "not that nothing is waiting")
        workspace.placeholder.press()
        XCTAssertEqual(app.daemonStarts, 1)
        XCTAssertEqual(app.made, [], "starting the daemon starts no agent")

        app.store.apply(.disconnected(.unsupported, retryIn: 0.5))
        XCTAssertEqual(workspace.placeholder.titleLabel.stringValue, "Daemon too old — choose Restart Daemon")
        XCTAssertEqual(workspace.placeholder.button.title, WorkspaceWindowController.restartDaemonTitle)
        XCTAssertFalse(workspace.placeholder.button.isHidden, "the Restart Daemon the notice names")
        workspace.placeholder.press()
        XCTAssertEqual(app.daemonRestarts, 1)
        XCTAssertEqual(app.daemonStarts, 1)

        app.store.apply(.disconnected(.heartbeatLost, retryIn: 0.5))
        XCTAssertEqual(workspace.placeholder.titleLabel.stringValue, "Reconnecting…")
        XCTAssertFalse(workspace.placeholder.messageLabel.stringValue.contains("listed are"),
                       "nothing is listed, so it does not speak of the sessions listed")
        XCTAssertFalse(workspace.placeholder.button.isHidden, "a daemon that stopped answering is not waited on for good")
        XCTAssertEqual(workspace.placeholder.button.title, WorkspaceWindowController.restartDaemonTitle)
        XCTAssertEqual(waitingNote, "Reconnecting… (the daemon is not answering)")

        app.store.apply(.disconnected(.bye("restart"), retryIn: 0.5))
        XCTAssertEqual(workspace.placeholder.titleLabel.stringValue, "Reconnecting…")
        XCTAssertTrue(workspace.placeholder.button.isHidden, "a restart under way: nothing to do but wait")

        app.store.apply(snapshot: F.snapshot([]))
        XCTAssertEqual(workspace.placeholder.titleLabel.stringValue, "No live sessions")
        XCTAssertEqual(workspace.placeholder.button.title, "Launch project…")
        XCTAssertEqual(waitingNote, WorkspaceInspectorView.nothingWaiting)
    }

    // MARK: Names

    func testTheSessionNameIsUsedInTheTitleAndTheAlerts() throws {
        var named = sessions
        named[0].name = "release notes"
        app.store.apply(snapshot: F.snapshot(named))
        workspace.select(.embedded(F.runtimeID(1)))
        XCTAssertEqual(workspace.window.title, "release notes")
        workspace.select(.embedded(F.runtimeID(2)))
        XCTAssertEqual(workspace.window.title, "api — personal", "one with no name is its project and profile")
        XCTAssertEqual(workspace.window.subtitle, try XCTUnwrap(workspace.state.selectedRow).detail,
                       "the sidebar's line for the session, there with the sidebar hidden")
        XCTAssertFalse(workspace.window.subtitle.isEmpty)

        var asked: [String] = []
        workspace.confirmClose = { row, answer in
            asked.append(row.displayName)
            answer(false)
        }
        workspace.closeSession(.embedded(F.runtimeID(1)))
        XCTAssertEqual(asked, ["release notes"])
        let cell = try XCTUnwrap(workspace.tableView(workspace.sidebar, viewFor: nil,
                                                     row: try index(of: .embedded(F.runtimeID(1)))) as? WorkspaceRowCellView)
        XCTAssertEqual(cell.closeButton.toolTip, "End release notes…")
    }

    func testAViewAboutASessionNamesIt() throws {
        var named = sessions
        named[0].name = "release notes"
        app.store.apply(snapshot: F.snapshot(named))
        workspace.select(.embedded(F.runtimeID(1)), focus: true)
        workspace.openTerminalBesideSession()
        let id = "terminal:\(F.runtimeID(1))#1"
        func cell() throws -> WorkspaceRowCellView {
            try XCTUnwrap(workspace.tableView(workspace.sidebar, viewFor: nil, row: try index(ofView: id)) as? WorkspaceRowCellView)
        }
        XCTAssertEqual(try cell().detailLabel.stringValue, "", "a shell running nothing has a blank line")
        XCTAssertEqual(try cell().toolTip, "Shell · release notes")

        workspace.toggleSwitcher()
        workspace.switcher.enter("release")
        XCTAssertTrue(workspace.switcher.shown.map(\.detail).contains("Shell · release notes"))

        // Its session ends: the terminal leaves the sidebar and switcher too.
        app.store.apply(snapshot: F.snapshot([named[1], named[2]]))
        XCTAssertNil(workspace.views.view(id))
        XCTAssertTrue(workspace.isSwitching, "session cleanup preserves an open switcher")
        XCTAssertTrue(workspace.switcher.shown.isEmpty)
    }

    // MARK: Right-click

    func testTheRightClickMenuOfAnEmbeddedSession() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        let key = AttentionCycler.Key.embedded(F.runtimeID(1))
        let items = workspace.contextMenuItems(forRow: try index(of: key))
        func item(_ title: String) throws -> NSMenuItem { try XCTUnwrap(items.first { $0.title == title }) }

        var copied: [String] = []
        workspace.copyToPasteboard = { copied.append($0) }
        try perform(item(WorkspaceWindowController.copyRuntimeSessionIDTitle))
        XCTAssertEqual(copied, [F.runtimeID(1)])

        try perform(item(WorkspaceWindowController.newTerminalTitle))
        XCTAssertEqual(workspace.viewSelection, "terminal:\(F.runtimeID(1))#1")

        var asked = 0
        workspace.confirmClose = { _, answer in
            asked += 1
            answer(false)
        }
        try perform(item(WorkspaceWindowController.endSessionTitle))
        XCTAssertEqual(asked, 1, "always asked first")
        XCTAssertEqual(app.ended, [])
    }

    /// The inspector's Color…, Icon…, and Mute act on the line under the
    /// pointer, wherever the pane is.
    func testTheRightClickMenuColorsIconsAndMutesTheClickedSession() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        let work = try XCTUnwrap(workspace.state.row(.embedded(F.runtimeID(1))))
        let personal = try XCTUnwrap(workspace.state.row(.embedded(F.runtimeID(2))))
        workspace.activate(work)
        let items = workspace.contextMenuItems(forRow: try index(of: personal.key))
        func item(_ title: String) throws -> NSMenuItem { try XCTUnwrap(items.first { $0.title == title }) }

        try perform(item("Color…"))
        XCTAssertEqual(workspace.viewSelection, WorkspaceUtilityView.picker(.colorPicker, runtimeSessionID: F.runtimeID(2))?.id)
        try perform(item("Icon…"))
        XCTAssertEqual(workspace.viewSelection, WorkspaceUtilityView.picker(.iconPicker, runtimeSessionID: F.runtimeID(2))?.id)
        try perform(item("Mute"))
        XCTAssertEqual(app.muteToggles, [personal])

    }

    /// A right-click on the list's empty space offers where to go and what
    /// to open, sent to the app as the main menu's items are.
    func testTheListsEmptySpaceOffersGoToAndNewViews() {
        let items = workspace.contextMenuItems(forRow: -1)
        XCTAssertEqual(items.map(\.title), ["Go to…", "New Shell", "Dashboard", "Overview"])
        XCTAssertTrue(items.allSatisfy { $0.target === app })
        XCTAssertEqual(workspace.sidebar.hasMenu?(-1), true)
    }

    func testAViewOffersCloseAndAHeadingNoMenu() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        // A heading, and the Dashboard while nothing runs in it, have nothing.
        XCTAssertTrue(workspace.contextMenuItems(forRow: 0).isEmpty)
        XCTAssertTrue(workspace.contextMenuItems(forRow: try index(ofView: "dashboard")).isEmpty)
        XCTAssertEqual(workspace.sidebar.hasMenu?(0), false, "no menu rather than an empty one")
        XCTAssertEqual(workspace.sidebar.hasMenu?(try index(of: .embedded(F.runtimeID(1)))), true)

        workspace.open(WorkspaceViewRequest(kind: "shell", directory: "/work/api"))
        let items = workspace.contextMenuItems(forRow: try index(ofView: "shell:/work/api"))
        XCTAssertEqual(items.map(\.title), ["Name Terminal…", "Close"])
        workspace.confirmViewClose = { _, answer in answer(true) }
        try perform(items[1])
        XCTAssertNil(workspace.views.view("shell:/work/api"))
    }

    // MARK: Small things

    func testHiddenTrailingViewsLeaveTheTitleTheLine() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        let cell = WorkspaceRowCellView()
        let tmux = try XCTUnwrap(workspace.state.row(.embedded(F.runtimeID(1))))
        cell.show(tmux, muteGlyph: "", sessionKey: "1")
        XCTAssertTrue(cell.titleClearsClose)
        XCTAssertTrue(cell.titleClearsKey)
        cell.show(WorkspaceUtilityView.dashboard)
        XCTAssertFalse(cell.titleClearsClose)
        XCTAssertFalse(cell.titleClearsKey)
    }

    /// The source list restyles a cell's textField, which drew the selected
    /// line's title dark on its dark pill.
    func testASessionTitleKeepsTheColorItsLineSets() {
        let cell = WorkspaceRowCellView()
        XCTAssertNil(cell.textField)
        cell.setTabText(nil)
        XCTAssertEqual(cell.titleLabel.textColor, .labelColor)
        XCTAssertEqual(cell.detailLabel.textColor, .secondaryLabelColor)
    }

    /// The list's grays are too faint on the selected line's opaque pill.
    func testASelectedLineMutesItsDetailLessThanTheList() {
        let cell = WorkspaceRowCellView()
        cell.setTabText(nil, selected: true)
        XCTAssertEqual(cell.titleLabel.textColor, .labelColor)
        XCTAssertEqual(cell.detailLabel.textColor, WorkspaceRowCellView.selectedDetailColor)
        XCTAssertEqual(cell.keyLabel.textColor, WorkspaceRowCellView.selectedDetailColor)
    }

    /// Muting the label color once fixed it to the appearance current then,
    /// which drew the selected line's detail black on the dark pill.
    func testASelectedLinesDetailIsLightInTheDarkAppearance() {
        func resolved(_ name: NSAppearance.Name) -> CGFloat {
            var white: CGFloat = -1
            NSAppearance(named: name)!.performAsCurrentDrawingAppearance {
                let color = WorkspaceRowCellView.selectedDetailColor.usingColorSpace(.genericGray)!
                white = color.whiteComponent
                XCTAssertEqual(color.alphaComponent, 0.8, accuracy: 0.01)
            }
            return white
        }
        XCTAssertEqual(resolved(.darkAqua), 1, accuracy: 0.01)
        XCTAssertEqual(resolved(.aqua), 0, accuracy: 0.01)
    }

    func testTheSidebarToggleIsTheSidebarSymbol() {
        XCTAssertEqual(workspace.sidebarToggle.image?.accessibilityDescription, "Toggle Sidebar")
        XCTAssertNotNil(NSImage(systemSymbolName: "sidebar.left", accessibilityDescription: nil))
    }

    func testAWaitingRowIsTintedUnderThePointerAndWhilePressed() {
        let row = WorkspaceWaitingRowView(WorkspaceWaitingRow(
            key: .embedded(F.runtimeID(1)), title: "api — work", detail: "", glyph: "", toolTip: ""
        ))
        XCTAssertEqual(row.fillColor, WorkspaceWaitingRowView.restingFill)
        row.isHovered = true
        XCTAssertEqual(row.fillColor, WorkspaceWaitingRowView.hoveredFill)
        row.isPressed = true
        XCTAssertEqual(row.fillColor, WorkspaceWaitingRowView.pressedFill)
        row.isPressed = false
        row.isHovered = false
        XCTAssertEqual(row.fillColor, WorkspaceWaitingRowView.restingFill)
    }
}

private final class PolishStoriesRunner: ASLWorkRunner {
    var pending: [() -> Void] = []
    func run<T>(_ work: @escaping () -> T, then: @escaping (T) -> Void) {
        pending.append { then(work()) }
    }
    func release() { pending.removeFirst()() }
}

@MainActor
private final class PolishStoriesSidebar: WorkspaceSidebarView {
    var fullReloads = 0
    var reloadedRows: [IndexSet] = []
    var heightChanges: [IndexSet] = []
    override func reloadData() { fullReloads += 1; super.reloadData() }
    override func reloadData(forRowIndexes rows: IndexSet, columnIndexes columns: IndexSet) {
        reloadedRows.append(rows)
        super.reloadData(forRowIndexes: rows, columnIndexes: columns)
    }
    override func noteHeightOfRows(withIndexesChanged indexes: IndexSet) {
        heightChanges.append(indexes)
        super.noteHeightOfRows(withIndexesChanged: indexes)
    }
}
