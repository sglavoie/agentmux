import AppKit
import SwiftUI
import ScreenCaptureKit
import Vision
import CoreImage
import XCTest
@testable import AgentMux

final class HeldPreviewRunner: ASLWorkRunner {
    var hold = false
    func run<T>(_ work: @escaping () -> T, then: @escaping (T) -> Void) { if !hold { then(work()) } }
}

final class PreviewASL: ASLService {
    var result = ASLResult(status: ASLStatus(available: true, mutationsEnabled: true), snapshot: ASLSnapshot(rows: []), meta: ASLSnapshotMeta())
    var failed = false
    func snapshot() -> Result<ASLResult, ASLRequestError> { failed ? .failure(.notRunning) : .success(result) }
    func question(planDir: String, questionID: String) -> Result<ASLQuestionBody, ASLRequestError> { .failure(.unsupported) }
    func act(_ params: ASLRequestParams) -> Result<ASLOperation, ASLRequestError> { XCTFail("Preview must not mutate a run"); return .failure(.unsupported) }
}

extension WorkspaceWorkflowPreviewTests {
    func testWaitingAndPaletteInBothAppearances() async throws {
        for dark in [false, true] {
            let inspector = WorkspaceInspectorView()
            let question = WorkspaceWaitingRow(key: .embedded("question"),
                title: "Platform services · pagination controller review", detail: "Question · 4m", glyph: "?", toolTip: "",
                answer: .prompt(runtimeSessionID: "question"), category: .question, contextVersion: "one")
            let completed = WorkspaceWaitingRow(key: .embedded("completed"),
                title: "Desktop · conversation history", detail: "Turn finished · 2m", glyph: "✓", toolTip: "", category: .completed)
            inspector.show(.init(waiting: [completed, question]))
            inspector.onContext = { _, done in done(.loaded(SecretText("Should the endpoint keep the existing cursor format?"))) }
            inspector.toggleContext(question)
            try await render(PreviewNativeView(view: inspector).padding(12), name: "waiting-action-\(dark ? "dark" : "light")",
                             width: 340, height: 560, dark: dark,
                             expected: ["Needs a decision", "Answer", "Should the endpoint"])
            var changed = question
            changed.contextVersion = "two"
            inspector.show(.init(waiting: [completed, changed]))

            let palette = WorkspaceSwitcherView()
            palette.show([
                .init(place: .command(.splitChanges), glyph: "◫", title: "Split with Checkout Changes", detail: "Review beside the current session"),
                .init(place: .command(.changes), glyph: "±", title: "Checkout Changes", detail: "Compare the selected checkout", unavailableReason: "Select a session with a checkout first"),
            ])
            palette.enter("> cc")
            palette.isHidden = false
            let view = HStack(alignment: .top, spacing: 16) {
                PreviewNativeView(view: inspector).frame(width: 300)
                VStack(alignment: .leading, spacing: 12) {
                    Text("Command palette").font(.title2)
                    PreviewNativeView(view: palette).frame(height: 140)
                    Text("Abbreviations highlight matching characters; unavailable actions explain what is missing.")
                        .font(.callout).foregroundStyle(.secondary)
                    Spacer()
                }
            }.padding(12)
            try await render(view, name: "waiting-palette-\(dark ? "dark" : "light")", width: 850, height: 560, dark: dark,
                             expected: ["Needs a decision", "Completed turns", "Update List", "Changed", "Split with Checkout Changes", "Select a session"])
        }
    }

