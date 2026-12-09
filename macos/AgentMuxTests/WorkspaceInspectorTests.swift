import AppKit
import XCTest
@testable import AgentMux

/// The workspace's right sidebar: what it lists as data.
@MainActor
final class WorkspaceInspectorTests: WorkspaceInspectorTestCase {
    // MARK: Data

    func testStateWordsAgreeAcrossSessionSurfaces() {
        let states = ["": "Idle", "bolt": "Working", "stop": "Turn complete",
                      "key": "Needs permission", "question": "Waiting for your answer",
                      "subagent": "Running a subagent", "compact": "Compacting",
                      "warning": "Warning", "error": "Error", "future_state": "Future state"]
        for (icon, word) in states {
            var session = F.tmux(1, project: "api", icon: icon, attention: true)
            XCTAssertEqual(WorkspaceInspector.word(for: icon), word)
            let row = WorkspaceSidebar.row(session, now: now, glyphs: .fallback)
            XCTAssertTrue(row.detail.hasPrefix(word), row.detail)
            let context = WorkspaceSessionContext(key: row.key, row: row, session: session,
                                                 content: .empty, current: true)
            XCTAssertEqual(context.status, word)
            let inspection = WorkspaceInspector.inspection(session, now: now)
            XCTAssertEqual(inspection.sections.first?.fields.first?.value, word)
            XCTAssertTrue(WorkspaceInspector.waiting([session], now: now)[0].detail.hasPrefix(word))
            if !icon.isEmpty {
                session.reason = icon
                XCTAssertTrue(WorkspaceInspector.waiting([session], now: now)[0].detail.hasPrefix(word),
                              "Reason-based states must use the same words as icon-based states")
            }
        }
    }

