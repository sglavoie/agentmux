import AppKit
import SwiftUI
import ScreenCaptureKit
import Vision
import CoreImage
import XCTest
@testable import AgentMux

struct PreviewRunner: ASLWorkRunner {
    func run<T>(_ work: @escaping () -> T, then: @escaping (T) -> Void) { then(work()) }
}

@MainActor
final class WorkspaceWorkflowPreviewTests: XCTestCase {
    func testStateSymbolsAcrossAppearances() async throws {
        let states = ["bolt", "stop", "key", "question", "warning", "error", "subagent", "compact"]
        for dark in [false, true] {
            try await render(VStack(alignment: .leading, spacing: 12) {
                ForEach(states, id: \.self) { state in
                    HStack {
                        WorkspaceStateSymbolView(state: state)
                        Text(WorkspaceInspector.word(for: state))
                    }
                }
            }.padding(20).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading), name: "workspace-state-symbols-\(dark)", width: 300, height: 360, dark: dark,
                expected: ["Turn complete", "Needs permission", "Waiting for your answer"])
        }
    }

    func testWelcomeReceiptsAndPaletteInBothAppearances() async throws {
        for dark in [false, true] {
            let model = WorkspaceWelcomeModel(command: { nil })
            model.schedule = { _, _ in }
            model.observe(waiting: 2, working: 3, live: true, celebrate: false)
            model.answerSent()
            let palette = WorkspaceSwitcherView()
            palette.show([
                .init(place: .command(.nextWaiting), glyph: "›", title: "Next Waiting Session", detail: "⌘⇧A"),
                .init(place: .command(.briefing), glyph: "›", title: "Project Briefing", detail: "Recent outcomes and unfinished work"),
                .init(place: .command(.changes), glyph: "›", title: "Checkout Changes", detail: "⌘⇧C"),
            ])
            palette.enter(">")
            palette.isHidden = false
            try await render(HStack(alignment: .top, spacing: 20) {
                VStack { WorkspaceWelcomeView(model: model); Spacer() }.frame(width: 210)
                VStack(alignment: .leading, spacing: 12) {
                    Text("Command palette").font(.headline)
                    PreviewNativeView(view: palette).frame(height: 230)
                    Spacer()
                }
            }.padding(16), name: "welcome-palette-\(dark)", width: 800, height: 380, dark: dark,
                expected: ["Answer sent", "Next waiting", "Open Briefing", "Next Waiting Session", "Navigate"])
            model.observe(waiting: 0, working: 3, live: true, celebrate: true)
            try await render(VStack { WorkspaceWelcomeView(model: model); Spacer() },
                name: "welcome-caught-up-\(dark)", width: 210, height: 270, dark: dark,
                expected: ["All caught up", "still working", "Open Briefing"])
        }
    }

    func testConversationThreadLinksAtNarrowAndWideSizes() async throws {
        let a = ConversationIdentity(harness: "claude", sessionID: "source")
        let b = ConversationIdentity(harness: "codex", sessionID: "review")
        let c = ConversationIdentity(harness: "copilot", sessionID: "follow-up")
        let links = [ConversationLink(id: "one", source: a, target: b, targetKey: "rs-review", kind: "handoff", artifactPath: "/handoffs/one.md", createdAt: "2026-11-01T12:00:00Z"),
                     ConversationLink(id: "two", source: b, target: c, targetKey: "rs-follow-up", kind: "handoff", artifactPath: "/handoffs/two.md", createdAt: "2026-11-01T12:01:00Z"),
                     ConversationLink(id: "pending", source: b, target: nil, targetKey: "rs-pending", kind: "handoff", artifactPath: "/handoffs/three.md", createdAt: "2026-11-01T12:02:00Z")]
        for dark in [false, true] {
            for width in [CGFloat(280), CGFloat(680)] {
                try await render(VStack(alignment: .leading, spacing: 12) {
                    Text("Conversation thread").font(.headline)
                    ConversationLinksView(links: links, conversation: b, onOpen: { _ in })
                    Spacer()
                }.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading).padding(12), name: "conversation-thread-\(Int(width))-\(dark)", width: width, height: 250,
                                 dark: dark, expected: ["Continued from", "Continued in", "conversation not reported yet"])
            }
        }
    }

    func testConversationThreadBriefingAtMinimumAndWideSizes() async throws {
        let command = BriefingFixture.command { args in
            if args[1] == "recap" { return BriefingFixture.recap(args[args.firstIndex(of: "--")! + 1], saved: false) }
            return ["sessions": [["id": "review", "harness": "codex", "project": "API", "title": "Review pagination"]], "total": 50,
                    "related_conversations": [["id": "source", "harness": "claude", "project": "API", "title": "Implement pagination"]],
                    "thread_links": [["id": "one", "source": ["harness": "claude", "session_id": "source"],
                                      "target": ["harness": "codex", "session_id": "review"], "target_key": "rs-review", "kind": "handoff",
                                      "artifact_path": "/handoffs/one.md", "created_at": "2026-11-01T12:00:00Z"]]]
        }
        let model = WorkspaceBriefingModel(command: { command }, runner: PreviewRunner())
        model.update(projects: [.init(profile: "work", title: "API")], sessions: [], live: true)
        model.open(preferredProject: "API"); model.refresh()
        XCTAssertEqual(model.threads.count, 1)
        for dark in [false, true] {
            for width in [CGFloat(780), CGFloat(1080)] {
                try await render(ScrollView { WorkspaceBriefingConversationsView(model: model).padding(14) }, name: "conversation-thread-briefing-\(Int(width))-\(dark)",
                                 width: width, height: 760, dark: dark, expected: ["Thread", "2 conversations", "Implement pagination", "Conversation details"])
            }
        }
        model.close()
    }

    func testHandoffPreviewAtMinimumAndWideSizes() async throws {
        let command = command { args in
            if args[0] == "config" { return #"[{"name":"work","harness":"claude"},{"name":"review","harness":"codex"}]"# }
            return #"{"data":{"content":"Original goal: implement checkout review.\n\nRecent outcome: tests passed.\n\nCheckout: feature/review, two modified files.\n","directory":"/Projects/api/worktree","source_harness":"claude","source_session_id":"source-one"}}"#
        }
        let model = WorkspaceHandoffModel(source: .init(harness: "claude", sessionID: "source-one"), command: { command }, runner: PreviewRunner())
        model.load()
        model.instruction = "Review this implementation for concurrency bugs."
        XCTAssertTrue(model.canLaunch)
        for dark in [false, true] {
            for width in [CGFloat(660), CGFloat(860)] {
                try await render(WorkspaceHandoffView(model: model, cancel: {}), name: "handoff-\(Int(width))-\(dark)", width: width, height: 740, dark: dark,
                                 expected: ["Continue with another agent", "Receiving agent", "Context to pass along", "Next instruction", "Launch Agent", "Read Source Conversation"])
            }
        }
        let failed = WorkspaceHandoffModel(source: .init(harness: "claude", sessionID: "source-one"), command: { nil }, runner: PreviewRunner())
        failed.load()
        try await render(WorkspaceHandoffView(model: failed, cancel: {}), name: "handoff-unavailable", width: 660, height: 740,
                         expected: ["Continue with another agent", "Retry Preview", "Cancel", "Launch Agent"])
    }

    func testMergedBriefingPopulatedSections() async throws {
        let command = BriefingFixture.command { args in
            if args[1] == "recap" { return BriefingFixture.recap(args.last!) }
            if args[1] == "activity" {
                return ["entries": [["id": "one", "at": "2026-11-14T12:00:00Z", "kind": "completed", "title": "Turn finished",
                    "detail": "Working → Turn finished", "event": "Stop", "harness": "codex", "profile": "work", "session_id": "shared",
                    "runtime_session_id": "api", "run_id": "", "trace_id": "trace"]],
                    "since": "", "earliest_available": "", "truncated": false, "corrupt_lines": 0, "matched": 1]
            }
            if args[1] == "show" { return ["session": ["id": "shared", "harness": "codex"], "messages_total": 0, "messages": []] }
            return ["sessions": [["id": "shared", "harness": "codex", "project": "API"]]]
        }
        let model = WorkspaceCatchUpModel(briefing: .init(command: { command }, runner: PreviewRunner()),
            activity: .init(command: { command }, runner: PreviewRunner(), readStore: .init(load: { .init() }, save: { _ in })),
            summary: .init(command: { command }, runner: PreviewRunner()))
        model.update(projects: [.init(profile: "work", title: "API")],
            sessions: [BriefingFixture.session("api", icon: "question")], asl: [], live: true, order: WorkspaceOrder())
        model.open(project: "API"); model.refresh()
        for dark in [false, true] {
            try await render(WorkspaceBriefingView(model: model), name: "briefing-populated-\(dark)", width: 1000, height: 1000, dark: dark,
                expected: ["Waiting now", "Answer", "Since you last looked", "Turn finished", "Agent reports", "Mark read", "Recent conversations"])
        }
        model.close()
    }

    func testMergedBriefingEmptySectionsAndScopeAtMinimumSize() async throws {
        let briefing = WorkspaceBriefingModel(command: { nil })
        briefing.update(projects: [.init(profile: "work", title: "API")], sessions: [], live: true)
        briefing.open(preferredProject: "API"); briefing.select("", refresh: false)
        let model = WorkspaceCatchUpModel(briefing: briefing,
            activity: WorkspaceActivityModel(command: { nil }, readStore: .init(load: { .init() }, save: { _ in })),
            summary: WorkspaceReturnSummary(command: { nil }))
        for dark in [false, true] {
            try await render(WorkspaceBriefingView(model: model), name: "briefing-empty-\(dark)", width: 780, height: 740, dark: dark,
                expected: ["Briefing", "All projects", "Waiting now", "Nothing is waiting on you.", "Since you last looked", "All caught up"])
        }
    }

    func testProjectBriefingAtMinimumAndWideSizes() async throws {
        let command = BriefingFixture.command()
        let model = WorkspaceBriefingModel(command: { command }, runner: PreviewRunner())
        model.update(projects: [.init(profile: "work", title: "API")],
                     sessions: [BriefingFixture.session("rs-a", icon: "question")], live: true)
        model.open(preferredProject: "API"); model.refresh()
        XCTAssertNil(model.error)
        for dark in [false, true] {
            for width in [CGFloat(780), CGFloat(1060)] {
                try await render(ScrollView { WorkspaceBriefingConversationsView(model: model).padding(14) }, name: "project-briefing-\(Int(width))-\(dark)",
                                 width: width, height: 900, dark: dark,
                                 expected: ["Recent conversations", "Agent reports", "Review the deployment configuration", "Conversation details"])
            }
        }
        model.close()
        let empty = BriefingFixture.command { _ in ["sessions": [], "total": 0] }
        let emptyModel = WorkspaceBriefingModel(command: { empty }, runner: PreviewRunner())
        emptyModel.update(projects: [.init(profile: "work", title: "API")], sessions: [], live: true)
        emptyModel.open(preferredProject: nil); emptyModel.refresh()
        try await render(ScrollView { WorkspaceBriefingConversationsView(model: emptyModel).padding(14) }, name: "project-briefing-empty", width: 780, height: 500,
                         expected: ["Recent conversations", "No conversations found", "Live sessions"])
        emptyModel.close()
        let failedModel = WorkspaceBriefingModel(command: { nil }, runner: PreviewRunner())
        failedModel.update(projects: [.init(profile: "work", title: "API")], sessions: [], live: false)
        failedModel.open(preferredProject: nil); failedModel.refresh()
        try await render(ScrollView { WorkspaceBriefingConversationsView(model: failedModel).padding(14) }, name: "project-briefing-offline", width: 780, height: 500,
                         expected: ["Recent conversations", "Retry"])
        failedModel.close()
    }

    func testConversationRecapAtNarrowAndWideSizes() async throws {
        var command = AMXCommand(binary: URL(fileURLWithPath: "/amx"), launchEnvironment: LaunchEnvironment(home: "/fixture", path: "/bin"))
        command.runner = { _, _, _, _ in
            .finished(.init(status: 0, stdout: Data(#"{"schema_version":1,"data":{"conversation":"codex:one","status":"ready","recap":{"goal":{"text":"Add conversation recaps.","messages":[0]},"latest":{"text":"Agent reports tests passed.","messages":[3]},"outstanding":{"text":"Verify keyboard navigation.","messages":[3]},"generated_at":"2026-10-31T12:00:00Z","profile":"personal","model":"haiku","partial":true}}}"#.utf8), stderr: Data()))
        }
        let model = WorkspaceRecapModel(command: { command }, runner: PreviewRunner())
        model.select(.init(harness: "codex", sessionID: "one"), revision: "1")
        for dark in [false, true] {
            for width in [CGFloat(260), CGFloat(680)] {
                let view = VStack { WorkspaceRecapView(model: model); Spacer(minLength: 0) }
                    .frame(maxWidth: .infinity, maxHeight: .infinity).padding(12)
                try await render(view, name: "conversation-recap-\(Int(width))-\(dark)",
                                 width: width, height: 460, dark: dark,
                                 expected: ["Conversation Recap", "Goal", "Latest", "Outstanding", "Supporting messages"])
            }
        }
    }
    func testFlightLogOverviewAtMinimumAndWideSizes() async throws {
        let command = FlightLogFixture.command()
        let model = WorkspaceFlightLogModel(command: { command }, runner: PreviewRunner())
        model.refresh()
        XCTAssertNil(model.error)
        for dark in [false, true] {
            for width in [CGFloat(780), CGFloat(1060)] {
                try await render(WorkspaceFlightLogView(model: model), name: "flight-log-\(Int(width))-\(dark)", width: width, height: 720,
                                 dark: dark, expected: ["Flight Log", "Launches", "State changes", "Activity calendar"])
            }
        }
        for (tab, expected) in [("sessions", ["rs-flight", "Open conversation"]), ("milestones", ["First Flight", "Frequent Flyer"])] {
            try await render(WorkspaceFlightLogView(model: model, initialTab: tab), name: "flight-log-\(tab)-minimum", width: 780, height: 500,
                             expected: expected)
        }
    }
    func testWaitingReadStatesAndFormattedQuestionAtNarrowWidth() async throws {
        for dark in [false, true] {
            let inspector = WorkspaceInspectorView()
            let row = WorkspaceWaitingRow(key: .embedded("fixture"), title: "API review", detail: "Waiting for your answer", glyph: "?", toolTip: "",
                answer: .asl(.init(runID: "fixture-run", planDir: "/plans/api")), category: .question)
            var receive: ((WorkspaceWaitingContext.Result) -> Void)?
            inspector.onContext = { _, done in receive = done }
            inspector.show(.init(waiting: [row])); inspector.toggleContext(row)
            try await render(PreviewNativeView(view: inspector), name: "seams-waiting-loading-\(dark)", width: 320, height: 600, dark: dark, expected: ["Loading context", "Answer"])
            receive?(.loaded(SecretText("# Deployment review\n\n- Check staging\n- Keep rollback available\n\n```sh\nmake check\n```")))
            try await render(PreviewNativeView(view: inspector), name: "seams-waiting-loaded-\(dark)", width: 320, height: 600, dark: dark, expected: ["Deployment review", "Copy code", "Read"])
            inspector.refreshContext(row)
            receive?(.failed(SecretText("Connection lost. Try again.")))
            try await render(PreviewNativeView(view: inspector), name: "seams-waiting-failed-\(dark)", width: 320, height: 600, dark: dark, expected: ["Context read failed", "Retry", "Deployment review"])
        }
    }

    func testNewSessionDialogInBothAppearances() async throws {
        let amx = command { args in
            if args.starts(with: ["project", "list"]) {
                return #"[{"profile":"work","title":"API","harness":"claude","directory":"/Projects/api"}]"#
            }
            if args.starts(with: ["config", "profiles"]) {
                return #"[{"name":"work","harness":"claude"},{"name":"coding","harness":"codex"}]"#
            }
            return #"{"runtime_session_id":"\#(WorkspaceFixture.runtimeID(1))","state":"live","directory":"/Projects/api/worktree"}"#
        }
        let row = WorkspaceSidebar.row(WorkspaceFixture.tmux(1, project: "API"), now: Date(), glyphs: .fallback)
        let model = WorkspaceNewSessionModel(source: row, command: { amx }, runner: PreviewRunner())
        model.load()
        XCTAssertTrue(model.canLaunch)
        for dark in [false, true] {
            try await render(WorkspaceNewSessionView(model: model, cancel: {}, chooseDirectory: {}), name: "new-session-\(dark)",
                             width: 460, height: 278, dark: dark,
                             expected: ["New Session Below", "Harness", "claude", "Directory", "Choose", "Cancel", "Launch Session"])
        }
    }

    func testNativeRecoveryAndRestoredFeedbackPreviews() async throws {
        let amx = command { _ in
            #"{"session":{"id":"recorded-conversation","harness":"codex","profile":"work","project":"API","cwd":"/Projects/api"}}"#
        }
        let model = WorkspaceResumeModel(identity: .init(harness: "codex", sessionID: "recorded-conversation"), command: { amx }, runner: PreviewRunner())
        model.load()
        for dark in [false, true] {
            try await render(WorkspaceResumeView(model: model, cancel: {}), name: "recovery-native-\(dark)", width: 460, height: 279, dark: dark,
                             expected: ["Resume Conversation", "Profile: work", "Workspace", "recorded-conversation"])
        }
        let suite = "amx-feedback-preview-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let original = WorkspaceFeedbackHistory(defaults: defaults)
        let failure = WorkspaceFeedback(target: "/Projects/api", message: "Landing could not complete: checkout changed.", nextStep: "Review the current checkout before trying again.")
        original.record(failure, destination: .checkout("/Projects/api"))
        original.record(failure, destination: .checkout("/Projects/api"))
        let reopened = WorkspaceFeedbackHistory(defaults: defaults)
        for dark in [false, true] {
            try await render(WorkspaceFeedbackHistoryView(history: reopened), name: "recovery-feedback-\(dark)", width: 420, height: 392, dark: dark,
                             expected: ["Repeated 2 times", "checkout changed", "Dismiss"])
        }
    }

    func command(_ data: @escaping ([String]) -> String) -> AMXCommand {
        var amx = AMXCommand(binary: URL(fileURLWithPath: "/amx"), launchEnvironment: LaunchEnvironment(home: "/h", path: "/bin"))
        amx.runner = { _, args, _, _ in
            if args.count > 1, args[0] == "session", args[1] == "recap" {
                let selector = args.firstIndex(of: "--").map { args[$0 + 1] } ?? "claude:one"
                return .finished(ProcessOutput(status: 0, stdout: Data("{\"schema_version\":1,\"data\":{\"conversation\":\"\(selector)\",\"status\":\"disabled\"}}".utf8), stderr: Data()))
            }
            return .finished(ProcessOutput(status: 0, stdout: Data("{\"schema_version\":1,\"data\":\(data(args))}".utf8), stderr: Data()))
        }
        return amx
    }

    /// Text as the captures are compared: without whitespace, in lower case,
    /// and with the glyphs text recognition confuses in caption-size text
    /// (i, l, I, 1, |) read as one. On a 1x display Vision reads a correctly
    /// drawn "Refresh failed" as "Refresh falled", and "Previous" as
    /// "Prevlous", so an exact match would fail on what the window shows.
    nonisolated static func ocrFolded(_ text: String) -> String {
        // Visually checked captures also show Vision merging the final g in
        // "Refreshing…" into the ellipsis. The toolbar text remains complete.
        let text = text.lowercased().replacingOccurrences(of: "refreshin...", with: "refreshing...")
        return String(text.compactMap { character -> Character? in
            if character.isWhitespace { return nil }
            return "l1|!".contains(character) ? "i" : character
        })
    }
}
