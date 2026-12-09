import SwiftUI
import XCTest
@testable import AgentMux

@MainActor
extension PromptAnswerTests {
    // MARK: Rules

    func testNoKeyBeforeTheScreenHasBeenSeen() {
        var (state, effect) = PromptAnswerState.open(target)
        XCTAssertEqual(effect, .look(seq: 1, settle: false))
        XCTAssertEqual(state.phase, .loading)
        XCTAssertFalse(state.canPress)
        XCTAssertNil(state.press(two), "a key pressed before the look would be a blind approval")

        state.looked(seq: 1, .success(asking))
        XCTAssertEqual(state.phase, .open)
        XCTAssertEqual(state.title, "api")
        XCTAssertTrue(state.canPress)
        XCTAssertEqual(state.press(two), .press(seq: 2, arguments: ["send", id, "--key", "2"]))
        XCTAssertFalse(state.canPress, "one key at a time")
        XCTAssertNil(state.press(two))
    }

    func testNoKeyWhereNothingIsAsked() {
        for screen in ["working", "idle", "unknown", ""] {
            var (state, _) = PromptAnswerState.open(target)
            state.looked(seq: 1, .success(PromptLook(project: "api", screen: screen, lines: ["❯"])))
            XCTAssertEqual(state.phase, .open, screen)
            XCTAssertFalse(state.canPress, screen)
            XCTAssertNil(state.press(two), screen)
            XCTAssertFalse(state.caption.isEmpty, screen)
        }
    }

