import AppKit
import os
import SwiftUI

/// The three daemon requests the panel makes. Blocking: called off the main
/// thread.
protocol ASLService {
    func snapshot() -> Result<ASLResult, ASLRequestError>
    func question(planDir: String, questionID: String) -> Result<ASLQuestionBody, ASLRequestError>
    func act(_ params: ASLRequestParams) -> Result<ASLOperation, ASLRequestError>
}

extension DaemonClient: ASLService {
    func snapshot() -> Result<ASLResult, ASLRequestError> { aslSnapshot() }
    func question(planDir: String, questionID: String) -> Result<ASLQuestionBody, ASLRequestError> {
        aslQuestion(planDir: planDir, questionID: questionID)
    }
    func act(_ params: ASLRequestParams) -> Result<ASLOperation, ASLRequestError> { aslAction(params) }
}

/// Drives one panel's requests. Main-thread confined; replies for a form that
/// has since closed, moved on, or been reopened are dropped by sequence.
@MainActor
final class ASLQuestionFlow: ObservableObject {
    private nonisolated static let logger = Logger(subsystem: "io.github.sglavoie.agentmux", category: "asl")

    enum Phase: Equatable {
        case idle
        /// Waiting for the snapshot that names the row and its token.
        case loading
        case open
        /// The form may not open; the fixed sentence says why.
        case refused(String)
    }

    @Published private(set) var phase = Phase.idle
    @Published private(set) var state = ASLResponseState()
    /// Counts the times the operator opened the panel, so the reply editor
    /// takes the keyboard on each, even for the form already open.
    @Published private(set) var shown = 0
    /// The run the panel was opened for.
    private(set) var answering: ASLAnswerTarget?

    /// The form closed itself: its last answer was accepted, or the run
    /// resumed. The notice says so.
    var onClose: (_ notice: String?) -> Void = { _ in }
    var onAnswerSent: (String, _ isCurrent: Bool, _ hasRemainingQuestions: Bool) -> Void = { _, _, _ in }
    /// A submission sent before the operator closed the form, or opened
    /// another run, has answered; the notice says how it went.
    var onLateResult: (_ notice: String) -> Void = { _ in }

    private let service: ASLService
    private let runner: ASLWorkRunner
    private let mint: () -> String
    private var openSeq = 0
    /// The run of the form that is open, as its row names it.
    private var openRun = ""
    /// Unsent drafts by run, then question: closing the panel or opening
    /// another run keeps them until the run's questions move. Memory only.
    private var keptDrafts: [String: [String: SecretText]] = [:]

    init(service: ASLService = DaemonClient(), runner: ASLWorkRunner = QueueWorkRunner.concurrent(),
         mint: @escaping () -> String = ASLResponse.newOperationID) {
        self.service = service
        self.runner = runner
        self.mint = mint
    }

    /// Opens the form for `target`. Asking again for the run already open
    /// keeps it, drafts and all, unless its question has closed: the run is
    /// asking again, so its new question is read afresh.
    func open(_ target: ASLAnswerTarget) {
        shown += 1
        if answering == target, phase == .loading || (phase == .open && !state.closed) { return }
        keepDrafts()
        reset()
        answering = target
        phase = .loading
        let seq = openSeq
        let service = self.service
        runner.run({ service.snapshot() }) { [weak self] result in
            MainActor.assumeIsolated { self?.snapshotLoaded(seq: seq, target: target, result) }
        }
    }

    /// When this changes to a value, the reply editor takes the keyboard: the
    /// operator opened the panel, or a reply was answered and the form moved
    /// on to the next question. Nil while there is no editor to type in.
    var editorFocus: ASLEditorFocus? {
        guard phase == .open, !state.inFlight else { return nil }
        return ASLEditorFocus(shown: shown, questionID: state.target.questionID)
    }

    /// Drops the form and its body without telling `onClose`: the operator
    /// closed the panel. Unsent drafts are kept for the next time this run is
    /// opened.
    func cancel() {
        keepDrafts()
        reset()
    }

    /// Try again, after the panel could not open: reads the run afresh.
    func retry() {
        guard case .refused = phase, let target = answering else { return }
        open(target)
    }

