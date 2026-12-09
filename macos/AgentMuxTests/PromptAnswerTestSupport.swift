import SwiftUI
import XCTest
@testable import AgentMux

/// Runs the work and its continuation at once, on the calling thread.
struct PromptImmediateRunner: ASLWorkRunner {
    func run<T>(_ work: @escaping () -> T, then: @escaping (T) -> Void) { then(work()) }
}

/// Holds work until the test releases it, to stand in for a slow amx.
final class PromptHeldRunner: ASLWorkRunner {
    private var held: [() -> Void] = []
    func run<T>(_ work: @escaping () -> T, then: @escaping (T) -> Void) {
        held.append { then(work()) }
    }
    func release() {
        let pending = held
        held = []
        pending.forEach { $0() }
    }
}

final class FakePromptService: PromptAnswerService {
    var looks: [AMXCommandResult<PromptLook>] = []
    var presses: [AMXCommandResult<PromptSent>] = []
    private(set) var calls: [[String]] = []

    func look(runtimeSessionID: String) -> AMXCommandResult<PromptLook> {
        calls.append(PromptLook.arguments(runtimeSessionID: runtimeSessionID))
        return looks.count > 1 ? looks.removeFirst() : looks.first ?? .success(PromptLook())
    }

    func press(arguments: [String]) -> AMXCommandResult<PromptSent> {
        calls.append(arguments)
        return presses.isEmpty ? .success(PromptSent(delivery: "accepted")) : presses.removeFirst()
    }
}

func refusal(_ code: String, _ message: String = "") -> AMXCommandError {
    .command(AMXJSONError(code: code, message: message), status: 1)
}
