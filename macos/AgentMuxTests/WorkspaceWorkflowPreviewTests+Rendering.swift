import AppKit
import SwiftUI
import ScreenCaptureKit
import Vision
import CoreImage
import XCTest
@testable import AgentMux

extension WorkspaceWorkflowPreviewTests {
    func testExperienceWelcomePeekAndMissionPatchesInBothAppearances() async throws {
        let runner = PreviewRunner()
        let date = WorkspaceActivityEntry.date("2026-11-01T12:06:00Z")!
        let command = ExperienceFixture.command { args in
            if args.contains("recap") { return ExperienceFixture.recap(args.last!) }
            return ExperienceFixture.report([ExperienceFixture.event("done", runtime: WorkspaceFixture.runtimeID(1), at: "2026-11-01T12:05:00Z")])
        }
        var session = WorkspaceFixture.tmux(1, project: "API", icon: "stop", conversation: "one")
        session.name = "Fix login redirect"; session.branch = "fix/login-redirect"
        let row = WorkspaceSidebar.row(session, now: date, glyphs: .fallback)
        let welcome = WorkspaceWelcomeModel(command: { command }, runner: runner,
            readStore: .init(load: { .init() }, save: { _ in }))
        welcome.isEnabled = true
        welcome.showWelcomeOnce()
        let peek = WorkspaceSessionPeekModel(command: { command }, runner: runner)
        peek.show(row, waiting: nil, current: true, lastObserved: date)
        for dark in [false, true] {
            try await render(VStack { WorkspaceWelcomeView(model: welcome); Spacer() }, name: "experience-welcome-\(dark)",
                             width: 300, height: 220, dark: dark, expected: ["Welcome back", "Open Briefing"])
            try await render(WorkspaceSessionPeekView(model: peek, close: {}), name: "experience-peek-\(dark)",
                             width: 410, height: 462, dark: dark, expected: ["Fix login redirect", "Saved outcome", "Preview only"])
            try await render(HStack(alignment: .top, spacing: 24) {
                WorkspaceMissionPatch(id: "mission-auth", title: "Ship authentication", project: "API", shippedAt: "2026-11-01T12:00:00Z")
                WorkspaceMissionPatch(id: "mission-docs", title: "Publish the new guide", project: "Documentation", shippedAt: "2026-11-02T12:00:00Z")
            }.padding(24).frame(maxWidth: .infinity, maxHeight: .infinity), name: "experience-patches-\(dark)", width: 580, height: 330, dark: dark,
                expected: ["Ship authentication", "Publish the new guide", "Shipped"])
        }
        welcome.close(); peek.close()
    }

