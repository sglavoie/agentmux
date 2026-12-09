import XCTest
@testable import AgentMux

extension ASLResponseStateTests {
    // MARK: Privacy

    func testRedactsBodiesAndDraftsInEveryFormatting() {
        var state = opened(body: "Should the migration run first?")
        state.setDraft("confidential-answer")
        var dumped = ""
        dump(state, to: &dumped)
        var dumpedDrafts = ""
        dump(state.drafts, to: &dumpedDrafts)
        let renderings = [
            String(describing: state), String(reflecting: state), "\(state)", dumped, dumpedDrafts,
            String(describing: state.drafts), String(describing: state.body), "\(state.draft)",
            String(reflecting: state.body), String(describing: ASLFixtures.body(ASLFixtures.replyRow(), "q", "Should the migration run first?")),
        ]
        for rendering in renderings {
            XCTAssertFalse(rendering.contains("confidential-answer"), rendering)
            XCTAssertFalse(rendering.contains("Should the migration"), rendering)
        }
        XCTAssertTrue(String(describing: state).contains("drafts:1"), "the body-free draft count survives")
        XCTAssertEqual(String(describing: state.body), "[redacted]")

        guard let sent = params(state.submit(state.buttons[0], mint: mint)) else { return XCTFail("no submission") }
        XCTAssertFalse(String(describing: sent).contains("confidential-answer"))
        XCTAssertFalse(String(describing: sent).contains("token-reply"), "the token is not described either")
        XCTAssertFalse(String(describing: ASLRequestError.refused("mutation-failed: confidential-answer")).contains("confidential-answer"))
    }

    func testClosingClearsTheBodyAndEveryDraft() {
        var state = opened()
        state.setDraft("secret answer text")
        _ = state.move(by: 1)
        state.setDraft("another")
        state = ASLResponseState()
        XCTAssertFalse(state.active)
        XCTAssertTrue(state.drafts.isEmpty)
        XCTAssertEqual(state.body, SecretText())
    }

    // MARK: Refusals (ported from tui/asl/refusal_test.go)

    /// `aslbridge.ErrorCodes`, in its declared order.
    private var declaredCodes: [String] { [
        "malformed-json", "invalid-request", "unsupported-protocol", "unknown-method", "frame-too-large",
        "internal-error", "mutation-failed", "invalid-plan", "no-active-run",
        "run-mismatch", "not-paused", "no-open-question", "question-mismatch", "stale-action-token",
        "action-not-permitted", "invalid-action", "empty-text", "question-body-too-large",
        "missing-question-body", "contract-set-mismatch", "stale-snapshot",
    ] }

    func testRefusalTextCoversEveryDeclaredErrorCode() {
        let generic = ASLRefusal.text(.refused("some-code-that-does-not-exist: detail"))
        XCTAssertEqual(generic, ASLRefusal.text(.transport("timed out")))
        for code in declaredCodes {
            let stale = ASLRefusal.staleCodes.contains(code)
            XCTAssertNotEqual(stale, ASLRefusal.errorCodes.contains(code), "\(code): exactly one of stale or error")
            let error = ASLRequestError.refused(code + ": drop the v1 column before the backfill lands")
            XCTAssertEqual(ASLRefusal.code(error), code)
            let text = ASLRefusal.text(error)
            XCTAssertFalse(text.contains("backfill"), "\(code) repeats the bridge message: \(text)")
            XCTAssertTrue(text.first?.isUppercase == true || text.hasPrefix("agent-session-loop"),
                          "\(code) starts a sentence: \(text)")
            if stale {
                XCTAssertTrue(ASLRefusal.isStale(error), code)
            } else {
                XCTAssertNotEqual(text, generic, "\(code) falls through to the generic sentence")
            }
        }
        XCTAssertEqual(ASLRefusal.staleCodes.union(ASLRefusal.errorCodes), Set(declaredCodes),
                       "every mapped code is declared")
        XCTAssertEqual(ASLRefusal.code(.refused("stale-snapshot")), "stale-snapshot", "a bare code is recovered")
        XCTAssertEqual(ASLRefusal.code(.transport("stale-snapshot: x")), "", "only a refusal carries a code")
    }

    func testEveryRowActionHasAnOperatorLabel() {
        let methods = [ASLMethod.questionReply, ASLMethod.questionResolve, ASLMethod.runResume,
                       ASLMethod.runStopAfterCurrent, ASLMethod.runAbort, ASLMethod.runRedirect]
        for method in methods {
            XCTAssertNotEqual(ASLRefusal.methodLabel(method), method)
        }
    }

    func testOperationStates() {
        XCTAssertEqual(ASLResponse.operationState("accepted"), "accepted")
        XCTAssertEqual(ASLResponse.operationState("consumed"), "consumed")
        XCTAssertEqual(ASLResponse.operationState("expired"), "expired")
        XCTAssertEqual(ASLResponse.operationState("rejected"), "failed")
        XCTAssertEqual(ASLResponse.operationState("superseded"), "failed")
        XCTAssertEqual(ASLResponse.operationState(""), "submitting")
    }

    func testOperationIDsAreUnique() {
        let a = ASLResponse.newOperationID()
        let b = ASLResponse.newOperationID()
        XCTAssertTrue(a.hasPrefix("amx-"))
        XCTAssertEqual(a.count, 4 + 32)
        XCTAssertNotEqual(a, b)
    }

    func testAnswerTargetFindsItsRow() {
        let rows = [ASLFixtures.replyRow(), ASLFixtures.pausedRow()]
        XCTAssertEqual(ASLAnswerTarget(runID: "run-paused").row(in: rows)?.rowID, "row-paused")
        XCTAssertNil(ASLAnswerTarget(runID: "run-gone", planDir: "/tmp/plans/api").row(in: rows), "the run ID decides")
        XCTAssertEqual(ASLAnswerTarget(planDir: "/tmp/plans/../plans/api").row(in: rows)?.rowID, "row-reply")
        XCTAssertNil(ASLAnswerTarget().row(in: rows))
    }
}