    /// Each live companion snapshot's waiting runs. A form whose run is no
    /// longer among them stays open, says the question is no longer open,
    /// and keeps its draft to copy.
    func observe(waiting: [CompanionASLWaiting]) {
        guard phase == .open, !state.target.runID.isEmpty else { return }
        let listed = waiting.contains { $0.runID == state.target.runID }
        if let effect = state.observe(listed: listed) { perform(effect) }
    }

    /// Copies the reply typed for the question shown, so a closed question
    /// does not take it along. False when there is nothing to copy.
    @discardableResult
    func copyDraft(to pasteboard: NSPasteboard = .general) -> Bool {
        let draft = state.draft
        guard phase == .open, !draft.isBlank else { return false }
        pasteboard.clearContents()
        return pasteboard.setString(draft.reveal(), forType: .string)
    }

    /// Load Again, after a question body could not be read.
    func reload() {
        guard phase == .open else { return }
        if let effect = state.reload() { perform(effect) }
    }

    /// What quitting would lose: replies typed and not sent, in the form or
    /// kept for another run, and whether an answer is on its way with no
    /// outcome yet. Drafts live in memory only.
    var unsent: (drafts: Int, sending: Bool) {
        let kept = keptDrafts.values.reduce(0) { $0 + $1.count }
        guard phase == .open else { return (kept, false) }
        return (kept + state.keptDrafts.count, state.inFlight)
    }

    /// The quit question for `unsent`, or nil when quitting loses nothing.
    nonisolated static func quitQuestion(drafts: Int, sending: Bool) -> (title: String, message: String)? {
        if sending {
            return ("Quit while a reply is being sent?",
                    "Agent Mux has not heard whether the run took it. Quitting now leaves the answer unconfirmed.")
        }
        switch drafts {
        case 0: return nil
        case 1: return ("Quit with an unsent reply?", "The reply you typed has not been sent, and is lost when Agent Mux quits.")
        default: return ("Quit with \(drafts) unsent replies?", "The replies you typed have not been sent, and are lost when Agent Mux quits.")
        }
    }

    /// The drafts kept for `runID`, for tests.
    func keptDrafts(run runID: String) -> [String: SecretText] { keptDrafts[runID] ?? [:] }

    func setDraft(_ text: String) {
        guard phase == .open else { return }
        state.setDraft(SecretText(text))
    }

    func submit(_ button: ASLResponseButton) {
        guard phase == .open else { return }
        if let effect = state.submit(button, mint: mint) { perform(effect) }
    }

    func move(by delta: Int) {
        guard phase == .open else { return }
        if let effect = state.move(by: delta) { perform(effect) }
    }

    private func reset() {
        openSeq += 1
        state = ASLResponseState()
        phase = .idle
        answering = nil
        openRun = ""
    }

    private func keepDrafts() {
        // A closed question's drafts were offered to copy; its run moved.
        guard phase == .open, !openRun.isEmpty, !state.closed else { return }
        let drafts = state.keptDrafts
        keptDrafts[openRun] = drafts.isEmpty ? nil : drafts
    }

    /// What the menu says about a submission that answered after its form
    /// was gone. It names the run, never the answer.
    static func lateNotice(label: String, _ result: Result<ASLOperation, ASLRequestError>) -> String {
        let run = label.isEmpty ? "the run" : label
        switch result {
        case let .success(operation) where ASLResponse.answered(operation.status):
            return "The answer to \(run) was \(ASLResponse.operationState(operation.status))"
        case let .success(operation):
            return "The answer to \(run) was not taken. \(ASLResponse.notTakenText(operation.status))"
        case let .failure(error) where ASLRefusal.isStale(error):
            return "The answer to \(run) was not applied: the run changed since it was selected"
        case let .failure(error):
            return "The answer to \(run) did not complete. \(ASLRefusal.text(error))"
        }
    }

