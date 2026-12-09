import SwiftUI
import XCTest
@testable import AgentMux

@MainActor
extension PromptAnswerTests {
    // MARK: Flow

    func testAnswerReceiptOnlyFollowsSuccessfulSubmissionAndKeepsExactTarget() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        service.presses = [.success(PromptSent(delivery: "accepted")), .failure(refusal("confirmation_required")),
                           .success(PromptSent(delivery: "accepted"))]
        let (flow, _) = flow(service)
        var receipts: [PromptAnswerTarget] = []
        flow.onAnswerSent = { target, _ in receipts.append(target) }
        flow.open(target)
        flow.press(PromptKey.navigation[0])
        XCTAssertTrue(receipts.isEmpty, "Moving the prompt selection is not an answer")
        flow.press(two)
        XCTAssertTrue(receipts.isEmpty, "A refused write is not a receipt")
        flow.press(two)
        XCTAssertEqual(receipts, [target])
        XCTAssertTrue(flow.state?.look.asking == true, "Sending does not imply the prompt cleared")
    }

    func testFlowLooksThenPressesThenLooksAgainAfterSettling() {
        let service = FakePromptService()
        service.looks = [.success(asking), .success(PromptLook(project: "api", screen: "working", lines: ["⏺"]))]
        let (flow, pauses) = flow(service)

        flow.open(target)
        XCTAssertEqual(service.calls, [["send", id, "--look"]])
        XCTAssertEqual(flow.state?.canPress, true)
        XCTAssertEqual(pauses(), [], "the first look does not wait")

        flow.press(two)
        XCTAssertEqual(service.calls, [["send", id, "--look"], ["send", id, "--key", "2"], ["send", id, "--look"]])
        XCTAssertEqual(pauses(), [PromptAnswerFlow.settle])
        XCTAssertEqual(flow.state?.look.screen, "working")
        XCTAssertEqual(flow.state?.canPress, false)

        // Nothing is asked now, so a key goes nowhere.
        flow.press(two)
        XCTAssertEqual(service.calls.count, 3)
    }

    func testReopeningTheSameSessionLooksAgainAndAnotherSessionStartsOver() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        let (flow, _) = flow(service)
        flow.open(target)
        flow.open(target)
        XCTAssertEqual(service.calls.count, 2)
        XCTAssertEqual(flow.state?.phase, .open)
        XCTAssertEqual(flow.shown, 2, "each opening gives the panel's keys the keyboard again")

        let other = PromptAnswerTarget(runtimeSessionID: "rs-ffffffffffffffffffffffffffffffff")
        flow.open(other)
        XCTAssertEqual(flow.state?.target, other)
        XCTAssertEqual(service.calls.last, ["send", other.runtimeSessionID, "--look"])
    }

    func testReopeningASessionWhoseFirstLookFailedStartsOver() {
        let service = FakePromptService()
        service.looks = [.failure(refusal("screen_unreadable")), .success(asking)]
        let (flow, _) = flow(service)
        flow.open(target)
        XCTAssertEqual(flow.state?.isRefused, true)
        flow.open(target)
        XCTAssertEqual(service.calls.count, 2)
        XCTAssertEqual(flow.state?.phase, .open)
        XCTAssertEqual(flow.state?.canPress, true)
    }

    func testAnAnswerThatOutlivesThePanelIsDropped() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        let runner = PromptHeldRunner()
        let (flow, _) = flow(service, runner: runner)
        flow.open(target)
        flow.cancel()
        runner.release()
        XCTAssertNil(flow.state)

        // And one for the panel as it was before it was reopened.
        flow.open(target)
        let firstSeq = flow.state?.seq
        flow.cancel()
        flow.open(target)
        XCTAssertNotEqual(flow.state?.seq, firstSeq, "a reopened panel never reuses a sequence")
        runner.release()
        XCTAssertEqual(flow.state?.phase, .open)
    }

    func testWithNoAmxThePanelSaysSo() {
        let service = AMXPromptAnswerService(command: { nil }, problem: { "amx was not found" })
        guard case let .failure(error) = service.look(runtimeSessionID: id) else { return XCTFail("looked with no amx") }
        XCTAssertEqual(error.message, "amx was not found")
        guard case .failure = service.press(arguments: ["send", id, "--key", "1"]) else { return XCTFail("pressed with no amx") }
    }

    // MARK: A key on its way

    func testAKeyOnItsWayKeepsThePanelOpen() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        let presses = PromptHeldRunner()
        let (flow, _) = flow(service, presses: presses)
        let controller = PromptAnswerPanelController(flow: flow, defaults: nil)
        flow.open(target)
        XCTAssertTrue(PromptAnswerPanelController.mayClose(flow), "a look may be left behind")

        flow.press(two)
        XCTAssertTrue(flow.pressing)
        XCTAssertFalse(PromptAnswerPanelController.mayClose(flow), "closing would hide whether the key was sent")
        XCTAssertFalse(controller.windowShouldClose(NSWindow()))

        presses.release()
        XCTAssertFalse(flow.pressing)
        XCTAssertTrue(PromptAnswerPanelController.mayClose(flow))
        XCTAssertEqual(flow.state?.notice, "Sent.")
    }

    func testAKeyThatAnswersAfterAnotherSessionOpenedIsReported() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        let presses = PromptHeldRunner()
        let (flow, _) = flow(service, presses: presses)
        var late: [String] = []
        flow.onLateResult = { late.append($0) }
        flow.open(target)
        flow.press(two)

        // The other session's first look does not wait behind the key.
        let other = PromptAnswerTarget(runtimeSessionID: "rs-ffffffffffffffffffffffffffffffff")
        flow.open(other)
        XCTAssertEqual(flow.state?.target, other)
        XCTAssertEqual(flow.state?.phase, .open, "a look runs apart from the key on its way")
        XCTAssertEqual(service.calls.last, ["send", other.runtimeSessionID, "--look"])

        presses.release()
        XCTAssertEqual(late, ["The key 2 was sent to api."])
        XCTAssertEqual(flow.state?.target, other, "the panel stays on the session now shown")
        XCTAssertEqual(flow.state?.notice, "")
        XCTAssertEqual(service.calls.filter { $0.contains("--look") }.count, 2, "no look follows for a session not shown")
    }

    func testAKeyThatAnswersAfterThePanelClosedIsReported() {
        let service = FakePromptService()
        service.looks = [.success(asking)]
        service.presses = [.failure(refusal("no_prompt_showing"))]
        let presses = PromptHeldRunner()
        let (flow, _) = flow(service, presses: presses)
        var late: [String] = []
        flow.onLateResult = { late.append($0) }
        flow.open(target)
        flow.press(PromptKey.navigation[2])
        flow.cancel()
        flow.open(target)
        presses.release()
        XCTAssertEqual(late, ["The key Return was not sent to api: The session is not asking anything now, so the key was not pressed."])
        XCTAssertEqual(flow.state?.notice, "", "the reopened panel is not the one the key was pressed in")
    }

    func testLateNoticesSayWhatBecameOfTheKey() {
        let args = ["send", id, "--key", "escape"]
        XCTAssertEqual(PromptAnswerFlow.lateNotice(key: args, title: "api", .success(PromptSent(delivery: "accepted"))),
                       "The key Escape was sent to api.")
        XCTAssertTrue(PromptAnswerFlow.lateNotice(key: args, title: "api", .failure(refusal("confirmation_required")))
            .contains("asks for a confirmation"))
    }

    func testKeyButtonsAreNamedForVoiceOver() {
        XCTAssertEqual(PromptKey.navigation.map(\.accessibilityName), ["Up arrow", "Down arrow", "Return"])
        XCTAssertEqual(PromptKey.answers.map(\.accessibilityName), ["y", "n", "Escape"])
        XCTAssertEqual(PromptKey.digits[0].accessibilityName, "1")
    }
}
