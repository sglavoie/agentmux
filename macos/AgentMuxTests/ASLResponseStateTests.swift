import XCTest
@testable import AgentMux

/// Rows shaped like the Go response tests' fixtures (`tui/asl_response_test.go`).
enum ASLFixtures {
    static func replyRow() -> ASLRow {
        var row = ASLRow()
        row.rowID = "row-reply"
        row.planDir = "/tmp/plans/api"
        row.label = "api migration"
        row.runID = "run-reply"
        row.actionToken = "token-reply"
        row.actions = [ASLMethod.questionReply, ASLMethod.questionResolve]
        row.question = ASLRowQuestion(contextKind: "question", questionID: "q-api-1", unansweredCount: 2,
                                      questionIDs: ["q-api-1", "q-api-2"], askedAt: "2026-10-03T10:00:00Z")
        return row
    }

    static func pausedRow() -> ASLRow {
        var row = ASLRow()
        row.rowID = "row-paused"
        row.planDir = "/tmp/plans/web"
        row.runID = "run-paused"
        row.actionToken = "token-paused"
        row.actions = [ASLMethod.runResume]
        row.question = ASLRowQuestion(contextKind: "pause", questionID: "q-web-1", unansweredCount: 1, questionIDs: ["q-web-1"])
        return row
    }

    static let liveStatus = ASLStatus(available: true, mutationsEnabled: true)

    static func body(_ row: ASLRow, _ questionID: String, _ text: String, token: String = "") -> ASLQuestionBody {
        ASLQuestionBody(planDir: row.planDir, rowID: row.rowID, runID: row.runID, questionID: questionID,
                        contextKind: row.question?.contextKind ?? "", body: SecretText(text),
                        bodyBytes: text.utf8.count, actionToken: token)
    }
}

final class ASLResponseStateTests: XCTestCase {
    var minted = 0
    func mint() -> String {
        minted += 1
        return "op-\(minted)"
    }

    /// Opens a form on `row` and loads its first body.
    func opened(_ row: ASLRow = ASLFixtures.replyRow(), body: String = "Should the migration run first?") -> ASLResponseState {
        guard case let .opened(state, effect) = ASLResponseState.open(row: row, view: .live, status: ASLFixtures.liveStatus) else {
            XCTFail("the form did not open")
            return ASLResponseState()
        }
        var loaded = state
        guard case let .fetch(seq, _, questionID) = effect else {
            XCTFail("opening did not fetch a body: \(effect)")
            return state
        }
        XCTAssertNil(loaded.questionLoaded(seq: seq, .success(ASLFixtures.body(row, questionID, body))))
        return loaded
    }

    func params(_ effect: ASLPanelEffect?) -> ASLRequestParams? {
        guard case let .act(_, params) = effect else { return nil }
        return params
    }

    // MARK: Ported predicates

    func testButtonSets() {
        XCTAssertEqual(ASLResponse.buttons(.live).map(\.label), ["Reply", "Continue", "Pause"])
        XCTAssertEqual(ASLResponse.buttons(.live).map(\.method),
                       [ASLMethod.questionReply, ASLMethod.questionResolve, ASLMethod.questionResolve])
        XCTAssertEqual(ASLResponse.buttons(.live).map(\.resolution), ["", "continue", "pause"])
        XCTAssertEqual(ASLResponse.buttons(.live).map(\.needsText), [true, false, false])
        XCTAssertEqual(ASLResponse.buttons(.paused),
                       [ASLResponseButton(label: "Reply and Resume", method: ASLMethod.runResume, needsText: true)])
    }