    func render<V: View>(_ view: V, name: String, width: CGFloat = 1000, height: CGFloat = 680,
                                 dark: Bool = false, highContrast: Bool = false, expected: [String] = [], exactCopiedCode: [String] = []) async throws {
        guard #available(macOS 14.4, *) else { throw XCTSkip("Own-window capture requires macOS 14.4") }
        let host = NSHostingView(rootView: view)
        let style: NSWindow.StyleMask = [.titled, .resizable]
        // Production minSize is the whole window, including its title bar.
        let contentRect = NSWindow.contentRect(forFrameRect: NSRect(x: 0, y: 0, width: width, height: height), styleMask: style)
        let window = NSWindow(contentRect: contentRect, styleMask: style, backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = host
        window.appearance = NSAppearance(named: highContrast
            ? (dark ? .accessibilityHighContrastDarkAqua : .accessibilityHighContrastAqua)
            : (dark ? .darkAqua : .aqua))
        host.wantsLayer = true
        window.orderFront(nil)
        defer { window.close() }
        window.layoutIfNeeded()
        host.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(450))
        XCTAssertEqual(window.frame.width, width, accuracy: 1, "Content must fit the requested window width")
        XCTAssertEqual(window.frame.height, height, accuracy: 1, "Content must fit the requested window height")
        // Capture this process's fixture window directly. A separate
        // screencapture process needs permissions that this own-window API does not.
        func currentFilter() async throws -> SCContentFilter {
            let content = try await SCShareableContent.currentProcess
            let target = try XCTUnwrap(content.windows.first { $0.windowID == CGWindowID(window.windowNumber)
                && $0.owningApplication?.processID == ProcessInfo.processInfo.processIdentifier })
            return SCContentFilter(desktopIndependentWindow: target)
        }
        // WindowServer can still report the opening animation's dimensions
        // after AppKit has its final frame. Wait for the exact capture geometry;
        // retain the pixel-size assertions below rather than scaling a stale crop.
        var filter = try await currentFilter()
        for _ in 0..<10 {
            if abs(filter.contentRect.width - width) < 0.5 && abs(filter.contentRect.height - height) < 0.5 { break }
            try await Task.sleep(for: .milliseconds(100))
            filter = try await currentFilter()
        }
        let configuration = SCStreamConfiguration()
        configuration.width = Int(filter.contentRect.width * CGFloat(filter.pointPixelScale))
        configuration.height = Int(filter.contentRect.height * CGFloat(filter.pointPixelScale))
        configuration.ignoreShadowsSingleWindow = true
        configuration.showsCursor = false
        let capture = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: configuration)
        let rep = NSBitmapImageRep(cgImage: capture)
        let png = try XCTUnwrap(rep.representation(using: .png, properties: [:]))
        let directory = URL(fileURLWithPath: "/tmp/agentmux-polish-previews", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try png.write(to: directory.appendingPathComponent(name + ".png"))
        let recognition = VNRecognizeTextRequest()
        recognition.recognitionLevel = .accurate
        recognition.recognitionLanguages = ["en-US"]
        recognition.minimumTextHeight = 0.005
        let scale = CGFloat(3)
        let enlarged = CIImage(cgImage: capture).transformed(by: CGAffineTransform(scaleX: scale, y: scale))
        let ocrImage = CIContext().createCGImage(enlarged, from: enlarged.extent) ?? capture
        try useCPUForTestOCR(recognition)
        try VNImageRequestHandler(cgImage: ocrImage).perform([recognition])
        let visible = (recognition.results ?? []).compactMap { $0.topCandidates(1).first?.string }.joined(separator: "\n")
        XCTAssertGreaterThan(visible.count, 40, "Capture must contain rendered content, not just a window frame")
        let read = Self.ocrFolded(visible)
        let cpuOCR = ProcessInfo.processInfo.environment["AMX_TEST_OCR_MODE"] == "cpu-fast"
        for text in expected {
            // Only explicitly paired code-copy checks tolerate OCR losing an
            // underscore; ordinary labels and filenames retain exact matching.
            let copiedIdentifier = cpuOCR && exactCopiedCode.contains(text)
            let observed = copiedIdentifier ? read.replacingOccurrences(of: "_", with: "") : read
            let wanted = Self.ocrFolded(text)
            XCTAssertTrue(observed.contains(copiedIdentifier ? wanted.replacingOccurrences(of: "_", with: "") : wanted),
                          "Missing visible \(text) in \(name): \(visible)")
        }
        if cpuOCR, !exactCopiedCode.isEmpty {
            // Preserve exact identifier coverage despite OCR's punctuation loss:
            // exercise the rendered code blocks' real Copy buttons as well.
            func descendants(_ view: NSView) -> [NSView] { [view] + view.subviews.flatMap(descendants) }
            let pasteboard = NSPasteboard.general
            let saved = (pasteboard.pasteboardItems ?? []).map { item in
                item.types.compactMap { type in item.data(forType: type).map { (type, $0) } }
            }
            defer {
                pasteboard.clearContents()
                let items = saved.map { values in
                    let item = NSPasteboardItem()
                    for (type, data) in values { item.setData(data, forType: type) }
                    return item
                }
                pasteboard.writeObjects(items)
            }
            var copied: [String] = []
            for button in descendants(host).compactMap({ $0 as? NSButton })
                where button.accessibilityIdentifier() == "transcript-copy-code" {
                button.performClick(nil)
                copied.append(pasteboard.string(forType: .string) ?? "")
            }
            for identifier in exactCopiedCode {
                XCTAssertTrue(copied.contains { $0.contains(identifier) }, "Rendered code must copy exact \(identifier)")
            }
        }
        let attachment = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
        XCTAssertEqual(CGFloat(rep.pixelsWide), width * CGFloat(filter.pointPixelScale), accuracy: 1)
        XCTAssertEqual(CGFloat(rep.pixelsHigh), height * CGFloat(filter.pointPixelScale), accuracy: 1)
    }

