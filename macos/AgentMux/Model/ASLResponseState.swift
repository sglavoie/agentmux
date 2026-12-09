import Foundation

/// `asl.ResponseState`: everything the panel's form owns. It is replaced
/// wholesale on close, on the last closure, and on a moved target, so the
/// question body and every draft go in one assignment rather than a
/// checklist a later field can fall off. Its descriptions and mirror are
/// body-free.
struct ASLResponseState: Equatable, CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    var active = false
    var kind = ASLResponseKind.live
    var target = ASLActionTarget()
    var contextKind = ""
    var askedAt = ""
    var questionIDs: [String] = []
    var questionIndex = 0
    var body = SecretText()
    var bodyBytes = 0
    var drafts: [String: SecretText] = [:]
    var fetching = false
    var fetchSeq = 0
    /// The last fetch failed, so there is no body to answer; Load Again
    /// fetches it again.
    var loadFailed = false
    var buttons: [ASLResponseButton] = []
    var pending = ASLPendingSubmission()
    /// Submissions whose outcome is unknown, kept by question while the form
    /// is on another one, so returning to a question retries under its first
    /// operation ID and words rather than minting another.
    var unresolved: [String: ASLPendingSubmission] = [:]
    /// The previous closure spent the captured token; the next fetch re-mints
    /// it, and nothing may be submitted until it has.
    var reauthorize = false
    var inFlight = false
    var actionSeq = 0
    var status = ""
    var notice = ""
    /// How the notice is shown; it means nothing while there is none.
    var noticeKind = PanelNoticeKind.info
    /// The question was answered elsewhere or the run moved. The form stays,
    /// with its draft, so the operator can copy what they typed; nothing may
    /// be submitted from it.
    var closed = false
    /// The questions this form has already answered, so the numbering stays
    /// that of the whole set as answered ones leave it.
    var answered = 0

    init() {}

    var description: String {
        "ASLResponseState{active:\(active) kind:\(kind) row:\(target.rowID) question:\(target.questionID) bodyBytes:\(bodyBytes) drafts:\(drafts.count) status:\(status)}"
    }

    var debugDescription: String { description }

    var customMirror: Mirror {
        Mirror(self, children: [
            "active": active, "kind": kind, "row": target.rowID, "question": target.questionID,
            "bodyBytes": bodyBytes, "drafts": drafts.count, "status": status,
        ], displayStyle: .struct)
    }

    mutating func note(_ text: String, _ kind: PanelNoticeKind) {
        notice = text
        noticeKind = kind
    }

    // MARK: Opening

    enum Opening: Equatable {
        case opened(ASLResponseState, ASLPanelEffect)
        /// The fixed sentence saying why the form may not open.
        case refused(String)
    }

    /// `openASLResponse`: binds a form to `row` and asks for the selected
    /// question's body. Only that one body is fetched; the other IDs travel
    /// as metadata and are fetched as the operator moves to them.
    static func open(row: ASLRow, view: ASLView, status: ASLStatus) -> Opening {
        let kind = ASLResponse.kind(for: row)
        if let refusal = ASLResponse.refusal(row: row, method: ASLResponse.gateMethod(kind), view: view, status: status) {
            return .refused(refusal)
        }
        var state = ASLResponseState()
        state.active = true
        state.kind = kind
        state.target = ASLActionTarget(rowID: row.rowID, planDir: row.planDir, runID: row.runID,
                                       actionToken: row.actionToken, label: row.displayLabel)
        state.questionIDs = ASLResponse.questionIDs(row)
        state.buttons = ASLResponse.buttons(kind)
        if let question = row.question {
            state.contextKind = question.contextKind
            state.askedAt = question.askedAt
            if let index = state.questionIDs.firstIndex(of: question.questionID) {
                state.questionIndex = index
            }
        }
        if !state.questionIDs.isEmpty {
            state.target.questionID = state.questionIDs[state.questionIndex]
        }
        let effect = state.startFetch()
        return .opened(state, effect)
    }

    // MARK: Drafts

    /// The answer typed for the question the form is bound to now.
    var draft: SecretText { drafts[target.questionID] ?? SecretText() }

    /// Stores the answer under the current question's own ID, so moving away
    /// never discards a half-written answer. Locked after an answer whose
    /// outcome is unknown: its retry reuses the operation ID, and the bridge
    /// would replay the first outcome without ever reading edited words.
    mutating func setDraft(_ text: SecretText) {
        guard !draftLocked else { return }
        drafts[target.questionID] = text
    }

    /// An answer failed with its operation ID kept for a retry, so the reply
    /// can no longer be edited.
    var draftLocked: Bool { status == "failed" && pending.text != nil }

    /// "question 2 of 3", counting the questions already answered here.
    var position: (index: Int, total: Int) {
        (answered + questionIndex + 1, answered + questionIDs.count)
    }

    /// The drafts worth keeping when the panel closes before they are sent.
    var keptDrafts: [String: SecretText] { drafts.filter { !$0.value.isBlank } }

    /// Puts back drafts kept from an earlier panel on this run, for the
    /// questions it still has open; the others were answered or moved.
    mutating func restore(drafts kept: [String: SecretText]) {
        for (questionID, text) in kept where questionIDs.contains(questionID) && drafts[questionID] == nil {
            drafts[questionID] = text
        }
    }

    // MARK: Fetching

    mutating func startFetch() -> ASLPanelEffect {
        fetchSeq += 1
        fetching = true
        loadFailed = false
        body = SecretText()
        bodyBytes = 0
        notice = ""
        return .fetch(seq: fetchSeq, planDir: target.planDir, questionID: target.questionID)
    }

    /// `handleASLQuestionLoaded`. A reply for an earlier fetch is ignored.
    mutating func questionLoaded(seq: Int, _ result: Result<ASLQuestionBody, ASLRequestError>) -> ASLPanelEffect? {
        guard active, seq == fetchSeq else { return nil }
        fetching = false
        let loaded: ASLQuestionBody
        switch result {
        case let .failure(error):
            if ASLRefusal.isStale(error) { return invalidate() }
            loadFailed = true
            note(ASLRefusal.readText(error), .error)
            return nil
        case let .success(value):
            loaded = value
        }
        guard ASLResponse.bodyMatches(loaded, target: target) else { return invalidate() }
        if reauthorize {
            // The previous closure changed what the run's token fingerprints;
            // the fetch that proved this question is still open re-mints it.
            guard !loaded.actionToken.isEmpty else { return invalidate() }
            target.actionToken = loaded.actionToken
            reauthorize = false
        }
        body = loaded.body
        bodyBytes = loaded.bodyBytes
        if !loaded.contextKind.isEmpty { contextKind = loaded.contextKind }
        return nil
    }

    /// Load Again: fetches the body whose fetch failed. A re-authorizing
    /// fetch that failed re-mints the token this way too, so its buttons do
    /// not stay disabled.
    mutating func reload() -> ASLPanelEffect? {
        guard active, !closed, loadFailed, !fetching, !inFlight else { return nil }
        return startFetch()
    }

    // MARK: Navigating

    /// `moveASLQuestion`: walks the captured question set; each body is
    /// fetched on its own.
    mutating func move(by delta: Int) -> ASLPanelEffect? {
        guard questionIDs.count > 1, !inFlight, !closed else { return nil }
        let next = min(max(questionIndex + delta, 0), questionIDs.count - 1)
        guard next != questionIndex else { return nil }
        if status == "failed", !pending.operationID.isEmpty {
            unresolved[target.questionID] = pending
        }
        questionIndex = next
        target.questionID = questionIDs[next]
        resumePending()
        return startFetch()
    }

    /// Takes up the current question's submission whose outcome is unknown,
    /// if it has one, or starts it clean.
    mutating func resumePending() {
        if let kept = unresolved.removeValue(forKey: target.questionID) {
            pending = kept
            status = "failed"
        } else {
            pending = ASLPendingSubmission()
            status = ""
        }
    }
}