    func testWaitingCardsFollowSessionColorsWithoutReplacingTheirContext() throws {
        var live = sessions
        let key = AttentionCycler.Key.embedded(F.runtimeID(2))
        live[1].tabColor = "#e2d36b"
        app.store.apply(snapshot: F.snapshot(live))
        workspace.setInspectorCollapsed(false)
        func card() throws -> WorkspaceWaitingRowView {
            try XCTUnwrap(workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }.first { $0.row.key == key })
        }
        let original = try card()
        let context = original.row
        XCTAssertEqual(original.row.tabColor, workspace.state.row(key)?.tabColor)
        XCTAssertNotNil(original.row.tabColor)
        for color in ["#90b4e8", "", "invalid"] {
            live[1].tabColor = color
            app.store.apply(snapshot: F.snapshot(live))
            let updated = try card()
            XCTAssertTrue(updated === original, "color updates reuse the card")
            XCTAssertTrue(updated.row.sameContext(as: context), "color updates do not invalidate context")
            XCTAssertEqual(updated.row.tabColor, WorkspaceTabColor(hex: color))
            XCTAssertEqual(updated.row.tabColor, workspace.state.row(key)?.tabColor)
        }
    }

    func testInspectorTitlesMatchTheSessionListProjectColors() throws {
        var live = sessions + [F.tmux(5, project: "", icon: "question", attention: true)]
        live[1].name = "Fix authentication"
        app.store.apply(snapshot: F.snapshot(live))
        workspace.setInspectorCollapsed(false)

        func sessionTitle(_ key: AttentionCycler.Key) throws -> WorkspaceSidebarLabel {
            let index = try XCTUnwrap(workspace.items.firstIndex {
                if case let .row(row) = $0 { return row.key == key }
                return false
            })
            let cell = try XCTUnwrap(workspace.sidebar.view(atColumn: 0, row: index, makeIfNecessary: true) as? WorkspaceRowCellView)
            return cell.nameLabel.isHidden ? cell.titleLabel : cell.nameLabel
        }

        let api = try XCTUnwrap(sessionTitle(.embedded(F.runtimeID(2))).chip)
        let web = try XCTUnwrap(sessionTitle(.embedded(F.runtimeID(4))).chip)
        XCTAssertNotEqual(api, web)
        let cards = workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
        XCTAssertEqual(cards.count, 3)
        for card in cards {
            let leftTitle = try sessionTitle(card.row.key)
            XCTAssertEqual(card.titleLabel.chip, leftTitle.chip)
            XCTAssertEqual(card.titleLabel.textColor, leftTitle.textColor)
        }

        workspace.setInspectorTab(.session)
        for id in [2, 4, 5, 2] {
            let key = AttentionCycler.Key.embedded(F.runtimeID(id))
            workspace.select(key)
            let line = try XCTUnwrap(workspace.inspector.lines.first)
            let title = try XCTUnwrap(line.subviews.first as? WorkspaceSidebarLabel)
            let leftTitle = try sessionTitle(key)
            XCTAssertEqual(title.chip, leftTitle.chip)
            XCTAssertEqual(title.textColor, leftTitle.textColor)
            workspace.window.contentView?.layoutSubtreeIfNeeded()
            XCTAssertGreaterThan(title.frame.width, 0)
            XCTAssertLessThan(title.frame.width, line.bounds.width, "short titles should have a snug background")
        }
    }

    func testWaitingAndInspectionFollowTheSelectedGroupsSession() {
        loadGroupedSessions()
        let inspector = workspace.inspector
        XCTAssertEqual(inspector.allGroupsButton.state, .off)
        XCTAssertEqual(inspector.model.waiting.count, 2)
        workspace.select(.embedded(F.runtimeID(2)))
        workspace.selectGroup("work")
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(4))])
        XCTAssertEqual(inspector.tabs.label(forSegment: 0), "Waiting 1")
        XCTAssertEqual(inspector.model.inspection?.key, .embedded(F.runtimeID(4)))

        app.store.apply(snapshot: F.snapshot(sessions))
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(4))])
        workspace.selectGroup("empty")
        XCTAssertTrue(inspector.visibleWaiting.isEmpty)
        XCTAssertFalse(inspector.nextButton.isEnabled)
        XCTAssertEqual(inspector.nextButton.title, "Next waiting")
        XCTAssertEqual(inspector.tabs.label(forSegment: 0), "Waiting")
        workspace.selectGroup(nil)
        XCTAssertEqual(inspector.visibleWaiting.count, 2)
        XCTAssertEqual(inspector.nextButton.title, "Next waiting · 2 remaining")
        XCTAssertEqual(inspector.model.inspection?.key, .embedded(F.runtimeID(2)))
    }

    func testAllGroupsToggleRevealsHiddenWaitingSessionAndResetsSidebarScope() throws {
        loadGroupedSessions()
        workspace.selectGroup("work")
        let inspector = workspace.inspector
        inspector.allGroupsButton.performClick(nil)
        XCTAssertTrue(workspace.showsAllWaitingGroups)
        XCTAssertEqual(workspace.selectedGroup, "work", "the toggle alone does not change the sidebar")
        XCTAssertEqual(inspector.visibleWaiting.count, 2)
        XCTAssertEqual(inspector.tabs.label(forSegment: 0), "Waiting 2")

        let hidden = try XCTUnwrap(inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
            .first { $0.row.key == .embedded(F.runtimeID(2)) })
        hidden.press()
        XCTAssertNil(workspace.selectedGroup)
        XCTAssertEqual(workspace.groupFilter.pills.first?.state, .on)
        XCTAssertEqual(workspace.state.selection, .embedded(F.runtimeID(2)))
        XCTAssertEqual(workspace.content, .terminal(runtimeSessionID: F.runtimeID(2)))
        let selected = try XCTUnwrap(workspace.state.row(.embedded(F.runtimeID(2))))
        XCTAssertEqual(workspace.sidebar.selectedRow, workspace.items.firstIndex(of: .row(selected)))

        workspace.selectGroup("work")
        inspector.allGroupsButton.performClick(nil)
        XCTAssertFalse(workspace.showsAllWaitingGroups)
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(4))])
        inspector.nextWaiting()
        XCTAssertEqual(workspace.selectedGroup, "work", "selecting an in-scope session preserves the filter")
        XCTAssertEqual(workspace.state.selection, .embedded(F.runtimeID(4)))
    }

    func testGroupScopeChangesImmediatelyDiscardHiddenContextAndHeldRows() throws {
        loadGroupedSessions()
        let inspector = workspace.inspector
        let hidden = try XCTUnwrap(inspector.model.waiting.first { $0.key == .embedded(F.runtimeID(2)) })
        inspector.toggleContext(hidden)
        workspace.selectGroup("work")
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(4))])
        XCTAssertTrue(inspector.updatesButton.isHidden)

        inspector.allGroupsButton.performClick(nil)
        inspector.toggleContext(hidden)
        inspector.allGroupsButton.performClick(nil)
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(4))])
        XCTAssertTrue(inspector.updatesButton.isHidden)
    }

    func testNextWaitingAcrossAllGroupsRespectsCategoryAndRevealsHiddenSession() {
        loadGroupedSessions()
        workspace.selectGroup("work")
        let inspector = workspace.inspector
        inspector.setWaitingFilter(.completed, oldestFirst: true)
        XCTAssertTrue(inspector.visibleWaiting.isEmpty)
        inspector.allGroupsButton.performClick(nil)
        XCTAssertEqual(inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(2))])
        inspector.nextButton.performClick(nil)
        XCTAssertNil(workspace.selectedGroup)
        XCTAssertEqual(workspace.state.selection, .embedded(F.runtimeID(2)))
        XCTAssertTrue(app.answers.isEmpty)
    }

    func testRevealingSessionFlashesItsWaitingRowAndKeepsTerminalFocus() throws {
        loadGroupedSessions()
        let key = AttentionCycler.Key.embedded(F.runtimeID(4))
        workspace.activate(try XCTUnwrap(workspace.state.row(key)))
        let terminal = try XCTUnwrap(workspace.terminalView(for: F.runtimeID(4)))
        workspace.window.makeFirstResponder(terminal)

        // Next Waiting Session and Cmd+J use this same reveal path.
        XCTAssertTrue(workspace.revealInSidebar())
        let rows = workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }
        XCTAssertEqual(rows.filter(\.isFlashing).map { $0.row.key }, [key])
        XCTAssertTrue(workspace.window.firstResponder === terminal)
        let row = try XCTUnwrap(rows.first { $0.row.key == key })
        let flash = try XCTUnwrap(row.contentView?.subviews.first { $0 is WorkspaceRowFlashView })
        XCTAssertNil(flash.hitTest(.zero), "the pulse must not intercept the row's buttons")
        XCTAssertNil(flash.layer?.animation(forKey: WorkspaceRowView.flashKey))
        XCTAssertEqual(flash.layer?.opacity, 1)
    }

    func testRevealingSessionRespectsHiddenInspectorTabAndWaitingFilter() throws {
        loadGroupedSessions()
        let key = AttentionCycler.Key.embedded(F.runtimeID(4))
        workspace.activate(try XCTUnwrap(workspace.state.row(key)))
        workspace.setInspectorCollapsed(true)
        XCTAssertTrue(workspace.revealInSidebar())
        XCTAssertTrue(workspace.isInspectorCollapsed)
        XCTAssertFalse(workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }.contains(where: \.isFlashing))

        workspace.setInspectorCollapsed(false)
        workspace.setInspectorTab(.session)
        XCTAssertTrue(workspace.revealInSidebar())
        XCTAssertEqual(workspace.inspector.model.tab, .session)

        workspace.setInspectorTab(.waiting)
        workspace.inspector.setWaitingFilter(.completed, oldestFirst: true)
        XCTAssertTrue(workspace.revealInSidebar())
        XCTAssertEqual(workspace.inspector.visibleWaiting.map(\.key), [.embedded(F.runtimeID(2))])
        XCTAssertFalse(workspace.inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }.contains(where: \.isFlashing))
    }

    func testRecapTracksOnlyTheVisibleSessionAndWaitsForItsWorkingTurn() {
        var session = F.tmux(1, project: "api", icon: "bolt", conversation: "one")
        app.store.apply(snapshot: F.snapshot([session]))
        workspace.select(.embedded(F.runtimeID(1)))
        workspace.setInspectorTab(.session)
        XCTAssertNil(workspace.inspector.recap.conversation, "a hidden inspector does not start recaps")
        workspace.setInspectorCollapsed(false)
        XCTAssertEqual(workspace.inspector.recap.conversation?.encoded, "claude:one")
        XCTAssertFalse(workspace.inspector.recap.canGenerate)
        session.iconState = "stop"; session.presentationChangedAtMS = 500_000
        app.store.apply(snapshot: F.snapshot([session]))
        XCTAssertTrue(workspace.inspector.recap.canGenerate)
        session.conversation = .init(harness: "claude", sessionID: "two")
        app.store.apply(snapshot: F.snapshot([session]))
        XCTAssertEqual(workspace.inspector.recap.conversation?.encoded, "claude:two")
        workspace.setInspectorTab(.waiting)
        XCTAssertNil(workspace.inspector.recap.conversation)
        workspace.setInspectorTab(.session)
        workspace.setInspectorCollapsed(true)
        XCTAssertNil(workspace.inspector.recap.conversation)
    }

    func testWaitingStateSymbolUpdatesWithoutAddingGlyphToTitle() throws {
        let rows = WorkspaceInspector.waiting(sessions, now: now, glyphs: .fallback)
        let view = WorkspaceWaitingRowView(try XCTUnwrap(rows.first))
        XCTAssertEqual(view.stateImage.accessibilityLabel(), "Needs permission")
        XCTAssertEqual(view.stateImage.contentTintColor, .systemOrange)
        XCTAssertNotNil(view.stateImage.image)
        view.update(try XCTUnwrap(rows.last))
        XCTAssertEqual(view.titleLabel.stringValue, "api — personal")
        XCTAssertEqual(view.stateImage.accessibilityLabel(), "Turn complete")
        XCTAssertEqual(view.stateImage.contentTintColor, WorkspaceStateSymbol.completedColor)
        XCTAssertTrue(view.accessibilityLabel()?.contains("Turn complete") == true)
    }

    func testWaitingListsTheSessionsThatWaitInSidebarOrder() {
        // The permission request waits under Waiting, above the turn that
        // completed under Done, though it has waited the least.
        var listed = sessions
        listed[2].presentationChangedAtMS = 540_000
        let waiting = WorkspaceInspector.waiting(listed, now: now, glyphs: .fallback)
        XCTAssertEqual(waiting.map(\.title), ["web — work", "api — personal"], "not the one that waited longest first")
        XCTAssertEqual(waiting.map(\.detail), ["Needs permission · 1m", "Turn complete · 5m"])
        XCTAssertEqual(waiting.map { WorkspaceStateSymbol.name(for: $0.iconState) }, ["key.fill", "checkmark.circle.fill"])
        XCTAssertEqual(waiting.map(\.key), [
            .embedded(F.runtimeID(4)), .embedded(F.runtimeID(2)),
        ])
    }

    func testAWaitingSessionSaysItsReasonAndGoesByItsName() {
        var session = sessions[1]
        session.reason = "permission"
        session.name = "migrations"
        session.harnessIcon = "🦊"
        let waiting = WorkspaceInspector.waiting([session], now: now, glyphs: .fallback)
        XCTAssertEqual(waiting.map(\.title), ["migrations"])
        XCTAssertEqual(waiting.map(\.detail), ["api · claude · personal · Needs permission · 5m"])
        XCTAssertTrue(waiting[0].toolTip.contains("claude"), "full harness metadata remains available")
        XCTAssertTrue(waiting[0].toolTip.hasPrefix("api — personal"), "the name does not hide where the session is")
    }

    func testAWaitingSessionIsAnsweredThroughItsRunElseItsPromptElseNotFromHere() {
        var looping = F.tmux(3, project: "loop", icon: "question", attention: true)
        looping.aslRunID = "run-3"
        let waiting = [
            F.tmux(1, project: "api", icon: "key", attention: true),
            F.tmux(2, project: "docs", icon: "stop", attention: true),
            looping,
            F.tmux(4, project: "web", icon: "key", attention: true),
            F.tmux(5, project: "zed", icon: "question", attention: true),
            F.tmux(6, project: "ops", icon: "error", attention: true),
        ]
        var tmuxRun = CompanionASLWaiting()
        tmuxRun.runID = "run-3"
        tmuxRun.planDir = "/plans/loop"
        var otherRun = CompanionASLWaiting()
        otherRun.runID = "run-5"
        otherRun.planDir = "/plans/zed"
        otherRun.runtimeSessionID = F.runtimeID(5)

        let rows = WorkspaceInspector.waiting(waiting, asl: [tmuxRun, otherRun], now: now, glyphs: .fallback)
        let answers = Dictionary(uniqueKeysWithValues: rows.map { ($0.title.components(separatedBy: " — ")[0], $0.answer) })
        XCTAssertEqual(answers["api"], .some(.prompt(runtimeSessionID: F.runtimeID(1))), "a prompt in a session the workspace embeds")
        XCTAssertEqual(answers["docs"], .some(nil), "a stopped agent asks nothing")
        XCTAssertEqual(answers["ops"], .some(nil))
        XCTAssertEqual(answers["loop"], .some(.asl(ASLAnswerTarget(runID: "run-3", planDir: "/plans/loop"))),
                       "a supervisor question is the run's mailbox to answer, never the pane's")
        XCTAssertEqual(answers["web"], .some(.prompt(runtimeSessionID: F.runtimeID(4))))
		XCTAssertEqual(answers["zed"], .some(.asl(ASLAnswerTarget(runID: "run-5", planDir: "/plans/zed"))))
        XCTAssertEqual(WorkspaceInspector.waiting(waiting, now: now, glyphs: .fallback).compactMap(\.answer),
                       [.prompt(runtimeSessionID: F.runtimeID(1)), .prompt(runtimeSessionID: F.runtimeID(3)),
                        .prompt(runtimeSessionID: F.runtimeID(4)), .prompt(runtimeSessionID: F.runtimeID(5))],
                       "with no waiting run known, only prompts are offered")
    }

    func testInboxFiltersAndOldestOrderDoNotChangeSidebarOrder() {
        var listed = sessions
        listed[2].presentationChangedAtMS = 540_000
        let rows = WorkspaceInspector.waiting(listed, now: now, glyphs: .fallback)
        XCTAssertEqual(rows.map(\.category), [.permission, .completed])
        XCTAssertEqual(WorkspaceWaitingFilter.all.apply(rows, oldestFirst: true).map(\.key), [rows[0].key, rows[1].key],
                       "a permission still leads a completion")
        XCTAssertEqual(WorkspaceWaitingFilter.permission.apply(rows, oldestFirst: false), [rows[0]])
        XCTAssertEqual(WorkspaceWaitingFilter.completed.apply(rows, oldestFirst: false), [rows[1]])
        app.store.apply(snapshot: F.snapshot(listed))
        let before = workspace.state.rows
        workspace.inspector.setWaitingFilter(.permission, oldestFirst: true)
        XCTAssertEqual(workspace.inspector.visibleWaiting.count, 1)
        XCTAssertEqual(workspace.state.rows, before)
    }

    func testLateContextIsDiscardedWhenThePromptChangesOrFeedIsLost() throws {
        app.store.apply(snapshot: F.snapshot(sessions))
        let inspector = workspace.inspector
        var finish: ((WorkspaceWaitingContext.Result) -> Void)?
        inspector.onContext = { _, completion in finish = completion }
        inspector.toggleContext(try XCTUnwrap(inspector.model.waiting.first))
        XCTAssertEqual(inspector.lines.compactMap { $0 as? WorkspaceWaitingRowView }.first { $0.row.key == inspector.model.waiting.first?.key }?.contextStatus.stringValue, "Loading context…")
        var changed = sessions
        changed[2].iconState = "question"
        app.store.apply(snapshot: F.snapshot(changed))
        finish?(.loaded(SecretText("old prompt")))
        XCTAssertFalse(inspector.lines.compactMap { ($0 as? WorkspaceWaitingRowView)?.contextLabel.stringValue }.contains("old prompt"))
        inspector.toggleContext(try XCTUnwrap(inspector.model.waiting.first))
        var stale = inspector.model
        stale.current = false
        stale.feedNotice = "Reconnecting…"
        inspector.show(stale)
        finish?(.loaded(SecretText("late response")))
        XCTAssertFalse(inspector.lines.compactMap { ($0 as? WorkspaceWaitingRowView)?.contextLabel.stringValue }.contains("late response"))
    }

    func testAnotherQuestionOnTheSameRunInvalidatesContext() {
        var session = F.tmux(1, project: "api", icon: "question", attention: true)
        session.aslRunID = "run-one"
        var run = CompanionASLWaiting()
        run.runID = "run-one"
        run.planDir = "/plans/api"
        run.latestQuestionID = "q-one"
        run.unanswered = 1
        let first = WorkspaceInspector.waiting([session], asl: [run], now: now)[0]
        run.latestQuestionID = "q-two"
        let second = WorkspaceInspector.waiting([session], asl: [run], now: now)[0]
        XCTAssertEqual(first.answer, second.answer)
        XCTAssertFalse(first.sameContext(as: second))
    }

    func testNextWaitingUsesTheFilteredOrderWithoutSendingAnAnswer() {
        app.store.apply(snapshot: F.snapshot(sessions))
        let inspector = workspace.inspector
        inspector.setWaitingFilter(.all, oldestFirst: true)
        var visited: [AttentionCycler.Key] = []
        inspector.onWaiting = { visited.append($0) }
        inspector.onAnswer = { _ in XCTFail("Navigation must not answer a question") }
        inspector.nextWaiting()
        inspector.nextWaiting()
        inspector.nextWaiting()
        let order = inspector.visibleWaiting.map(\.key)
        XCTAssertEqual(visited, [order[0], order[1], order[0]])
    }

    func testAnInspectionLeavesOutWhatIsNotKnown() {
        let idle = WorkspaceInspector.inspection(sessions[0], now: now, glyphs: .fallback)
        XCTAssertEqual(idle.title, "api — work")
        XCTAssertTrue(idle.embedded)
        XCTAssertEqual(idle.sections.map(\.title), ["Status", "Identity"], "a session with no branch has no Git section")
        XCTAssertEqual(idle.sections[0].fields, [.init(label: "State", value: "Idle"), .init(label: "Evidence", value: "Nothing has reported it yet")])
        XCTAssertEqual(idle.sections[1].fields, [
            .init(label: "Project", value: "api"),
            .init(label: "Profile", value: "work"),
            .init(label: "Harness", value: "claude"),
            .init(label: "Runtime", value: F.runtimeID(1), copies: true),
            .init(label: "Terminal", value: "tmux %1"),
        ])
    }

    func testAnInspectionSaysEverythingTheSnapshotCarries() {
        var session = sessions[1]
        session.iconState = "bolt"
        session.reason = "tool"
        session.busySinceAt = 480
        session.lastEventAt = 590
        session.muted = true
        session.looping = true
        session.branch = "main"
        session.dirty = true
        session.aslRunID = "run-7"
        session.conversation = ConversationIdentity(harness: "claude", sessionID: "c-1")
        let inspection = WorkspaceInspector.inspection(session, now: now, glyphs: .fallback)
        XCTAssertTrue(inspection.muted)
        XCTAssertEqual(inspection.sections[0].fields, [
            .init(label: "State", value: "Working"),
            .init(label: "Reason", value: "Tool"),
            .init(label: "Evidence", value: "Nothing has reported it yet"),
            .init(label: "Since", value: "5m"),
            .init(label: "Working for", value: "2m"),
            .init(label: "Last event", value: "now"),
            .init(label: "Flags", value: "waiting on you, unseen, muted, looping"),
        ])
        XCTAssertTrue(inspection.sections[1].fields.contains(.init(label: "Conversation", value: "c-1", copies: true)))
        XCTAssertTrue(inspection.sections[1].fields.contains(.init(label: "ASL run", value: "run-7", copies: true)))
        XCTAssertEqual(inspection.sections[2], .init(title: "Git", fields: [
            .init(label: "Branch", value: "main", copies: true),
            .init(label: "Changes", value: "uncommitted"),
        ]))

        let other = WorkspaceInspector.inspection(sessions[2], now: now, glyphs: .fallback)
        XCTAssertTrue(other.embedded)
        XCTAssertTrue(other.sections[1].fields.contains(.init(label: "Terminal", value: "tmux %4")))
    }

    func testTheInspectorAndItsTabAreKeptInDefaults() throws {
        let suite = "amx.tests.inspector.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }

        XCTAssertFalse(WorkspaceRestoration.load(from: defaults).inspectorShown, "hidden until it is asked for")
        XCTAssertEqual(WorkspaceRestoration.load(from: defaults).inspectorTab, .waiting)
        WorkspaceRestoration.saveInspector(shown: true, tab: .session, to: defaults)
        XCTAssertTrue(WorkspaceRestoration.load(from: defaults).inspectorShown)
        XCTAssertEqual(WorkspaceRestoration.load(from: defaults).inspectorTab, .session)
        defaults.set("garbage", forKey: WorkspaceRestoration.inspectorTabKey)
        XCTAssertEqual(WorkspaceRestoration.load(from: defaults).inspectorTab, .waiting)
    }
}