    func testConsistencyAtLargeTextAndIncreasedContrast() async throws {
        let suite = "amx-contrast-\(UUID())"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let preferences = WorkspaceReadingPreferences(defaults: defaults)
        preferences.proseSize = 24; preferences.fontSize = 20
        for dark in [false, true] {
            let inspector = WorkspaceInspectorView(preferences: preferences)
            let row = WorkspaceWaitingRow(key: .embedded("fixture"), title: "API — deployment review", detail: "Waiting for your answer", glyph: "?", toolTip: "",
                answer: .asl(.init(runID: "fixture-run", planDir: "/plans/api")), category: .question)
            inspector.onContext = { _, receive in receive(.loaded(SecretText("Which deployment should proceed?\n\nReview the staging results before choosing production."))) }
            inspector.show(.init(waiting: [row])); inspector.toggleContext(row)
            try await render(PreviewNativeView(view: inspector), name: "consistency-waiting-contrast-\(dark)", width: 320, height: 600,
                dark: dark, highContrast: true, expected: ["Which deployment", "Next waiting", "Oldest first", "Answer"])
            let transcript = WorkspaceTranscriptText(text: "# Deployment review\n\nInspect the failed check before resuming.\n\n```swift\nlet café = \"🦊\"\n```", terms: [], preferences: preferences)
            let read = WorkspaceReadObservation(title: "Transcript", refreshedAt: Date().addingTimeInterval(-125))
            try await render(VStack(alignment: .leading, spacing: 16) {
                WorkspaceReviewStatus(reads: [read])
                transcript
            }.padding().frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading),
                name: "consistency-reading-contrast-\(dark)", width: 720, height: 450, dark: dark, highContrast: true,
                expected: ["Updated 2m ago", "Deployment review", "Copy code"])
        }
    }

    func testHistoryPreview() async throws {
        let amx = command { args in
            if args[1] == "show" {
                return #"{"session":{"id":"one","harness":"claude","project":"API","cwd":"/Projects/api"},"messages_total":2,"messages_start":0,"match_messages":[0,1],"match_terms":["pagination"],"focus_message":0,"messages":[{"role":"user","text":"Add pagination to the activity endpoint."},{"role":"assistant","text":"Added cursor pagination and updated the endpoint tests. The full suite passed. The changes are ready for review."}]}"#
            }
            return #"{"match_terms":["pagination"],"results":[{"id":"one","harness":"claude","project":"API","profile":"work","cwd":"/Projects/api","last_at":"2026-10-16T12:00:00Z","preview":"Added cursor pagination and updated the endpoint tests.","matches":3},{"id":"two","harness":"codex","project":"Desktop","profile":"personal","preview":"Reviewed pagination for the conversation history view.","matches":1}]}"#
        }
        let model = WorkspaceHistoryModel(command: { amx }, runner: PreviewRunner())
        model.query = "pagination"
        model.liveConversations = ["claude:one"]
        model.search()
        XCTAssertEqual(model.entries.count, 2)
        XCTAssertEqual(model.transcript?.messages.count, 2)
        try await render(WorkspaceHistoryView(model: model), name: "history", expected: ["pagination", "Focus live session"])
        try await render(WorkspaceHistoryView(model: model), name: "history-dark-minimum", width: 720, height: 450, dark: true, expected: ["pagination", "Fork"])
    }

    func testDailyPolishReadingAndEmptyWorkspaceCaptures() async throws {
        let preferences = WorkspaceReadingPreferences()
        preferences.proseSize = 22
        let amx = command { args in
            if args[1] == "activity" {
                return #"{"entries":[{"id":"one","at":"2026-10-17T12:00:00Z","kind":"completed","title":"API review complete","detail":"Working → Turn finished","event":"Stop","harness":"claude","profile":"work","session_id":"one","runtime_session_id":"one","run_id":"","trace_id":""}],"since":"2026-10-10T00:00:00Z","earliest_available":"2026-10-10T00:00:00Z","truncated":false,"corrupt_lines":0,"matched":1}"#
            }
            if args[1] == "show" {
                return #"{"session":{"id":"one","harness":"claude","project":"API","cwd":"/Projects/api"},"messages_total":2,"messages_start":0,"messages":[{"role":"user","text":"Review the existing workflow."},{"role":"assistant","timestamp":"2026-10-17T11:59:00Z","text":"Keep reading positions stable. Make each action clear and easy to reach.\n\n- Preserve selection.\n- Keep the answer controls visible."}]}"#
            }
            return #"{"sessions":[{"id":"one","harness":"claude","project":"API","profile":"work","cwd":"/Projects/api","snippet":"Review the existing workflow."}]}"#
        }
        let history = WorkspaceHistoryModel(command: { amx }, runner: PreviewRunner())
        history.search()
        let activity = WorkspaceActivityModel(command: { amx }, runner: PreviewRunner(), readStore: .init(load: { .init() }, save: { _ in }))
        activity.refresh()
        for dark in [false, true] {
            try await render(WorkspaceHistoryView(preferences: preferences, model: history), name: "daily-history-large-\(dark)",
                             width: 720, height: 450, dark: dark, expected: ["Resume", "Fork", "Review the existing workflow"])
            try await render(WorkspaceActivityView(preferences: preferences, model: activity), name: "daily-activity-large-\(dark)",
                             width: 760, height: 480, dark: dark, expected: ["Mark read", "Undo", "Supporting output"])
            let inspector = WorkspaceInspectorView(preferences: preferences)
            let row = WorkspaceWaitingRow(key: .embedded("one"), title: "API · deployment review", detail: "Question · 2m", glyph: "?", toolTip: "",
                answer: .asl(.init(runID: "run-one", planDir: "/plans/api")), category: .question)
            inspector.onContext = { _, done in done(.loaded(SecretText("Which deployment should proceed?\n\nThe endpoint checks passed. Review the staging results before choosing production.\n\n" + String(repeating: "Keep the current deployment available until verification completes.\n\n", count: 10)))) }
            inspector.show(.init(waiting: [row])); inspector.focusReader()
            try await render(PreviewNativeView(view: inspector), name: "daily-waiting-large-\(dark)", width: 320, height: 600, dark: dark,
                             expected: ["Answer", "Which deployment", "Next waiting"])
            let app = FakeWorkspaceApp()
            app.store.apply(snapshot: WorkspaceFixture.snapshot([]))
            let workspace = WorkspaceWindowController(delegate: app, glyphs: .fallback)
            workspace.openForTesting(); workspace.refresh()
            try await render(PreviewNativeView(view: workspace.placeholder), name: "daily-empty-workspace-\(dark)", width: 720, height: 450,
                             dark: dark, expected: ["Launch project", "Conversation History", "Launch in Workspace"])
            workspace.window.close()
        }
    }

    func testChangesPreview() async throws {
        let amx = command { args in
            if args[0] == "worktree" { return #"{"worktrees":[]}"# }
            return #"{"root":"/Projects/api","base":"1234567890abcdef","files":[{"path":"src/pagination.go","added":18,"deleted":3,"binary":false,"untracked":false},{"path":"src/pagination_test.go","added":41,"deleted":0,"binary":false,"untracked":false}],"patch":"diff --git a/src/pagination.go b/src/pagination.go\n--- a/src/pagination.go\n+++ b/src/pagination.go\n@@ -12,3 +12,5 @@\n-func List() []Event {\n+func List(cursor string, limit int) Page {\n+    start := resolveCursor(cursor)\n+    return readPage(start, limit)\n }","truncated":false}"#
        }
        let model = WorkspaceChangesModel(command: { amx }, runner: PreviewRunner())
        model.open(directory: "/Projects/api")
        XCTAssertEqual(model.changes?.files.count, 2)
        XCTAssertFalse(model.patch.isEmpty)
        try await render(WorkspaceChangesView(model: model), name: "changes", expected: ["Checkout Changes", "cursor", "Compare"])
        try await render(WorkspaceChangesView(model: model), name: "changes-dark-minimum", width: 720, height: 450, dark: true, expected: ["Checkout Changes", "Compare"])
    }

    func testLaunchSettingsRouteShowsTheLaunchPreference() async throws {
        let suite = "agentmux-launch-preview-\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let model = PreferencesModel(defaults: defaults)
        var backend = BackendStatus()
        backend.launchBackend = "tmux"
        backend.launchBackendSource = "default"
        model.snapshot.backend = .status(backend)
        let view = PreferencesView(model: model, dashboardRecorder: HotKeyRecorder(),
                                   attentionRecorder: HotKeyRecorder(), workspaceRecorder: HotKeyRecorder())
            .task {
                try? await Task.sleep(for: .milliseconds(50))
                model.launchSettingsRequest += 1
            }
        try await render(view, name: "launch-settings", width: 560, height: 450,
                         expected: ["Launch projects in", "Workspace", "CLI launches", "default"])
    }

    func testTranscriptTablesQuotesAndNestedListsAtMinimumSize() async throws {
        let text = "| Check | Result |\n| --- | --- |\n| Routing | **Passed** |\n| Resume | Preserved |\n\n> Review note\n> - Parent item\n>   - Nested detail\n\n```sh\nprintf '%s' 'a deliberately long line that should also be readable with code wrapping enabled'\n```"
        for dark in [false, true] {
            try await render(ScrollView { WorkspaceTranscriptText(text: text, terms: ["Routing"]).padding(16) },
                name: "transcript-structure-\(dark)", width: 720, height: 450, dark: dark,
                expected: ["Routing", "Passed", "Review note", "Nested detail", "Copy code"])
        }
    }

    func testRichTranscriptAtMinimumSize() async throws {
        let prose = "# Pagination review\nUse **bounded pages** and `next_cursor`.\n\n- Preserve the existing ordering.\n- Return a cursor only when more results exist.\n\n```go\nfunc next_cursor(page Page) string {\n    return page.Cursor\n}\n```\n\n## Verification\n1. Empty results remain empty.\n2. A second page never repeats a record.\n\n" + String(repeating: "Long transcripts remain selectable and scrollable.\n\n", count: 40)
        for dark in [false, true] {
            try await render(ScrollView { WorkspaceTranscriptText(text: prose, terms: ["next_cursor"]).padding(16) },
                             name: "transcript-rich-\(dark)", width: 720, height: 450, dark: dark,
                             expected: ["Pagination review", "next_cursor", "Copy code", "return page.Cursor"], exactCopiedCode: ["next_cursor"])
        }
    }
}