    func testAPressedKeyIsFollowedByALookAtWhatItLedTo() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        XCTAssertEqual(state.pressed(seq: 2, .success(PromptSent(delivery: "accepted"))), .look(seq: 3, settle: true))
        XCTAssertEqual(state.notice, "Sent.")
        XCTAssertEqual(state.noticeKind, .info, "a key that was sent is no error")
        XCTAssertFalse(state.canPress, "not until the screen has been read again")
        state.looked(seq: 3, .success(PromptLook(project: "api", screen: "working", lines: ["⏺ Working"])))
        XCTAssertFalse(state.canPress)
        XCTAssertEqual(state.look.lines, ["⏺ Working"])
    }

    func testARunsSessionAsksForTheSameKeyTwice() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        XCTAssertNil(state.pressed(seq: 2, .failure(refusal("confirmation_required"))))
        XCTAssertTrue(state.notice.contains("again to confirm"))
        XCTAssertEqual(state.noticeKind, .confirm)
        XCTAssertTrue(state.canPress)
        XCTAssertEqual(state.press(two), .press(seq: 3, arguments: ["send", id, "--key", "2", "--yes"]))

        // A different key is a different decision, and is asked about afresh.
        _ = state.pressed(seq: 3, .failure(refusal("confirmation_required")))
        XCTAssertEqual(state.press(PromptKey.digits[0]), .press(seq: 4, arguments: ["send", id, "--key", "1"]))
    }

    func testAConfirmedKeyThatFailsConfirmsNothingAfterIt() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        _ = state.pressed(seq: 2, .failure(refusal("confirmation_required")))
        XCTAssertEqual(state.press(two), .press(seq: 3, arguments: ["send", id, "--key", "2", "--yes"]))
        XCTAssertEqual(state.pressed(seq: 3, .failure(refusal("no_prompt_showing"))), .look(seq: 4, settle: true))
        state.looked(seq: 4, .success(asking))
        XCTAssertEqual(state.press(two), .press(seq: 5, arguments: ["send", id, "--key", "2"]),
                       "the next key is asked about again, not sent with --yes")
    }

    func testRefusalsAreWordedForThePanel() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        XCTAssertEqual(state.pressed(seq: 2, .failure(refusal("no_prompt_showing", "pass --any-screen to press them anyway"))),
                       .look(seq: 3, settle: true))
        XCTAssertFalse(state.notice.contains("--any-screen"), "the panel has no flags")
        XCTAssertTrue(state.notice.contains("not asking"))
        XCTAssertEqual(state.noticeKind, .error)
        for code in ["screen_unreadable", "asl_question_open", "unsupported_backend", "not_found", "runtime_session_exited"] {
            XCTAssertFalse(PromptAnswerState.text(refusal(code, "raw --flag text")).contains("--"), code)
        }
        XCTAssertEqual(PromptAnswerState.text(refusal("something_new", "its own sentence")), "its own sentence")
    }

    func testAFirstLookThatFailsRefusesThePanel() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .failure(refusal("runtime_session_exited")))
        XCTAssertEqual(state.phase, .refused("This session's agent is no longer running."))
        XCTAssertNil(state.press(two))
        XCTAssertTrue(state.canLookAgain, "a failed first look can be tried again")

        // Looking again waits as the first look did, and can open the panel.
        XCTAssertEqual(state.refresh(), .look(seq: 2, settle: false))
        XCTAssertEqual(state.phase, .loading)
        XCTAssertFalse(state.canLookAgain)
        XCTAssertNil(state.refresh(), "one look at a time")
        state.looked(seq: 2, .success(asking))
        XCTAssertEqual(state.phase, .open)
        XCTAssertTrue(state.canPress)
    }

    func testALookAgainClearsWhatAnEarlierKeySaid() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        XCTAssertEqual(state.pressed(seq: 2, .failure(refusal("no_prompt_showing"))), .look(seq: 3, settle: true))
        state.looked(seq: 3, .success(asking))
        XCTAssertEqual(state.notice, "The session is not asking anything now, so the key was not pressed.",
                       "the look after a key keeps that key's notice")

        _ = state.refresh()
        state.looked(seq: 4, .failure(refusal("screen_unreadable")))
        XCTAssertFalse(state.notice.isEmpty, "a look that fails after opening says why")
        XCTAssertEqual(state.noticeKind, .error)

        _ = state.refresh()
        state.looked(seq: 5, .success(asking))
        XCTAssertEqual(state.notice, "", "a look the operator asked for shows the screen as it is now")
    }

    func testALookAgainAsksForAConfirmationAfresh() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        XCTAssertNil(state.pressed(seq: 2, .failure(refusal("confirmation_required"))))
        _ = state.refresh()
        state.looked(seq: 3, .success(asking))
        XCTAssertEqual(state.notice, "")
        XCTAssertEqual(state.press(two), .press(seq: 4, arguments: ["send", id, "--key", "2"]),
                       "the warning is gone, so the key is not confirmed")
    }

    func testModifiedKeysAreLeftToTheMenus() {
        XCTAssertEqual(PromptAnswerView.key("2", modifiers: []), two)
        // AppKit delivers the capital with Shift or Caps Lock held.
        XCTAssertEqual(PromptAnswerView.key("Y", modifiers: .shift), PromptKey.answers[0])
        XCTAssertEqual(PromptAnswerView.key("N", modifiers: .capsLock), PromptKey.answers[1])
        XCTAssertEqual(PromptAnswerView.key("y", modifiers: []), PromptKey.answers[0])
        XCTAssertEqual(PromptAnswerView.key("\r", modifiers: []), PromptKey.navigation[2])
        // Arrow keys carry the function and numeric-pad flags; they are not shortcuts.
        // SwiftUI deprecates `.function` but still sets it, so it is spelled by value.
        let arrow: EventModifiers = [EventModifiers(rawValue: 1 << 6), .numericPad]
        XCTAssertEqual(PromptAnswerView.key("\u{F700}", modifiers: arrow), PromptKey.navigation[0])
        XCTAssertEqual(PromptAnswerView.key("\u{F701}", modifiers: arrow), PromptKey.navigation[1])
        XCTAssertNil(PromptAnswerView.key("\u{F700}", modifiers: arrow.union(.command)))
        for modifiers: EventModifiers in [.command, .control, .option, [.command, .shift]] {
            XCTAssertNil(PromptAnswerView.key("2", modifiers: modifiers))
            XCTAssertNil(PromptAnswerView.key("n", modifiers: modifiers))
        }
        XCTAssertNil(PromptAnswerView.key("", modifiers: []))
    }

    func testAnswersForAnEarlierRequestAreDropped() {
        var (state, _) = PromptAnswerState.open(target)
        state.looked(seq: 1, .success(asking))
        _ = state.press(two)
        let before = state
        state.looked(seq: 1, .success(PromptLook(project: "stale", screen: "idle")))
        XCTAssertNil(state.pressed(seq: 1, .success(PromptSent())))
        XCTAssertEqual(state, before)
    }
}
