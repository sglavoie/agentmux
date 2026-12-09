import AppKit
import XCTest
@testable import AgentMux

/// What showing the inspector, turning it, and clicking in it do to the window.
@MainActor
final class WorkspaceInspectorWindowTests: WorkspaceInspectorTestCase {
    // MARK: Window

    /// Hidden, the inspector takes no room; shown, the pane gives up its
    /// width to it and the terminal keeps the keyboard.
    func testTheInspectorIsHiddenUntilAskedForAndTakesNoKeyboard() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.select(.embedded(F.runtimeID(1)), focus: true)
        let terminal = try XCTUnwrap(workspace.terminalView(for: F.runtimeID(1)))
        workspace.window.layoutIfNeeded()
        XCTAssertTrue(workspace.isInspectorCollapsed)
        XCTAssertTrue(workspace.inspector.isHiddenOrHasHiddenAncestor)
        let wide = terminal.frame.width

        workspace.inspectorToggle.performClick(nil)
        workspace.window.layoutIfNeeded()
        XCTAssertFalse(workspace.isInspectorCollapsed)
        XCTAssertFalse(workspace.inspector.isHiddenOrHasHiddenAncestor)
        XCTAssertLessThan(terminal.frame.width, wide)
        XCTAssertTrue(workspace.window.firstResponder === terminal, "showing it does not take the keyboard")
        XCTAssertFalse(workspace.isSidebarCollapsed, "the two sidebars are hidden and shown apart")

