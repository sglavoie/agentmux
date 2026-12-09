import SwiftUI
import XCTest
@testable import AgentMux

/// Shared fixture for the preferences test classes.
class AppPreferencesTestCase: XCTestCase {
    func freshDefaults() -> UserDefaults {
        UserDefaults(suiteName: "AppPreferencesTests-\(UUID().uuidString)")!
    }
}
