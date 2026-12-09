import AppKit
import SwiftUI
import ScreenCaptureKit
import Vision
import CoreImage
import XCTest
@testable import AgentMux

extension WorkspaceWorkflowPreviewTests {
    func testChangedWordsAndCompactHeadersInBothAppearances() async throws {
        let amx = command { args in
            if args.first == "worktree" { return #"{"worktrees":[]}"# }
            return #"{"root":"/Projects/api","base":"HEAD","files":[{"path":"pagination.swift","added":2,"deleted":2,"binary":false,"untracked":false}],"patch":"diff --git a/pagination.swift b/pagination.swift\nindex 123..456 100644\n--- a/pagination.swift\n+++ b/pagination.swift\n@@ -1 +1 @@\n-let page = readEvents(limit: 20, archived: true)\n+let page = readEvents(limit: 50, archived: false)\n@@ -12 +12 @@\n-return page.previousCursor\n+return page.nextCursor\n","truncated":false}"#
        }
        let changes = WorkspaceChangesModel(command: { amx }, runner: PreviewRunner())
        changes.open(directory: "/Projects/api")
        changes.wrapDiffLines = true
        for dark in [false, true] {
            try await render(WorkspaceChangesView(model: changes), name: "finishing-diff-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["Hunk 1 of 2", "readEvents", "previousCursor", "nextCursor"])
            changes.layout.collapsed = true
            try await render(WorkspaceChangesView(model: changes), name: "usability-diff-collapsed-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["Hunk 1 of 2", "readEvents", "previousCursor", "nextCursor"])
            changes.layout.collapsed = false
        }
    }

    func testRefinedHistoryAndWrappedDiff() async throws {
        var total = 3
        let historyCommand = command { args in
            if args[1] == "show" {
                let messages = (0..<total).map { ["role": "assistant", "text": "Pagination reply \($0)"] }
                let object: [String: Any] = ["session": ["id": "one", "harness": "claude", "project": "API"],
                    "messages_total": total, "messages_start": 0, "messages": messages]
                return String(decoding: try! JSONSerialization.data(withJSONObject: object), as: UTF8.self)
            }
            return #"{"sessions":[{"id":"one","harness":"claude","project":"API","snippet":"Pagination review"}],"total":1}"#
        }
        let history = WorkspaceHistoryModel(command: { historyCommand }, runner: PreviewRunner())
        history.search()
        history.rememberVisibleMessage(1)
        total = 5
        history.refreshTranscript()
        XCTAssertEqual(history.newMessages, 2)
        try await render(WorkspaceHistoryView(model: history), name: "history-new-messages", width: 720, height: 450,
                         expected: ["2 new messages", "Pagination"])
        let emptyCommand = command { _ in #"{"results":[],"total":0,"hidden_automated":7,"match_terms":["needle"]}"# }
        let empty = WorkspaceHistoryModel(command: { emptyCommand }, runner: PreviewRunner())
        empty.query = "needle"; empty.scope = .project; empty.open(project: "API", conversation: nil)
        try await render(WorkspaceHistoryView(model: empty), name: "history-empty-scoped", width: 720, height: 450, dark: true,
                         expected: ["Clear Search", "Search All History", "7 automated matches"])
        let changesCommand = command { args in
            if args.first == "worktree" { return #"{"worktrees":[]}"# }
            return #"{"root":"/Projects/api","base":"abc","files":[{"path":"pagination.swift","added":2,"deleted":0,"binary":false,"untracked":false}],"patch":"@@ -0,0 +1,2 @@\n+let page = readEvents(after: cursor, limit: requestedLimit, includeArchived: false)\n+return page","truncated":false}"#
        }
        let changes = WorkspaceChangesModel(command: { changesCommand }, runner: PreviewRunner())
        changes.open(directory: "/Projects/api")
        changes.diffFontSize = 16; changes.wrapDiffLines = true
        try await render(WorkspaceChangesView(model: changes), name: "changes-wrapped-large", width: 720, height: 450, dark: true,
                         expected: ["requestedLimit", "includeArchived", "return page"])
    }
}


extension WorkspaceWorkflowPreviewTests {
    func testClarityHistoryRunsAndFeedbackCaptures() async throws {
        let amx = command { args in
            if args[0] == "plans" {
                return #"{"plan_dir":"/plans/api","plan_title":"API deployment review","counts":{"complete":8,"pending":2},"sessions":[{"id":"9","status":"pending","path":"/plans/api/session-9.md"}],"runner_state":{"run_id":"run-one","paused":true,"reason":"verification-failed","run_started_at":"2026-10-17T12:00:00Z","run_finished_at":""},"verification":[{"event":"verification_check_finished","at":"2026-10-17T12:04:59Z","session_id":"9","name":"Unit tests","status":"failed","returncode":1},{"event":"verification_finished","at":"2026-10-17T12:05:00Z","session_id":"9","passed":false,"check_count":3,"passed_count":2}],"verification_truncated":false}"#
            }
            if args[1] == "show" {
                return #"{"session":{"id":"one","harness":"claude","project":"API deployment review","cwd":"/Projects/api"},"messages_total":2,"messages_start":0,"messages":[{"role":"user","text":"Review the existing workflow."},{"role":"assistant","text":"Keep reading positions stable. Make each action clear and easy to reach.\n\n- Preserve selection.\n- Keep the answer controls visible."}]}"#
            }
            return #"{"sessions":[{"id":"one","harness":"claude","project":"API deployment review","profile":"production-primary","cwd":"/Projects/api","snippet":"Review the existing workflow."}]}"#
        }
        let history = WorkspaceHistoryModel(command: { amx }, runner: PreviewRunner())
        let preferences = WorkspaceReadingPreferences(); preferences.proseSize = 24
        history.search()
        let service = PreviewASL()
        var row = ASLRow()
        row.rowID = "one"; row.runID = "run-one"; row.planDir = "/plans/api"
        row.primaryState = "paused"; row.pauseReason = "verification-failed"; row.sessionID = "9"
        row.actions = [ASLMethod.runResume, ASLMethod.runAbort, ASLMethod.runStopAfterCurrent]
        row.actionToken = "fixture-only"
        service.result.snapshot = ASLSnapshot(rows: [row])
        let runs = WorkspaceRunsModel(service: service, command: { amx }, runner: PreviewRunner())
        let plan = WorkspaceRunPlanModel(command: { amx }, runner: PreviewRunner())
        runs.refresh()
        let feedback = WorkspaceFeedbackHistory()
        feedback.record(.init(target: "API · claude:deployment-review", message: "Resume outcome unconfirmed.", nextStep: "Inspect the original conversation before trying again."))
        feedback.record(.init(target: "/Projects/platform-services/worktrees/deployment-review", message: "Landing was refused because the checkout changed.", nextStep: "Refresh the original checkout and review its changes."))
        for dark in [false, true] {
            try await render(WorkspaceFeedbackHistoryView(history: feedback), name: "clarity-feedback-\(dark)", width: 420, height: 392, dark: dark,
                             expected: ["Action feedback", "Landing was refused", "Refresh", "Dismiss"])
            history.layout.collapsed = false
            try await render(WorkspaceHistoryView(preferences: preferences, model: history), name: "clarity-history-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["Resume", "Fork", "Keep reading positions stable"])
            history.layout.collapsed = true
            try await render(WorkspaceHistoryView(preferences: preferences, model: history), name: "clarity-history-collapsed-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["Resume", "Fork", "Keep reading positions stable"])
            try await render(WorkspaceRunsView(model: runs, plan: plan), name: "clarity-runs-\(dark)", width: 780, height: 500, dark: dark,
                             expected: ["8 of 10 sessions complete", "Unit tests: failed", "Verification failed", "Inspect Failed Check", "Incomplete", "Resume", "Abort", "Run details", "Recorded verification"])
            runs.inspectFailedCheck()
            runs.layout.collapsed = true
            try await render(WorkspaceRunsView(model: runs, plan: plan), name: "usability-inspected-check-\(dark)", width: 780, height: 500, dark: dark,
                             expected: ["Recorded outcomes only", "Unit tests: failed", "Session 9", "Open session"])
            runs.layout.collapsed = false
            runs.select(runs.selection)
            try await render(WorkspaceStatus(loading: true, retained: true, refreshedAt: Date().addingTimeInterval(-125),
                                            feedback: WorkspaceFeedback(target: "API deployment review", message: "Read failed. Previous content is still available."),
                                            recover: {}).padding(16).frame(maxHeight: .infinity, alignment: .top), name: "clarity-stale-\(dark)", width: 720, height: 160, dark: dark,
                             expected: ["Previous results", "2m", "Refresh"])
        }
    }
}

extension WorkspaceWorkflowPreviewTests {
    func testCodeBlocksKeepCopyBesideCodeAndPreferencesInReaderToolbar() async throws {
        let preferences = WorkspaceReadingPreferences()
        preferences.wrapLines = true
        let text = "## Validate a page\n```swift\nlet page = readEvents(limit: 50)\n```\nThen check the response.\n```sh\ncurl -s localhost:8080/events\n```\nRecord the result.\n```json\n{\"count\": 50, \"next_cursor\": \"next-page\"}\n```"
        for dark in [false, true] {
            try await render(VStack(alignment: .leading, spacing: 8) {
                HStack { Text("Conversation History").font(.headline); Spacer(); WorkspaceReadingMenu(preferences: preferences) }
                ScrollView { WorkspaceTranscriptText(text: text, terms: [], preferences: preferences).padding(8) }
            }.padding(12), name: "usability-code-\(dark)", width: 720, height: 450, dark: dark,
                expected: ["Validate a page", "Copy code", "readEvents", "Record the result", "next_cursor"], exactCopiedCode: ["next_cursor"])
        }
    }
}


extension WorkspaceWorkflowPreviewTests {
    func testEventLocationAndIndependentReadDetails() async throws {
        let amx = command { args in
            if args[1] == "show" {
                return #"{"session":{"id":"one","harness":"claude","project":"API event review"},"messages_total":400,"messages_start":10,"focus_message":12,"messages":[{"role":"user","text":"Earlier question"},{"role":"assistant","text":"Earlier response"},{"role":"assistant","text":"At the selected event: deployment checks failed. Inspect the unit tests before resuming.","timestamp":"2026-10-17T12:00:00Z"},{"role":"user","text":"Later discussion"}]}"#
            }
            return #"{"sessions":[{"id":"one","harness":"claude","project":"API event review","cwd":"/Projects/api"}]}"#
        }
        let history = WorkspaceHistoryModel(command: { amx }, runner: PreviewRunner())
        let reads: [WorkspaceReadObservation] = [
            .init(title: "Search", retained: true, refreshedAt: Date(timeIntervalSince1970: 1792238400),
                  feedback: .init(target: "Search", message: "Archive read failed.", nextStep: "Check the source and refresh."), retry: {}),
            .init(title: "Transcript", refreshedAt: Date(timeIntervalSince1970: 1792238460), retry: {})
        ]
        for dark in [false, true] {
            history.open(project: "API", conversation: ConversationIdentity(encoded: "claude:one"), eventTime: "2026-10-17T12:00:00Z")
            try await render(WorkspaceHistoryView(model: history), name: "event-location-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["At the selected event", "Resume", "Updated"])
            try await render(WorkspaceReadDetails(reads: reads), name: "read-details-\(dark)", width: 380, height: 332, dark: dark,
                             expected: ["Search", "Transcript", "Previous results", "Archive read failed", "Refresh transcript"])
        }
    }
}
