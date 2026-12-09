import Foundation

extension ASLResponseState {
    // MARK: Submitting

    /// Whether `button` may be pressed now.
    func canSubmit(_ button: ASLResponseButton) -> Bool {
        disabledReason(button) == nil
    }

    /// Why `button` may not be pressed now, in a few words for its tooltip
    /// and the caption under the reply; nil when it may.
    func disabledReason(_ button: ASLResponseButton) -> String? {
        if !active { return "Loading…" }
        if closed { return ASLRefusal.questionClosed }
        if inFlight { return "Submitting…" }
        if fetching { return reauthorize ? "Re-authorizing…" : "Loading…" }
        if loadFailed { return "Load the question again first" }
        if reauthorize { return "Re-authorizing…" }
        if button.needsText, draft.isBlank { return "Type a reply" }
        return nil
    }

    /// `submitASLResponse`: refuses a double submit, a submit while the
    /// token is being re-minted, and a blank answer; otherwise mints or
    /// reuses the operation ID and returns the action to send.
    mutating func submit(_ button: ASLResponseButton, mint: () -> String = ASLResponse.newOperationID) -> ASLPanelEffect? {
        guard active, !inFlight else { return nil }
        if closed {
            note(ASLRefusal.questionClosed, .error)
            return nil
        }
        if loadFailed {
            note("the question could not be loaded: load it again before answering", .error)
            return nil
        }
        if reauthorize {
            note("the previous answer was accepted: this question is still being re-authorized", .info)
            return nil
        }
        let text = draft
        if button.needsText, text.isBlank {
            // Nothing went wrong: the reply is still to be typed.
            note("The answer is empty: type a reply before submitting", .info)
            return nil
        }
        if pending.operationID.isEmpty || pending.method != button.method || pending.resolution != button.resolution {
            pending = ASLPendingSubmission(operationID: mint(), method: button.method, resolution: button.resolution,
                                           text: button.needsText ? text : nil)
        } else if button.needsText, let sent = pending.text, sent != text {
            // Never a new ID behind the operator's back, and never other
            // words under the old one.
            note(retryCaption, .error)
            return nil
        }
        var params = ASLRequestParams(
            method: button.method,
            planDir: target.planDir,
            rowID: target.rowID,
            runID: target.runID,
            questionID: target.questionID,
            operationID: pending.operationID,
            actionToken: target.actionToken,
            resolution: button.resolution
        )
        if button.needsText { params.text = text }
        inFlight = true
        actionSeq += 1
        status = "submitting"
        notice = ""
        return .act(seq: actionSeq, params)
    }

    /// The caption under a reply locked for its retry, naming the button
    /// that sends it again.
    var retryCaption: String {
        let button = ASLResponse.buttons(kind).first(where: \.needsText)?.label ?? "Reply"
        return "\(button) sends the answer as first submitted"
    }

    /// `handleASLActionDone`. A refusal that means the run moved closes the
    /// question in place; any other failure keeps it, with its pending operation ID, so a
    /// manual retry of the same call replays rather than repeats.
    mutating func actionFinished(seq: Int, _ result: Result<ASLOperation, ASLRequestError>) -> ASLPanelEffect? {
        guard active, seq == actionSeq else { return nil }
        inFlight = false
        switch result {
        case let .failure(error):
            if ASLRefusal.isStale(error) { return invalidate() }
            status = "failed"
            note(ASLRefusal.text(error), .error)
            return nil
        case let .success(operation) where ASLResponse.answered(operation.status):
            status = ASLResponse.operationState(operation.status)
            return advance()
        case let .success(operation):
            // Not taken: the question stays, with its draft. A receipt that
            // is final for this operation takes a new one next time; one the
            // app cannot read is replayed under the same.
            status = "failed"
            if operation.status == ASLOperationStatus.rejected || operation.status == ASLOperationStatus.expired
                || operation.status == ASLOperationStatus.superseded {
                pending = ASLPendingSubmission()
            }
            note(ASLResponse.notTakenText(operation.status), .error)
            return nil
        }
    }

    /// `advanceASLResponse`: drops the answered question's draft and moves to
    /// a question still open in the captured set. A resume closes the form,
    /// because the run it resumed is no longer paused. Either way the
    /// operator is told the answer went through.
    private mutating func advance() -> ASLPanelEffect {
        let answeredID = target.questionID
        drafts[answeredID] = nil
        unresolved[answeredID] = nil
        pending = ASLPendingSubmission()
        let remaining = questionIDs.filter { $0 != answeredID }
        if kind == .paused || remaining.isEmpty {
            let run = target.label.isEmpty ? "the run" : target.label
            let notice = "The answer to \(run) was \(status)"
            self = ASLResponseState()
            return .close(notice: notice)
        }
        answered += 1
        questionIDs = remaining
        questionIndex = min(max(questionIndex, 0), remaining.count - 1)
        target.questionID = remaining[questionIndex]
        reauthorize = true
        resumePending()
        let effect = startFetch()
        let (index, total) = position
        note("Answer sent — question \(index) of \(total)", .info)
        return effect
    }

    /// `invalidateASLResponse`: the run moved. The submission is not retried
    /// under a fresh token; the operator re-selects deliberately. The form
    /// stays, so what they typed is not lost.
    mutating func invalidate() -> ASLPanelEffect {
        closeQuestion(ASLRefusal.targetChanged)
        return .questionClosed
    }

    /// A companion snapshot no longer lists the run as waiting: its question
    /// was answered elsewhere, or the run moved on. An answer on its way is
    /// left to report its own outcome.
    mutating func observe(listed: Bool) -> ASLPanelEffect? {
        guard active, !closed, !inFlight, !listed else { return nil }
        closeQuestion(ASLRefusal.questionClosed)
        return .questionClosed
    }

    private mutating func closeQuestion(_ text: String) {
        closed = true
        fetching = false
        fetchSeq += 1
        reauthorize = false
        pending = ASLPendingSubmission()
        unresolved = [:]
        status = ""
        note(text, .error)
    }
}