    func testKindForAndGateMethod() {
        XCTAssertEqual(ASLResponse.kind(for: ASLFixtures.replyRow()), .live)
        XCTAssertEqual(ASLResponse.kind(for: ASLFixtures.pausedRow()), .paused)
        var neither = ASLFixtures.pausedRow()
        neither.actions = []
        XCTAssertEqual(ASLResponse.kind(for: neither), .paused, "the context kind breaks the tie")
        neither.question?.contextKind = "question"
        XCTAssertEqual(ASLResponse.kind(for: neither), .live)
        var both = ASLFixtures.replyRow()
        both.actions = [ASLMethod.runResume, ASLMethod.questionReply]
        XCTAssertEqual(ASLResponse.kind(for: both), .live, "reply outranks resume")
        XCTAssertEqual(ASLResponse.gateMethod(.live), ASLMethod.questionReply)
        XCTAssertEqual(ASLResponse.gateMethod(.paused), ASLMethod.runResume)
    }

    func testQuestionIDs() {
        XCTAssertEqual(ASLResponse.questionIDs(ASLFixtures.replyRow()), ["q-api-1", "q-api-2"])
        var single = ASLFixtures.replyRow()
        single.question?.questionIDs = []
        XCTAssertEqual(ASLResponse.questionIDs(single), ["q-api-1"])
        single.question = nil
        XCTAssertEqual(ASLResponse.questionIDs(single), [])
    }

    func testOpenRefusesWithTheFixedSentences() {
        let row = ASLFixtures.replyRow()
        func refusal(_ row: ASLRow, view: ASLView = .live, status: ASLStatus = ASLFixtures.liveStatus) -> String? {
            if case let .refused(reason) = ASLResponseState.open(row: row, view: view, status: status) { return reason }
            return nil
        }
        XCTAssertEqual(refusal(row, view: .stale), "Actions are unavailable: this snapshot is read-only")
        XCTAssertEqual(refusal(row, view: .unavailable), "Actions are unavailable: agent-session-loop is not reachable")
        XCTAssertEqual(refusal(row, status: ASLStatus(available: true)),
                       "Actions are unavailable: the daemon reports agent-session-loop mutations as disabled")
        var tokenless = row
        tokenless.actionToken = "  "
        XCTAssertEqual(refusal(tokenless), "Actions are unavailable: this run carries no action token")
        var disabled = row
        disabled.actions = []
        disabled.disabledReasons = [ASLMethod.questionReply: "the question was withdrawn"]
        XCTAssertEqual(refusal(disabled), "Reply is unavailable: the question was withdrawn")
        disabled.disabledReasons = [:]
        XCTAssertEqual(refusal(disabled), "Reply is unavailable for this run")
        var paused = ASLFixtures.pausedRow()
        paused.actions = []
        XCTAssertEqual(refusal(paused), "Resume is unavailable for this run")
        XCTAssertNil(refusal(row))
    }

    func testViewFromAFreshSnapshot() {
        XCTAssertEqual(ASLView.of(status: ASLFixtures.liveStatus, meta: ASLSnapshotMeta(), hasRows: true), .live)
        XCTAssertEqual(ASLView.of(status: ASLFixtures.liveStatus, meta: ASLSnapshotMeta(ageSeconds: 4, stale: true), hasRows: true), .stale)
        XCTAssertEqual(ASLView.of(status: ASLStatus(), meta: ASLSnapshotMeta(ageSeconds: 11, stale: true), hasRows: true), .unavailable)
        XCTAssertEqual(ASLView.of(status: ASLStatus(), meta: nil, hasRows: false), .unavailable)
    }

    func testOpenBindsTheRowsSelectedQuestion() {
        var row = ASLFixtures.replyRow()
        row.question?.questionID = "q-api-2"
        guard case let .opened(state, effect) = ASLResponseState.open(row: row, view: .live, status: ASLFixtures.liveStatus) else {
            return XCTFail("the form did not open")
        }
        XCTAssertEqual(state.target, ASLActionTarget(rowID: "row-reply", planDir: "/tmp/plans/api", runID: "run-reply",
                                                     questionID: "q-api-2", actionToken: "token-reply", label: "api migration"))
        XCTAssertEqual(state.questionIndex, 1)
        XCTAssertTrue(state.fetching)
        XCTAssertEqual(effect, .fetch(seq: 1, planDir: "/tmp/plans/api", questionID: "q-api-2"))
    }
}