    func testMinimumWindowStatesInBothAppearances() async throws {
        for state in ["populated", "empty", "loading", "failed", "initial-failure"] {
            for dark in [false, true] {
                let suffix = "\(state)-\(dark ? "dark" : "light")"
                let runner = HeldPreviewRunner()
                var available = true
                let amx = command { args in
                    if args[0] == "worktree" { return #"{"worktrees":[]}"# }
                    if args[1] == "show" {
                        return #"{"session":{"id":"one","harness":"claude"},"messages_total":1,"messages":[{"role":"assistant","text":"Pagination is complete. The endpoint tests passed.","timestamp":"2026-10-15T12:00:00Z"}]}"#
                    }
                    if args[1] == "changes" {
                        return state == "empty"
                            ? #"{"root":"/Projects/api","base":"1234567890abcdef","files":[],"truncated":false}"#
                            : #"{"root":"/Projects/platform-services-monorepo/packages/api","base":"1234567890abcdef","files":[{"path":"packages/api/src/activity/pagination_controller_test.go","added":41,"deleted":0,"binary":false,"untracked":false}],"patch":"@@ -10 +10,2 @@\n-old\n+pagination(cursor)\n+return page","truncated":false}"#
                    }
                    if args[1] == "activity" {
                        let events = state == "empty" ? "[]" : #"[{"id":"event-one","at":"2026-10-15T12:01:00Z","kind":"completed","title":"Platform services monorepo · activity endpoint pagination and history","detail":"Working → Turn finished","event":"Stop","harness":"claude","profile":"production-primary","session_id":"one","runtime_session_id":"runtime","run_id":"","trace_id":"trace"}]"#
                        return """
                        {"entries":\(events),"since":"2026-10-08T00:00:00Z","earliest_available":"2026-10-01T00:00:00Z","truncated":false,"corrupt_lines":0,"matched":1}
                        """
                    }
                    if args[0] == "plans" {
                        return #"{"plan_dir":"/plans/platform-services-monorepo/activity-pagination","plan_title":"Pagination","counts":{"complete":2,"pending":1},"sessions":[{"id":"3","status":"pending","path":"/plans/session-3.md"}],"runner_state":{"run_id":"run-one","paused":true,"reason":"verification-failed","run_started_at":"2026-10-15T12:00:00Z","run_finished_at":""},"verification":[],"verification_truncated":false}"#
                    }
                    return state == "empty" ? #"{"sessions":[]}"# : #"{"sessions":[{"id":"one","harness":"claude","title":"Platform services monorepo · activity endpoint pagination and history","project":"Platform services monorepo · activity endpoint pagination and history","profile":"production-primary","cwd":"/Projects/platform-services-monorepo/packages/api","snippet":"Added pagination. Tests pass."}]}"#
                }
                let getCommand: () -> AMXCommand? = { available ? amx : nil }
                let history = WorkspaceHistoryModel(command: getCommand, runner: runner)
                let changes = WorkspaceChangesModel(command: getCommand, runner: runner)
                let activity = WorkspaceActivityModel(command: getCommand, runner: runner, readStore: .init(load: { .init() }, save: { _ in }))
                let service = PreviewASL()
                if state != "empty" {
                    var row = ASLRow()
                    row.rowID = "one"; row.runID = "run-one"
                    row.planDir = "/plans/platform-services-monorepo/activity-pagination"
                    row.primaryState = "paused"; row.pauseReason = "verification-failed"
                    row.actions = [ASLMethod.runResume, ASLMethod.runAbort, ASLMethod.runStopAfterCurrent]
                    row.actionToken = "fixture-token"
                    service.result.snapshot = ASLSnapshot(rows: [row])
                }
                let runs = WorkspaceRunsModel(service: service, command: getCommand, runner: runner)
                let plan = WorkspaceRunPlanModel(command: getCommand, runner: runner)
                if state == "initial-failure" { available = false; service.failed = true }
                history.search(); changes.open(directory: "/Projects/api"); activity.refresh(); runs.refresh()
                if state == "loading" {
                    runner.hold = true
                    history.search(); changes.refresh(); activity.refresh(); runs.refresh()
                } else if state == "failed" {
                    available = false; service.failed = true
                    history.search(); changes.refresh(); activity.refresh(); runs.refresh()
                }
                let failed = state == "failed" || state == "initial-failure"
                let notice = failed ? ["Refresh failed", "Retry"] : state == "loading" ? ["Refreshing"] : []
                // Native disabled button text is deliberately faint; use retained
                // content for OCR in those states and assert authorization directly.
                if !notice.isEmpty { XCTAssertFalse(history.canAct) }
                let historyContent = state == "initial-failure" ? ["Search results could not be loaded"] : state == "empty" ? ["No conversations found"]
                    : state == "populated" ? ["Resume", "Fork"] : ["Pagination is complete"]
                try await render(WorkspaceHistoryView(model: history), name: "history-\(suffix)", width: 720, height: 450, dark: dark,
                                 expected: ["Search"] + notice + historyContent)
                try await render(WorkspaceChangesView(model: changes), name: "changes-\(suffix)", width: 720, height: 450, dark: dark,
                                 expected: ["Checkout Changes", "Compare"] + notice + (state == "initial-failure" ? ["Comparison could not be loaded"] : state == "empty" ? ["No changes"] : ["pagination_controller_test.go"]))
                try await render(WorkspaceActivityView(model: activity), name: "activity-\(suffix)", width: 760, height: 480, dark: dark,
                                 expected: ["Since you last looked", "Mark read"] + notice + (state == "initial-failure" ? ["Activity could not be loaded"] : state == "empty" ? ["All caught up"] : ["Supporting output"]))
                try await render(WorkspaceRunsView(model: runs, plan: plan), name: "runs-\(suffix)", width: 780, height: 500, dark: dark,
                                 expected: ["ASL Runs", "Run a Plan"] + notice + (state == "initial-failure" ? ["Runs could not be loaded"] : state == "empty" ? ["No active runs"] : state == "failed" ? ["Inspect Failed Check"] : ["Resume", "Abort"]))
            }
        }
    }
}

struct PreviewNativeView<T: NSView>: NSViewRepresentable {
    let view: T
    func makeNSView(context: Context) -> T { view }
    func updateNSView(_ nsView: T, context: Context) {}
}

extension WorkspaceWorkflowPreviewTests {
    func testPlanChoicesPreview() async throws {
        let amx = command { args in
            if args.first == "project" { return #"[{"title":"API","profile":"work","directory":"/Projects/api"}]"# }
            return #"[{"name":"work","harness":"claude"},{"name":"review-only","harness":"codex"}]"#
        }
        let model = WorkspaceRunPlanModel(command: { amx }, runner: PreviewRunner())
        model.plan = "/Plans/Improve session review"
        for dark in [false, true] {
            try await render(WorkspaceRunPlanView(model: model), name: "plan-choices-\(dark)", width: 720, height: 640, dark: dark,
                             expected: ["Project", "Supervisor", "Infer from plan workspace", "Use project default", "Launch in workspace", "Check Readiness"])
        }
    }
}
