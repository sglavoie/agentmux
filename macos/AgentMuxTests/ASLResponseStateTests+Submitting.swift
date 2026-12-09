import XCTest
@testable import AgentMux

extension ASLResponseStateTests {
    // MARK: Submitting (ported from tui/asl_response_test.go)

    func testLiveReplySubmitsCapturedTarget() {
        var state = opened()
        XCTAssertEqual(state.kind, .live)
        XCTAssertEqual(state.body.reveal(), "Should the migration run first?")
        state.setDraft("after the cutover")
        let sent = params(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(sent?.method, ASLMethod.questionReply)
        XCTAssertEqual(sent?.questionID, "q-api-1")
        XCTAssertEqual(sent?.rowID, "row-reply")
        XCTAssertEqual(sent?.runID, "run-reply")
        XCTAssertEqual(sent?.actionToken, "token-reply")
        XCTAssertEqual(sent?.operationID, "op-1")
        XCTAssertEqual(sent?.text.reveal(), "after the cutover")
        XCTAssertTrue(state.inFlight)
        XCTAssertEqual(state.status, "submitting")
    }

    func testContinueAndPauseNeedNoAnswer() {
        for (index, resolution) in [(1, "continue"), (2, "pause")] {
            var state = opened()
            let sent = params(state.submit(state.buttons[index], mint: mint))
            XCTAssertEqual(sent?.method, ASLMethod.questionResolve)
            XCTAssertEqual(sent?.resolution, resolution)
            XCTAssertEqual(sent?.text, SecretText(), "an answerless closure carries no text")
        }
    }

    func testBlankAnswerIsRefused() {
        var state = opened()
        state.setDraft("  \n ")
        XCTAssertFalse(state.canSubmit(state.buttons[0]))
        XCTAssertNil(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(state.notice, "The answer is empty: type a reply before submitting")
        XCTAssertEqual(state.noticeKind, .info, "a reply still to be typed is no error")
        XCTAssertFalse(state.inFlight)
        XCTAssertTrue(state.canSubmit(state.buttons[1]), "Continue needs no answer")
    }

    func testPausedRunOffersOnlyReplyAndResume() {
        var state = opened(ASLFixtures.pausedRow(), body: "The run paused: proceed?")
        XCTAssertEqual(state.kind, .paused)
        XCTAssertEqual(state.buttons.map(\.label), ["Reply and Resume"])
        state.setDraft("proceed with the migration")
        let effect = state.submit(state.buttons[0], mint: mint)
        guard case let .act(seq, sent) = effect else { return XCTFail("no submission: \(String(describing: effect))") }
        XCTAssertEqual(sent.method, ASLMethod.runResume)
        XCTAssertEqual(sent.text.reveal(), "proceed with the migration")
        let after = state.actionFinished(seq: seq, .success(ASLOperation(operationID: sent.operationID, status: "accepted")))
        XCTAssertEqual(after, .close(notice: "The answer to web was accepted"), "a resume closes the form and says so")
        XCTAssertFalse(state.active)
        XCTAssertTrue(state.drafts.isEmpty)
    }

    func testRetryCaptionNamesTheButtonThatSendsTheAnswerAgain() {
        XCTAssertEqual(opened().retryCaption, "Reply sends the answer as first submitted")
        XCTAssertEqual(opened(ASLFixtures.pausedRow()).retryCaption, "Reply and Resume sends the answer as first submitted")
    }

    func testATooOldDaemonIsSentToRestartDaemon() {
        XCTAssertTrue(ASLRefusal.text(.unsupported).hasSuffix(MenuBuilder.restartHint),
                      "the menu offers Restart Daemon only beside a notice that names it")
    }

    func testNavigatesQuestionsAndFetchesEachBodySeparately() {
        var state = opened()
        state.setDraft("draft for one")
        let effect = state.move(by: 1)
        XCTAssertEqual(effect, .fetch(seq: 2, planDir: "/tmp/plans/api", questionID: "q-api-2"))
        XCTAssertEqual(state.target.questionID, "q-api-2")
        XCTAssertEqual(state.body, SecretText(), "the first body is not reused")
        XCTAssertEqual(state.target.actionToken, "token-reply", "navigation keeps the captured token")
        XCTAssertEqual(state.drafts["q-api-1"]?.reveal(), "draft for one")
        XCTAssertEqual(state.draft, SecretText())
        XCTAssertNil(state.move(by: 1), "the last question has no next")
        XCTAssertEqual(state.move(by: -1), .fetch(seq: 3, planDir: "/tmp/plans/api", questionID: "q-api-1"))
        XCTAssertEqual(state.draft.reveal(), "draft for one")
    }

    func testMovingDropsThePendingOperation() {
        var state = opened()
        state.setDraft("x")
        guard case let .act(seq, _) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
        XCTAssertNil(state.actionFinished(seq: seq, .failure(.transport("timed out"))))
        XCTAssertNil(state.move(by: 0))
        _ = state.move(by: 1)
        XCTAssertEqual(state.pending, ASLPendingSubmission())
    }

    func testSubmitsTwoQuestionsEndToEnd() {
        let row = ASLFixtures.replyRow()
        var state = opened(row)
        state.setDraft("answer for one")
        guard case let .act(seq1, first) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no first submission") }

        let advance = state.actionFinished(seq: seq1, .success(ASLOperation(operationID: first.operationID, status: "accepted")))
        guard case let .fetch(fetchSeq, _, questionID) = advance else { return XCTFail("did not advance: \(String(describing: advance))") }
        XCTAssertEqual(questionID, "q-api-2")
        XCTAssertTrue(state.active, "a captured question is still open")
        XCTAssertNil(state.drafts["q-api-1"], "the answered draft is dropped")
        XCTAssertEqual(state.questionIDs, ["q-api-2"])
        XCTAssertTrue(state.reauthorize)
        XCTAssertEqual(state.notice, "Answer sent — question 2 of 2")
        XCTAssertEqual(state.noticeKind, .info)
        XCTAssertTrue(state.position == (2, 2), "the answered question still counts")

        state.setDraft("answer for two")
        XCTAssertNil(state.submit(state.buttons[0], mint: mint), "nothing is sent before the token is re-minted")
        XCTAssertEqual(state.notice, "the previous answer was accepted: this question is still being re-authorized")
        XCTAssertEqual(state.noticeKind, .info)

        XCTAssertNil(state.questionLoaded(seq: fetchSeq, .success(ASLFixtures.body(row, "q-api-2", "Second?", token: "token-reply-2"))))
        XCTAssertFalse(state.reauthorize)
        XCTAssertEqual(state.target.actionToken, "token-reply-2")

        guard case let .act(seq2, second) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no second submission") }
        XCTAssertEqual(second.questionID, "q-api-2")
        XCTAssertEqual(second.actionToken, "token-reply-2")
        XCTAssertEqual(second.text.reveal(), "answer for two")
        XCTAssertNotEqual(first.operationID, second.operationID)

        XCTAssertEqual(state.actionFinished(seq: seq2, .success(ASLOperation(status: "accepted"))),
                       .close(notice: "The answer to api migration was accepted"))
        XCTAssertEqual(state, ASLResponseState(), "the form is cleared after its last question")
    }

    func testReauthorizingFetchWithoutATokenClosesTheQuestion() {
        let row = ASLFixtures.replyRow()
        var state = opened(row)
        state.setDraft("one")
        guard case let .act(seq, _) = state.submit(state.buttons[0], mint: mint),
              case let .fetch(fetchSeq, _, _) = state.actionFinished(seq: seq, .success(ASLOperation(status: "accepted"))) else {
            return XCTFail("did not advance")
        }
        XCTAssertEqual(state.questionLoaded(seq: fetchSeq, .success(ASLFixtures.body(row, "q-api-2", "Second?"))),
                       .questionClosed)
        XCTAssertTrue(state.closed)
        XCTAssertNil(state.submit(state.buttons[1], mint: mint))
    }

    func testDoubleSubmitIsRefusedWhileInFlight() {
        var state = opened()
        state.setDraft("an answer")
        XCTAssertNotNil(state.submit(state.buttons[0], mint: mint))
        let seq = state.actionSeq
        XCTAssertNil(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(state.actionSeq, seq, "the refused submission did not advance the sequence")
        XCTAssertFalse(state.canSubmit(state.buttons[0]))
    }

    func testRetryReusesTheOperationIDForTheSameCall() {
        var state = opened()
        state.setDraft("an answer")
        guard case let .act(seq, first) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }

        // A timeout leaves the outcome unknown: the form stays, says so, and
        // does not retry on its own.
        XCTAssertNil(state.actionFinished(seq: seq, .failure(.transport("read timed out"))))
        XCTAssertTrue(state.active)
        XCTAssertEqual(state.status, "failed")
        XCTAssertEqual(state.notice, "The action did not complete; its outcome is unknown and it was not retried")
        XCTAssertEqual(state.noticeKind, .error)
        XCTAssertEqual(state.draft.reveal(), "an answer", "the draft survives an ambiguous outcome")

        let retry = params(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(retry?.operationID, first.operationID, "a manual retry of the same call reuses the ID")

        state.inFlight = false
        let other = params(state.submit(state.buttons[1], mint: mint))
        XCTAssertNotEqual(other?.operationID, first.operationID, "another closure is another call")
        XCTAssertEqual(state.pending.method, ASLMethod.questionResolve)
        XCTAssertEqual(state.pending.resolution, "continue")

        state.inFlight = false
        let pause = params(state.submit(state.buttons[2], mint: mint))
        XCTAssertNotEqual(pause?.operationID, other?.operationID, "another resolution is another call")
    }

    func testAReceiptThatDidNotTakeTheAnswerKeepsTheQuestionAndItsDraft() {
        for (status, sentence, sameID) in [("rejected", "The run refused the answer", false),
                                           ("superseded", "Another answer reached the run first", false),
                                           ("expired", "The answer expired before the run took it", false),
                                           ("", "The run did not say it took the answer", true)] {
            var state = opened()
            state.setDraft("an answer")
            guard case let .act(seq, first) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
            XCTAssertNil(state.actionFinished(seq: seq, .success(ASLOperation(operationID: first.operationID, status: status))), status)
            XCTAssertTrue(state.active, status)
            XCTAssertEqual(state.status, "failed", status)
            XCTAssertEqual(state.notice, sentence, status)
            XCTAssertEqual(state.noticeKind, .error, status)
            XCTAssertEqual(state.draft.reveal(), "an answer", status)
            let again = params(state.submit(state.buttons[0], mint: mint))
            XCTAssertEqual(again?.operationID == first.operationID, sameID, status)
        }
        XCTAssertTrue(ASLResponse.answered("accepted"))
        XCTAssertTrue(ASLResponse.answered("consumed"))
        XCTAssertFalse(ASLResponse.answered("submitting"))
    }

    func testStaleRefusalsCloseTheQuestionAndKeepTheDraft() {
        var state = opened()
        state.setDraft("x")
        guard case let .act(seq, _) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
        XCTAssertEqual(state.actionFinished(seq: seq, .failure(.refused("stale-action-token: token expired"))),
                       .questionClosed)
        XCTAssertTrue(state.closed)
        XCTAssertFalse(state.inFlight)
        XCTAssertEqual(state.draft.reveal(), "x", "the draft is kept to copy")
        XCTAssertEqual(state.notice, ASLRefusal.targetChanged)
        XCTAssertTrue(state.notice.hasPrefix("This question is no longer open"))
        XCTAssertEqual(state.noticeKind, .error)
        XCTAssertEqual(state.disabledReason(state.buttons[0]), ASLRefusal.questionClosed)
        XCTAssertNil(state.submit(state.buttons[0], mint: mint), "nothing is sent from a closed question")
        XCTAssertNil(state.move(by: 1))

        var fetching = opened()
        let effect = fetching.move(by: 1)
        guard case let .fetch(fetchSeq, _, _) = effect else { return XCTFail("no fetch") }
        XCTAssertEqual(fetching.questionLoaded(seq: fetchSeq, .failure(.refused("no-open-question: gone"))),
                       .questionClosed)
    }

    func testARetryAfterAnUnknownOutcomeSendsTheFirstWords() {
        var state = opened()
        state.setDraft("first words")
        guard case let .act(seq, first) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
        XCTAssertFalse(state.draftLocked, "the reply is not locked while it is on its way")
        XCTAssertNil(state.actionFinished(seq: seq, .failure(.transport("read timed out"))))
        XCTAssertTrue(state.draftLocked, "ASL replays a reused ID without reading the text again")

        state.setDraft("edited words")
        XCTAssertEqual(state.draft.reveal(), "first words", "the reply cannot be edited for the retry")

        // Even a draft that changed some other way never goes under the old ID.
        state.drafts[state.target.questionID] = "edited words"
        XCTAssertNil(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(state.notice, "Reply sends the answer as first submitted")
        XCTAssertEqual(state.pending.operationID, first.operationID, "no new ID is minted silently")

        state.drafts[state.target.questionID] = "first words"
        let retry = params(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(retry?.operationID, first.operationID)
        XCTAssertEqual(retry?.text.reveal(), "first words")
    }

    func testARetryAfterNavigatingAwayAndBackKeepsTheFirstSubmission() {
        let row = ASLFixtures.replyRow()
        var state = opened(row)
        func load(_ effect: ASLPanelEffect?) {
            guard case let .fetch(seq, _, questionID) = effect else { return XCTFail("no fetch: \(String(describing: effect))") }
            XCTAssertNil(state.questionLoaded(seq: seq, .success(ASLFixtures.body(row, questionID, "?"))))
        }
        state.setDraft("first words")
        guard case let .act(seq, first) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
        XCTAssertNil(state.actionFinished(seq: seq, .failure(.transport("read timed out"))))
        XCTAssertTrue(state.draftLocked)

        load(state.move(by: 1))
        XCTAssertEqual(state.target.questionID, "q-api-2")
        XCTAssertFalse(state.draftLocked, "the other question has nothing to retry")
        state.setDraft("second words")
        XCTAssertEqual(state.draft.reveal(), "second words")

        load(state.move(by: -1))
        XCTAssertEqual(state.target.questionID, "q-api-1")
        XCTAssertTrue(state.draftLocked, "the unknown outcome travels with its question")
        state.setDraft("changed words")
        XCTAssertEqual(state.draft.reveal(), "first words")

        // A draft changed some other way is refused without losing the ID.
        state.drafts["q-api-1"] = "changed words"
        XCTAssertNil(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(state.notice, "Reply sends the answer as first submitted")
        XCTAssertEqual(state.pending.operationID, first.operationID, "no new ID is minted silently")

        state.drafts["q-api-1"] = "first words"
        let retry = params(state.submit(state.buttons[0], mint: mint))
        XCTAssertEqual(retry?.operationID, first.operationID)
        XCTAssertEqual(retry?.text.reveal(), "first words")
        XCTAssertEqual(minted, 1)
    }

    func testASnapshotWithoutTheRunClosesTheQuestion() {
        var state = opened()
        state.setDraft("typed")
        XCTAssertNil(state.observe(listed: true))
        XCTAssertFalse(state.closed)
        XCTAssertEqual(state.observe(listed: false), .questionClosed)
        XCTAssertEqual(state.notice, "This question is no longer open")
        XCTAssertEqual(state.draft.reveal(), "typed")
        XCTAssertNil(state.observe(listed: false), "closed once")

        var sending = opened()
        sending.setDraft("on its way")
        XCTAssertNotNil(sending.submit(sending.buttons[0], mint: mint))
        XCTAssertNil(sending.observe(listed: false), "an answer on its way reports its own outcome")
        XCTAssertFalse(sending.closed)
    }

    func testFaultRefusalKeepsTheFormWithItsSentence() {
        var state = opened()
        state.setDraft("x")
        guard case let .act(seq, _) = state.submit(state.buttons[0], mint: mint) else { return XCTFail("no submission") }
        XCTAssertNil(state.actionFinished(seq: seq, .failure(.refused("mutation-failed: disk full while writing \"x\""))))
        XCTAssertTrue(state.active)
        XCTAssertEqual(state.notice, "agent-session-loop could not record the action; nothing was applied")
    }

    func testABodyForAnotherQuestionClosesTheQuestion() {
        let row = ASLFixtures.replyRow()
        guard case let .opened(start, .fetch(seq, _, _)) = ASLResponseState.open(row: row, view: .live, status: ASLFixtures.liveStatus) else {
            return XCTFail("the form did not open")
        }
        var state = start
        XCTAssertEqual(state.questionLoaded(seq: seq, .success(ASLFixtures.body(row, "q-other", "?"))),
                       .questionClosed)

        var otherPlan = ASLFixtures.body(row, "q-api-1", "?")
        otherPlan.planDir = "/tmp/plans/elsewhere"
        XCTAssertFalse(ASLResponse.bodyMatches(otherPlan, target: start.target))
        XCTAssertTrue(ASLResponse.bodyMatches(ASLQuestionBody(), target: start.target), "an empty side is not a mismatch")
    }

    func testLateRepliesAreIgnored() {
        let row = ASLFixtures.replyRow()
        guard case let .opened(start, .fetch(seq, _, _)) = ASLResponseState.open(row: row, view: .live, status: ASLFixtures.liveStatus) else {
            return XCTFail("the form did not open")
        }
        var state = start
        _ = state.move(by: 1)
        XCTAssertNil(state.questionLoaded(seq: seq, .success(ASLFixtures.body(row, "q-api-1", "First?"))))
        XCTAssertTrue(state.fetching, "the earlier fetch's reply did not land")
        XCTAssertEqual(state.body, SecretText())

        var closed = ASLResponseState()
        XCTAssertNil(closed.actionFinished(seq: 0, .success(ASLOperation())))
        XCTAssertNil(closed.questionLoaded(seq: 0, .success(ASLQuestionBody())))
    }
}
