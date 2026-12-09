import AppKit
import SwiftUI

/// One occasion for the reply editor to take the keyboard.
struct ASLEditorFocus: Equatable {
    let shown: Int
    let questionID: String
}

/// The panel's content.
struct ASLQuestionView: View {
    @ObservedObject var flow: ASLQuestionFlow
    var onClose: () -> Void
    var onEditorFocus: () -> Void
    @FocusState private var editorFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            switch flow.phase {
            case .idle, .loading:
                ProgressView("Loading the question…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            case let .refused(reason):
                Text("This question cannot be answered here.").font(.headline)
                Text(reason).foregroundStyle(.secondary).textSelection(.enabled)
                Spacer(minLength: 0)
            case .open:
                form
            }
            footer
        }
        .padding(16)
        .frame(minWidth: 460, minHeight: 360)
        .onChange(of: editorFocused) { _, focused in
            if focused { onEditorFocus() }
        }
        .onChange(of: flow.editorFocus, initial: true) { _, focus in
            if focus != nil { editorFocused = true }
        }
        .onChange(of: flow.state.notice) { _, notice in
            PanelAnnouncement.post(notice, kind: flow.state.noticeKind)
        }
    }

    private var state: ASLResponseState { flow.state }

    private var subtitle: String {
        var parts = [state.kind == .paused ? "Paused run" : "Waiting on its supervisor"]
        let (index, total) = state.position
        if total > 1 { parts.append("question \(index) of \(total)") }
        if let asked = Self.asked(state.askedAt, now: Date()) { parts.append(asked) }
        return parts.joined(separator: " · ")
    }

    /// "asked 4m ago" from the question's RFC 3339 time, with or without
    /// fractional seconds; the raw text when it does not parse.
    static func asked(_ askedAt: String, now: Date) -> String? {
        guard !askedAt.isEmpty else { return nil }
        guard let date = RecentConversation.parseTime(askedAt) else { return "asked \(askedAt)" }
        return "asked \(AgeFormatter.string(since: date, now: now, style: .sentence))"
    }

    @ViewBuilder private var form: some View {
        Text(state.target.label).font(.headline).lineLimit(1)
        Text(subtitle).font(.caption).foregroundStyle(.secondary)
        Group {
            if state.fetching {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if state.loadFailed {
                VStack(spacing: 8) {
                    Text("The question could not be loaded.").foregroundStyle(.secondary)
                    Button("Load Again") { flow.reload() }
                        .disabled(state.inFlight)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    Text(state.body.reveal())
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(8)
                }
            }
        }
        .frame(minHeight: 120, maxHeight: .infinity)
        .background(Color(nsColor: .textBackgroundColor))
        .clipShape(RoundedRectangle(cornerRadius: 6))

        Text(state.kind == .paused ? "Your reply (sent, then the run resumes)" : "Your reply")
            .font(.caption).foregroundStyle(.secondary)
        TextEditor(text: Binding(get: { flow.state.draft.reveal() }, set: { flow.setDraft($0) }))
            .font(.body)
            .focused($editorFocused)
            .frame(minHeight: 80, maxHeight: 160)
            .overlay(RoundedRectangle(cornerRadius: 6).stroke(Color.secondary.opacity(0.4)))
            .disabled(state.inFlight || state.draftLocked)
        if state.draftLocked {
            Text(state.retryCaption).font(.caption).foregroundStyle(.secondary)
        }
        if !state.notice.isEmpty {
            Text(state.notice).font(.callout).foregroundStyle(state.noticeKind.color)
        } else if state.inFlight {
            Text("Submitting…").font(.callout).foregroundStyle(.secondary)
        } else if let reason = state.buttons.first.flatMap(state.disabledReason) {
            Text(reason).font(.callout).foregroundStyle(.secondary)
        }
    }

    private var footer: some View {
        HStack {
            if flow.phase == .open, state.questionIDs.count > 1 {
                Button("◀") { flow.move(by: -1) }
                    .disabled(state.inFlight || state.closed || state.questionIndex == 0)
                    .help("Previous question")
                    .accessibilityLabel("Previous question")
                Button("▶") { flow.move(by: 1) }
                    .disabled(state.inFlight || state.closed || state.questionIndex >= state.questionIDs.count - 1)
                    .help("Next question")
                    .accessibilityLabel("Next question")
            }
            if flow.phase == .open, state.closed, !state.draft.isBlank {
                Button("Copy Reply") { flow.copyDraft() }
                    .help("Copy what you typed, to send it another way")
            }
            Spacer()
            if case .refused = flow.phase {
                Button("Try again") { flow.retry() }
            }
            // An answer on its way keeps the panel open until it is known.
            Button("Close", action: onClose).keyboardShortcut(.cancelAction)
                .disabled(state.inFlight)
                .help(state.inFlight ? "Wait for the answer to be sent" : "")
            if flow.phase == .open {
                ForEach(Array(state.buttons.enumerated()), id: \.offset) { index, button in
                    submitButton(button, primary: index == 0)
                }
            }
        }
    }

    @ViewBuilder private func submitButton(_ button: ASLResponseButton, primary: Bool) -> some View {
        let base = Button(button.label) { flow.submit(button) }
            .disabled(!state.canSubmit(button))
            .help(state.disabledReason(button) ?? "")
        if primary {
            // ⌘↩ sends the answer, whichever button has focus.
            base.keyboardShortcut(.return, modifiers: .command).buttonStyle(.borderedProminent)
        } else {
            base
        }
    }
}