    private func snapshotLoaded(seq: Int, target: ASLAnswerTarget, _ result: Result<ASLResult, ASLRequestError>) {
        guard seq == openSeq, phase == .loading else { return }
        switch result {
        case let .failure(error):
            Self.logger.notice("asl_snapshot for run \(target.runID, privacy: .public): \(error.description, privacy: .public)")
            switch error {
            case .notRunning, .unsupported, .refused, .transport: phase = .refused(ASLRefusal.snapshotText(error))
            }
        case let .success(result):
            let rows = result.snapshot?.rows ?? []
            guard let row = target.row(in: rows) else {
                if !target.runID.isEmpty { keptDrafts[target.runID] = nil }
                phase = .refused("This run is no longer waiting on an answer")
                return
            }
            let view = ASLView.of(status: result.status, meta: result.meta, hasRows: !rows.isEmpty)
            switch ASLResponseState.open(row: row, view: view, status: result.status) {
            case let .refused(reason):
                phase = .refused(reason)
            case .opened(var opened, let effect):
                opened.restore(drafts: keptDrafts[row.runID] ?? [:])
                keptDrafts[row.runID] = nil
                state = opened
                openRun = row.runID
                phase = .open
                perform(effect)
            }
        }
    }

    private func perform(_ effect: ASLPanelEffect) {
        let service = self.service
        switch effect {
        case let .fetch(seq, planDir, questionID):
            runner.run({ service.question(planDir: planDir, questionID: questionID) }) { [weak self] result in
                MainActor.assumeIsolated {
                    guard let self, self.phase == .open else { return }
                    if case let .failure(error) = result {
                        Self.logger.notice("asl_question \(questionID, privacy: .public): \(error.description, privacy: .public)")
                    }
                    if let next = self.state.questionLoaded(seq: seq, result) { self.perform(next) }
                }
            }
        case let .act(seq, params):
            // The description is body-free: method, run, question, operation.
            Self.logger.notice("asl_action \(params.description, privacy: .public)")
            let open = openSeq
            let label = state.target.label
            let answerSent = onAnswerSent
            // Capture this with the submission, including for a late result.
            // A live reply closes one question; a paused reply resumes the run.
            let hasRemainingQuestions = state.kind == .live
                && state.questionIDs.contains { $0 != params.questionID }
            runner.run({ service.act(params) }) { [weak self] result in
                MainActor.assumeIsolated {
                    switch result {
                    case let .success(operation):
                        Self.logger.notice("asl_action \(params.operationID, privacy: .public): \(operation.status, privacy: .public)")
                    case let .failure(error):
                        Self.logger.notice("asl_action \(params.operationID, privacy: .public): \(error.description, privacy: .public)")
                    }
                    guard let self else { return }
                    let isCurrent = open == self.openSeq && self.phase == .open
                    let next = isCurrent ? self.state.actionFinished(seq: seq, result) : nil
                    if case let .success(operation) = result, ASLResponse.answered(operation.status) {
                        answerSent(params.runID, isCurrent, hasRemainingQuestions)
                    }
                    guard open == self.openSeq else {
                        if !isCurrent { self.lateResult(params, label: label, result) }
                        return
                    }
                    guard self.phase == .open else { return }
                    if let next { self.perform(next) }
                }
            }
        case .questionClosed:
            // The run moved: drafts kept from earlier panels no longer apply.
            keptDrafts[openRun] = nil
        case let .close(notice):
            // Answered: its kept drafts no longer apply.
            keptDrafts[openRun] = nil
            reset()
            onClose(notice)
        }
    }

    /// A submission whose form was closed while it was on its way. Nothing
    /// is resent; the operator is told, and a draft it answered is dropped.
    private func lateResult(_ params: ASLRequestParams, label: String, _ result: Result<ASLOperation, ASLRequestError>) {
        switch result {
        case let .success(operation) where ASLResponse.answered(operation.status):
            keptDrafts[params.runID]?[params.questionID] = nil
            if keptDrafts[params.runID]?.isEmpty == true { keptDrafts[params.runID] = nil }
        case let .failure(error) where ASLRefusal.isStale(error):
            keptDrafts[params.runID] = nil
        case .success, .failure:
            break
        }
        onLateResult(Self.lateNotice(label: label, result))
    }
}
