import Foundation

enum WorkspaceHistoryScope: String, CaseIterable {
    case all = "All history"
    case project = "This project"
    case conversation = "This conversation"
}

struct WorkspaceHistoryEntry: Decodable, Equatable, Identifiable {
    let conversation: RecentConversation
    let preview: SecretText
    let matches: Int?
    var id: String { conversation.selector }

    init(_ conversation: RecentConversation) {
        self.conversation = conversation
        preview = SecretText(conversation.snippet)
        matches = nil
    }

    enum CodingKeys: String, CodingKey { case preview, matches }
    init(from decoder: Decoder) throws {
        conversation = try RecentConversation(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        preview = try c.decodeIfPresent(SecretText.self, forKey: .preview) ?? SecretText(conversation.snippet)
        matches = try c.decodeIfPresent(Int.self, forKey: .matches)
    }
}

struct WorkspaceHistorySearch: Decodable {
    let results: [WorkspaceHistoryEntry]
    let total: Int
    let hasMore: Bool
    let hiddenAutomated: Int
    let matchTerms: [String]
    let threadLinks: [ConversationLink]
    let relatedConversations: [RecentConversation]
    let threadWarning: String?
    enum CodingKeys: String, CodingKey {
        case threadLinks = "thread_links", relatedConversations = "related_conversations", threadWarning = "thread_warning"
        case results, sessions, total
        case hasMore = "has_more", hiddenAutomated = "hidden_automated", matchTerms = "match_terms"
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        results = try c.decodeIfPresent([WorkspaceHistoryEntry].self, forKey: .results)
            ?? c.decodeIfPresent([WorkspaceHistoryEntry].self, forKey: .sessions) ?? []
        threadLinks = try c.decodeIfPresent([ConversationLink].self, forKey: .threadLinks) ?? []
        relatedConversations = try c.decodeIfPresent([RecentConversation].self, forKey: .relatedConversations) ?? []
        threadWarning = try c.decodeIfPresent(String.self, forKey: .threadWarning)
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? results.count
        hasMore = try c.decodeIfPresent(Bool.self, forKey: .hasMore) ?? false
        hiddenAutomated = try c.decodeIfPresent(Int.self, forKey: .hiddenAutomated) ?? 0
        matchTerms = try c.decodeIfPresent([String].self, forKey: .matchTerms) ?? []
    }
}

struct WorkspaceTranscript: Decodable, Equatable {
    struct Message: Decodable, Equatable {
        let role: String
        let text: SecretText
        let timestamp: String?
    }
    let session: RecentConversation
    let messages: [Message]
    let total: Int
    let start: Int
    let matchMessages: [Int]
    let matchTerms: [String]
    let focusMessage: Int?
    var threadLinks: [ConversationLink] = []
    var threadWarning: String?

    var end: Int { start + messages.count }

    init(session: RecentConversation, messages: [Message], total: Int, start: Int,
         matchMessages: [Int], matchTerms: [String], focusMessage: Int?) {
        self.session = session; self.messages = messages; self.total = total; self.start = start
        self.matchMessages = matchMessages; self.matchTerms = matchTerms; self.focusMessage = focusMessage
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        threadLinks = try c.decodeIfPresent([ConversationLink].self, forKey: .threadLinks) ?? []
        threadWarning = try c.decodeIfPresent(String.self, forKey: .threadWarning)
        session = try c.decode(RecentConversation.self, forKey: .session)
        messages = try c.decodeIfPresent([Message].self, forKey: .messages) ?? []
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? messages.count
        start = try c.decodeIfPresent(Int.self, forKey: .start) ?? max(0, total - messages.count)
        matchMessages = try c.decodeIfPresent([Int].self, forKey: .matchMessages) ?? []
        matchTerms = try c.decodeIfPresent([String].self, forKey: .matchTerms) ?? []
        focusMessage = try c.decodeIfPresent(Int.self, forKey: .focusMessage)
    }

    enum CodingKeys: String, CodingKey {
        case threadLinks = "thread_links", threadWarning = "thread_warning"
        case session, messages
        case total = "messages_total"
        case start = "messages_start"
        case matchMessages = "match_messages"
        case matchTerms = "match_terms"
        case focusMessage = "focus_message"
    }
}