        workspace.toggleInspector()
        workspace.window.layoutIfNeeded()
        XCTAssertTrue(workspace.isInspectorCollapsed)
        XCTAssertEqual(terminal.frame.width, wide)
        XCTAssertEqual(app.inspectorChanges.map(\.collapsed), [false, true])
        XCTAssertEqual(app.sidebarCollapses, [])
    }

    func testTheWaitingTabGoesToTheSessionThatIsClicked() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorCollapsed(false)
        XCTAssertEqual(workspace.inspector.tabs.label(forSegment: 0), "Waiting 2")
        let lines = workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
        XCTAssertEqual(lines.map(\.titleLabel.stringValue), ["web — work", "api — personal"])

        lines[1].press()
        XCTAssertEqual(workspace.content, .terminal(runtimeSessionID: F.runtimeID(2)))
        XCTAssertTrue(workspace.window.firstResponder === workspace.terminalView(for: F.runtimeID(2)),
                      "as a click on its line in the session list does")

        lines[0].press()
        XCTAssertEqual(workspace.content, .terminal(runtimeSessionID: F.runtimeID(4)))

        var settled = sessions
        settled[1].attention = false
        settled[2].attention = false
        app.store.apply(snapshot: F.snapshot(settled))
        XCTAssertEqual(workspace.inspector.tabs.label(forSegment: 0), "Waiting")
        XCTAssertEqual((workspace.inspector.lines.first as? NSTextField)?.stringValue, WorkspaceInspectorView.nothingWaiting)
    }

    func testAnswerOnAWaitingRowAsksTheAppAndLeavesThePaneAndTheKeyboard() throws {
        var asking = sessions
        asking[1] = F.tmux(2, project: "api", profile: "personal", icon: "key", attention: true, changedAtMS: 300_000)
        asking.append(F.tmux(3, project: "docs", icon: "stop", attention: true))
        app.store.apply(snapshot: F.snapshot(asking))
        workspace.select(.embedded(F.runtimeID(1)), focus: true)
        let terminal = try XCTUnwrap(workspace.terminalView(for: F.runtimeID(1)))
        workspace.setInspectorCollapsed(false)
        workspace.window.layoutIfNeeded()

        let lines = workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
        XCTAssertEqual(lines.map(\.titleLabel.stringValue), ["api — personal", "web — work", "docs — work"])
        XCTAssertEqual(lines.map { $0.answerButton?.title }, ["Answer…", "Answer…", nil])

        let button = try XCTUnwrap(lines[0].answerButton)
        XCTAssertTrue(button.refusesFirstResponder)
        let onButton = button.convert(NSPoint(x: button.bounds.midX, y: button.bounds.midY), to: lines[0].superview)
        XCTAssertTrue(lines[0].hitTest(onButton)?.isDescendant(of: button) == true, "the button takes its own clicks")
        let beside = lines[0].convert(NSPoint(x: 6, y: lines[0].bounds.midY), to: lines[0].superview)
        XCTAssertTrue(lines[0].hitTest(beside) === lines[0], "the rest of the line is still one target")

        XCTAssertTrue(lines[0].isAccessibilityElement(), "the line is said as one")
        XCTAssertEqual(lines[0].accessibilityRole(), .button)
        XCTAssertFalse(lines[0].titleLabel.isAccessibilityElement())
        XCTAssertFalse(lines[0].detailLabel.isAccessibilityElement())
        let children = (lines[0].accessibilityChildren() ?? []).compactMap { $0 as? NSAccessibilityProtocol }
        XCTAssertEqual(children.map { $0.accessibilityRole() }, [.button, .button], "answer and context remain accessible")
        XCTAssertEqual(children.first?.accessibilityLabel(), "Answer api — personal")
        XCTAssertEqual(lines[1].accessibilityChildren()?.count, 2)
        XCTAssertEqual(button.accessibilityLabel(), "Answer api — personal")

        button.performClick(nil)
        XCTAssertEqual(app.answers, [.prompt(runtimeSessionID: F.runtimeID(2))])
        XCTAssertEqual(workspace.content, .terminal(runtimeSessionID: F.runtimeID(1)), "the pane stays where it is")
        XCTAssertTrue(workspace.window.firstResponder === terminal, "and the terminal keeps the keyboard")
        XCTAssertEqual(app.made, [F.runtimeID(1)], "nothing is attached to answer")

        lines[0].press()
        XCTAssertEqual(workspace.content, .terminal(runtimeSessionID: F.runtimeID(2)), "a click on the line still goes there")
        XCTAssertEqual(app.answers.count, 1)
    }

    func testAWaitingRunIsAnsweredFromItsSessionsRow() throws {
        var snapshot = F.snapshot(sessions)
        var run = CompanionASLWaiting()
        run.runID = "run-2"
        run.planDir = "/plans/api"
        run.runtimeSessionID = F.runtimeID(2)
        snapshot.asl.waiting = [run]
        app.store.apply(snapshot: snapshot)
        workspace.setInspectorCollapsed(false)

        let lines = workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
        try XCTUnwrap(lines.first { $0.row.key == .embedded(F.runtimeID(2)) }?.answerButton).performClick(nil)
        XCTAssertEqual(app.answers, [.asl(ASLAnswerTarget(runID: "run-2", planDir: "/plans/api"))])
        XCTAssertNotNil(lines.first { $0.row.key == .embedded(F.runtimeID(4)) }?.answerButton)
    }

    func testTheSessionTabFollowsThePaneAndItsButtonsAskTheApp() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorTab(.session)
        XCTAssertEqual(app.inspectorChanges.map(\.tab), [.session])
        XCTAssertNil(workspace.inspector.model.inspection, "the Dashboard is no session")
        XCTAssertEqual((workspace.inspector.lines.first as? NSTextField)?.stringValue, WorkspaceInspectorView.noSession)
        XCTAssertEqual(workspace.inspector.actionButtons, [])

        workspace.select(.embedded(F.runtimeID(2)))
        XCTAssertEqual(workspace.inspector.model.inspection?.title, "api — personal")
        var buttons = workspace.inspector.actionButtons
        XCTAssertEqual(buttons.map(\.title), ["Name…", "Color…", "Icon…", "Mute", "Clear markers", "Mark active", "Changes…"])
        XCTAssertTrue(buttons.allSatisfy(\.isEnabled))
        buttons[3].performClick(nil)
        buttons[0].performClick(nil)
        XCTAssertEqual(app.inspectorActions, [.mute, .name])

        // A terminal beside a session is about that session.
        workspace.openTerminalBesideSession()
        XCTAssertEqual(workspace.inspector.model.inspection?.title, "api — personal")

        workspace.select(.embedded(F.runtimeID(4)))
        buttons = workspace.inspector.actionButtons
        XCTAssertEqual(buttons.map(\.isEnabled), [true, true, true, true, true, true, true])
    }

    func testAnIdentifierIsCopiedByAClickOnItsLine() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorTab(.session)
        workspace.select(.embedded(F.runtimeID(1)))
        var copied: [String] = []
        workspace.inspector.onCopy = { copied.append($0) }
        let fields = workspace.inspector.lines.compactMap { $0 as? WorkspaceInspectorFieldView }
        try XCTUnwrap(fields.first { $0.field.label == "Profile" }).copyValue()
        XCTAssertEqual(copied, [], "only an identifier is copied")
        let runtime = try XCTUnwrap(fields.first { $0.field.label == "Runtime" })
        runtime.copyValue()
        XCTAssertEqual(copied, [F.runtimeID(1)])
        XCTAssertEqual(runtime.valueLabel.stringValue, WorkspaceInspectorFieldView.copied)
    }

    func testAnIdentifierIsAButtonVoiceOverCanPress() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorTab(.session)
        workspace.select(.embedded(F.runtimeID(1)))
        var copied: [String] = []
        workspace.inspector.onCopy = { copied.append($0) }
        let fields = workspace.inspector.lines.compactMap { $0 as? WorkspaceInspectorFieldView }
        let profile = try XCTUnwrap(fields.first { $0.field.label == "Profile" })
        XCTAssertTrue(profile.isAccessibilityElement())
        XCTAssertEqual(profile.accessibilityRole(), .staticText)
        XCTAssertFalse(profile.accessibilityPerformPress(), "only an identifier is copied")
        let runtime = try XCTUnwrap(fields.first { $0.field.label == "Runtime" })
        XCTAssertTrue(runtime.isAccessibilityElement())
        XCTAssertEqual(runtime.accessibilityRole(), .button)
        XCTAssertEqual(runtime.accessibilityLabel(), "Runtime: \(F.runtimeID(1))")
        XCTAssertFalse(runtime.valueLabel.isAccessibilityElement(), "the line is said once")
        XCTAssertTrue(runtime.accessibilityPerformPress())
        XCTAssertEqual(copied, [F.runtimeID(1)])
        XCTAssertEqual(runtime.valueLabel.stringValue, WorkspaceInspectorFieldView.copied)
    }

    // MARK: Updating in place

    func testLinesAreTheSameLinesWhenOnlyWhatTheySayChanged() {
        typealias Line = WorkspaceInspectorLine
        let reason = WorkspaceInspection.Field(label: "Reason", value: "permission")
        let row = WorkspaceWaitingRow(key: .embedded(F.runtimeID(1)), title: "api", detail: "stopped · 1m", glyph: "", toolTip: "")
        let later = WorkspaceWaitingRow(key: row.key, title: row.title, detail: "stopped · 2m", glyph: "", toolTip: "")
        XCTAssertTrue(Line.sameLines(
            [.title("a", toolTip: "a"), .heading("Status"), .field(reason), .waiting(row), .actions(muted: false, embedded: true)],
            [.title("b", toolTip: "b"), .heading("Status"), .field(WorkspaceInspection.Field(label: "Reason", value: "Idle")),
             .waiting(later), .actions(muted: true, embedded: false)]
        ))
        XCTAssertFalse(Line.sameLines([.heading("Status")], [.heading("Git")]))
        XCTAssertFalse(Line.sameLines([.field(reason)], [.field(WorkspaceInspection.Field(label: "Since", value: "1m"))]))
        XCTAssertFalse(Line.sameLines([.waiting(row)], [.waiting(WorkspaceWaitingRow(
            key: .embedded(F.runtimeID(2)), title: "api", detail: "", glyph: "", toolTip: ""))]))
        var answerable = row
        answerable.answer = .prompt(runtimeSessionID: F.runtimeID(1))
        XCTAssertFalse(Line.sameLines([.waiting(row)], [.waiting(answerable)]), "an Answer… button comes or goes")
        XCTAssertFalse(Line.sameLines([.note("a")], [.note("a"), .note("b")]))
    }

    func testTheSessionTabSaysWhatIsWrongWithTheFeedWhenItHasNoSession() {
        var model = WorkspaceInspectorView.Model(tab: .session)
        XCTAssertEqual(model.lines, [.note(WorkspaceInspectorView.noSession)])
        model.feedNotice = "Daemon not running"
        XCTAssertEqual(model.lines, [.note("Daemon not running")])
        model.tab = .waiting
        XCTAssertEqual(model.lines, [.note("Daemon not running")])
    }

    func testTheSessionTabSaysTheFeedIsDownWhileThePaneIsOnASession() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorTab(.session)
        workspace.select(.embedded(F.runtimeID(1)))
        XCTAssertNotNil(workspace.inspector.model.inspection)
        app.store.apply(.disconnected(.notRunning, retryIn: 0.5))
        XCTAssertNil(workspace.inspector.model.inspection)
        XCTAssertEqual((workspace.inspector.lines.first as? NSTextField)?.stringValue, "Daemon not running")
    }

    func testHeldLinesAreDimmedButNotTheNoteSayingWhy() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorTab(.waiting)
        app.store.apply(.disconnected(.heartbeatLost, retryIn: 0.5))
        let model = workspace.inspector.model
        XCTAssertFalse(model.current)
        XCTAssertFalse(model.waiting.isEmpty, "the waiting rows are held")
        guard case .note = try XCTUnwrap(model.lines.first) else { return XCTFail("no note above the held lines") }
        XCTAssertEqual(workspace.inspector.alphaValue, 1, "the tabs are not dimmed")
        XCTAssertEqual(workspace.inspector.lines.map(\.alphaValue), [1] + Array(repeating: 0.5, count: workspace.inspector.lines.count - 1))
    }

    func testACopiedIdentifierStaysCopiedWhileTheSessionChanges() throws {
        var changed = sessions
        changed[1].reason = "permission"
        app.store.apply(snapshot: F.snapshot(changed))
        workspace.setInspectorTab(.session)
        workspace.select(.embedded(F.runtimeID(2)))
        workspace.inspector.onCopy = { _ in }
        let before = workspace.inspector.lines
        let fields = before.compactMap { $0 as? WorkspaceInspectorFieldView }
        let runtime = try XCTUnwrap(fields.first { $0.field.label == "Runtime" })
        runtime.copyValue()

        changed[1].reason = "done"
        app.store.apply(snapshot: F.snapshot(changed))
        let after = workspace.inspector.lines
        XCTAssertEqual(after.count, before.count)
        XCTAssertTrue(zip(before, after).allSatisfy { $0 === $1 }, "the same lines, updated where they are")
        XCTAssertEqual(runtime.valueLabel.stringValue, WorkspaceInspectorFieldView.copied)
        let reason = try XCTUnwrap(fields.first { $0.field.label == "Reason" })
        XCTAssertEqual(reason.valueLabel.stringValue, "Turn complete")

        // A line that comes or goes builds the lines again.
        changed[1].branch = "main"
        app.store.apply(snapshot: F.snapshot(changed))
        XCTAssertFalse(workspace.inspector.lines.first === before.first)
    }

    func testAHoveredWaitingLineKeepsItsTintWhileItsAgeChanges() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        workspace.setInspectorCollapsed(false)
        let line = try XCTUnwrap(workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }.first { $0.row.key == .embedded(F.runtimeID(2)) })
        line.isHovered = true
        var changed = sessions
        changed[1].reason = "permission"
        app.store.apply(snapshot: F.snapshot(changed))
        XCTAssertTrue(workspace.inspector.lines.contains { $0 === line })
        XCTAssertEqual(line.detailLabel.stringValue, "Needs permission · 5m")
        XCTAssertEqual(line.fillColor, WorkspaceWaitingRowView.hoveredFill)
        line.press()
        XCTAssertEqual(workspace.state.selection, .embedded(F.runtimeID(2)))
    }
}
