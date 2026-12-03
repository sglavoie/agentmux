import Foundation

/// What the workspace's right sidebar is turned to.
enum WorkspaceInspectorTab: String, CaseIterable, Equatable {
    /// Every session waiting on the operator, whichever is shown.
    case waiting
    /// The session the pane is on.
    case session

    var title: String {
        switch self {
        case .waiting: return "Waiting"
        case .session: return "Session"
        }
    }
}

/// What Answer… on a waiting session opens: one of the two panels the menu
/// and the banners already open. Neither is decided here to be sendable;
/// each panel asks before it offers anything.
enum WorkspaceWaitingAnswer: Equatable {
    /// The supervisor question of the agent-session-loop run bound to the
    /// session, whichever terminal it runs in.
    case asl(ASLAnswerTarget)
    /// The prompt an embedded session is showing.
    case prompt(runtimeSessionID: String)
}

/// One session waiting on the operator, as the right sidebar lists it.
struct WorkspaceWaitingRow: Equatable {
    let key: AttentionCycler.Key
    /// The project and session name, or project and profile for unnamed sessions.
    let title: String
    /// `needs permission · 4m`.
    let detail: String
    let glyph: String
    let toolTip: String
    /// What can be answered from the row without going to the session; nil
    /// when there is nothing to answer here, and the row only goes there.
    var answer: WorkspaceWaitingAnswer?
    var iconState = ""
    var category = WorkspaceWaitingFilter.other
    var changedAt: Date?
    var contextVersion = ""
    /// The session/profile color used by the workspace session list.
    var tabColor: WorkspaceTabColor?
    var project: String?

    /// Unlike the relative age label, this identity changes only when the
    /// waiting item changes. It prevents late context from a previous prompt.
    func sameContext(as other: WorkspaceWaitingRow) -> Bool {
        key == other.key && changedAt == other.changedAt && answer == other.answer && category == other.category && contextVersion == other.contextVersion
    }
}

/// What the right sidebar says about the session the pane is on.
struct WorkspaceInspection: Equatable {
    struct Field: Equatable {
        let label: String
        let value: String
        /// Whether a click copies the value: an identifier worth pasting.
        var copies = false
    }

    struct Section: Equatable {
        let title: String
        let fields: [Field]
    }

    let key: AttentionCycler.Key
    let title: String
    let glyph: String
    let sections: [Section]
    /// Whether the workspace embeds the session.
    let embedded: Bool
    let muted: Bool
    var project: String?
}

/// What a button of the right sidebar asks for the session the pane is on:
/// what ⌘R and the session function keys do.
enum WorkspaceInspectorAction: CaseIterable, Equatable {
    case name, color, icon, mute, clearState, markActive, reviewChanges

    /// Whether the action is one only an embedded session has here.
    var needsEmbedded: Bool {
        switch self {
        case .name, .color, .icon: return true
        case .mute, .clearState, .markActive, .reviewChanges: return false
        }
    }

    func title(muted: Bool) -> String {
        switch self {
        case .name: return "Name…"
        case .color: return "Color…"
        case .icon: return "Icon…"
        case .mute: return muted ? "Unmute" : "Mute"
        case .clearState: return "Clear markers"
        case .markActive: return "Mark active"
        case .reviewChanges: return "Changes…"
        }
    }

    /// The key that does the same.
    var shortcut: String {
        switch self {
        case .name: return "⌘R"
        case .color: return "F6"
        case .icon: return "F5"
        case .mute: return "F10"
        case .clearState: return "F8"
        case .markActive: return "F11"
        case .reviewChanges: return "Review the checkout shared by its sessions"
        }
    }
}

/// The right sidebar as data, built from a snapshot so it can be tested
/// without AppKit.
///
/// It lists what the left sidebar does not: only the sessions waiting on the
/// operator, in the order the next-attention shortcut visits them, which is
/// the order the left sidebar has them in. Like a utility
/// view it is not a session and adds nothing to what counts as waiting.
enum WorkspaceInspector {
    /// A state in words, for the states the palette draws as glyphs.
    static let stateWords = [
        "bolt": "Working", "stop": "Turn complete", "key": "Needs permission", "warning": "Warning",
        "error": "Error", "subagent": "Running a subagent", "compact": "Compacting", "question": "Waiting for your answer",
    ]
    static let idle = "Idle"

    static func word(for iconState: String) -> String {
        iconState.isEmpty ? idle : stateWords[iconState] ?? WorkspaceWording.status(iconState)
    }

    /// The states in which a session shows a prompt a key can answer.
    static let promptStates: Set<String> = ["key", "question"]

    /// The sessions waiting on the operator, in the order `AttentionCycler`
    /// steps through: the sidebar's. `asl` is the snapshot's waiting runs: a
    /// session one is bound to is answered through its run's mailbox, never
    /// through its pane.
    static func waiting(
        _ sessions: [CompanionSession],
        asl: [CompanionASLWaiting] = [],
        now: Date = Date(),
        glyphs: Glyphs = .bundled,
        order: WorkspaceOrder = WorkspaceOrder(),
        grouping: WorkspaceSidebarGrouping = .stateThenProject,
        sorting: WorkspaceSidebarSort = .manual
    ) -> [WorkspaceWaitingRow] {
        let runs = MenuBuilder.waitingBySession(asl, sessions: sessions).bySession
        let rows = WorkspaceSidebar.rows(sessions, now: now, glyphs: glyphs)
        return AttentionCycler.ordered(sessions, order: order, grouping: grouping, sorting: sorting).map { session in
            let key = AttentionCycler.key(session)
            let row = rows.first { $0.key == key } ?? WorkspaceSidebar.row(session, now: now, glyphs: glyphs)
            var answer: WorkspaceWaitingAnswer?
            if let run = runs[row.key] {
                answer = .asl(MenuBuilder.target(run))
            } else if let id = row.embeddedRuntimeSessionID, promptStates.contains(session.iconState) {
                answer = .prompt(runtimeSessionID: id)
            }
            var detail = [session.reason.isEmpty ? word(for: session.iconState) : WorkspaceWording.status(session.reason)]
            if let changed = session.changedAt { detail.append(AgeFormatter.string(since: changed, now: now, style: .compact)) }
            return WorkspaceWaitingRow(
                key: row.key,
                title: row.displayName,
                detail: (row.name.isEmpty ? detail : [row.taskMetadata] + detail).joined(separator: " · "),
                glyph: row.glyph,
                toolTip: row.name.isEmpty ? row.toolTip : "\(row.project) — \(row.label) · \(row.toolTip)",
                answer: answer,
                iconState: row.iconState,
                category: WorkspaceWaitingFilter.category(icon: session.iconState, answer: answer),
                changedAt: session.changedAt,
                // Screen probes refresh lastEventAt even for the same prompt.
                // changedAt tracks presentation; reason distinguishes prompt
                // kinds that share an icon (for example two Codex approvals).
                contextVersion: "\(session.iconState):\(session.reason):\(runs[row.key]?.latestQuestionID ?? ""):\(runs[row.key]?.unanswered ?? 0)",
                tabColor: row.tabColor,
                project: row.projectIdentity
            )
        }
    }

    /// What there is to say about one session. Empty values are left out,
    /// and a section with nothing in it is too.
    static func inspection(
        _ session: CompanionSession,
        now: Date = Date(),
        glyphs: Glyphs = .bundled,
        displayName: String? = nil
    ) -> WorkspaceInspection {
        typealias Field = WorkspaceInspection.Field
        let row = WorkspaceSidebar.row(session, now: now, glyphs: glyphs)

        var status = [Field(label: "State", value: word(for: session.iconState))]
        if !session.reason.isEmpty { status.append(Field(label: "Reason", value: WorkspaceWording.status(session.reason))) }
        status.append(Field(label: "Evidence", value: WorkspaceWording.evidence(session.statusEvidence)))
        if let at = session.statusEvidence?.at, at > 0 {
            status.append(Field(label: "Observed", value: Date(timeIntervalSince1970: TimeInterval(at))
                .formatted(.dateTime.year().month().day().hour().minute().second().timeZone())))
        }
        if let changed = session.changedAt {
            status.append(Field(label: "Since", value: AgeFormatter.string(since: changed, now: now, style: .compact)))
        }
        if session.isWorking, session.busySinceAt > 0 {
            status.append(Field(label: "Working for", value: age(session.busySinceAt, now: now)))
        }
        if session.lastEventAt > 0 {
            status.append(Field(label: "Last event", value: age(session.lastEventAt, now: now)))
        }
        var flags: [String] = []
        if session.attention { flags.append("waiting on you") }
        if session.unseen { flags.append("unseen") }
        if session.muted { flags.append("muted") }
        if session.locked { flags.append("locked") }
        if session.looping { flags.append("looping") }
        status.append(Field(label: "Flags", value: flags.joined(separator: ", ")))

        let identity = [
            Field(label: "Name", value: session.name),
            Field(label: "Project", value: row.project),
            Field(label: "Profile", value: session.profile),
            Field(label: "Harness", value: session.harness),
            Field(label: "Conversation", value: session.conversation?.sessionID ?? "", copies: true),
            Field(label: "Runtime", value: session.runtime?.sessionID ?? "", copies: true),
            Field(label: "Terminal", value: MenuBuilder.place(of: session)),
            Field(label: "ASL run", value: session.aslRunID, copies: true),
        ]

        var git: [Field] = []
        if !session.branch.isEmpty {
            git = [
                Field(label: "Branch", value: session.branch, copies: true),
                Field(label: "Changes", value: session.dirty ? "uncommitted" : "clean"),
            ]
        }

        // One field per shared file: the full path, which a click copies,
        // labelled with who else changed it.
        let collisions = session.collisions.map {
            Field(label: "Also \($0.peerNames)", value: $0.path, copies: true)
        }

        let review = [Field(label: "Review", value: session.review.label), Field(label: "Note", value: session.review.note), Field(label: "Project note", value: session.review.projectNote)]
        let all = [("Your notes", review), ("Collisions", collisions), ("Status", status), ("Identity", identity), ("Git", git)]
        let sections = all.compactMap { title, fields -> WorkspaceInspection.Section? in
            let filled = fields.filter { !$0.value.isEmpty }
            return filled.isEmpty ? nil : WorkspaceInspection.Section(title: title, fields: filled)
        }
        return WorkspaceInspection(
            key: row.key,
            title: displayName ?? row.displayName,
            glyph: row.glyph,
            sections: sections,
            embedded: row.embeddedRuntimeSessionID != nil,
            muted: session.muted,
            project: row.projectIdentity
        )
    }

    private static func age(_ seconds: Int64, now: Date) -> String {
        AgeFormatter.string(since: Date(timeIntervalSince1970: TimeInterval(seconds)), now: now, style: .compact)
    }
}

/// One line of the right sidebar, with what it shows.
enum WorkspaceInspectorLine: Equatable {
    case note(String)
    /// The shown session's glyph and title, and the title in full.
    case title(String, toolTip: String)
    case heading(String)
    case field(WorkspaceInspection.Field)
    case waiting(WorkspaceWaitingRow)
    case actions(muted: Bool, embedded: Bool)

    /// Whether `other` is the same line showing something else: a note or
    /// a title, a heading over the same section, a field of the same name,
    /// the same waiting session with or without a way to answer it alike,
    /// or the buttons. Lines that all match are updated where they are, so
    /// the pointer's tint and a "Copied" stay put while ages tick.
    func isSameLine(as other: WorkspaceInspectorLine) -> Bool {
        switch (self, other) {
        case (.note, .note), (.title, .title), (.actions, .actions): return true
        case let (.heading(a), .heading(b)): return a == b
        case let (.field(a), .field(b)): return a.label == b.label && a.copies == b.copies
        case let (.waiting(a), .waiting(b)): return a.key == b.key && (a.answer == nil) == (b.answer == nil)
        default: return false
        }
    }

    /// Whether two lists of lines are the same lines, in the same order.
    static func sameLines(_ a: [WorkspaceInspectorLine], _ b: [WorkspaceInspectorLine]) -> Bool {
        a.count == b.count && zip(a, b).allSatisfy { $0.isSameLine(as: $1) }
    }
}

/// Filtering never reorders the workspace sidebar or changes attention counts.
enum WorkspaceWaitingFilter: String, CaseIterable {
    case all = "All"
    case permission = "Permissions"
    case question = "Questions"
    case error = "Errors"
    case completed = "Completed turns"
    case other = "Other"

    static func category(icon: String, answer: WorkspaceWaitingAnswer?) -> Self {
        if case .asl? = answer { return .question }
        switch icon {
        case "key": return .permission
        case "question": return .question
        case "error", "warning": return .error
        case "stop": return .completed
        default: return .other
        }
    }

    func apply(_ rows: [WorkspaceWaitingRow], oldestFirst: Bool) -> [WorkspaceWaitingRow] {
        let kept = rows.filter { self == .all || $0.category == self }
        // Stable ties; missing timestamps go last rather than pretending to
        // be the oldest item.
        return kept.enumerated().sorted {
            if self == .all, $0.element.category.priority != $1.element.category.priority {
                return $0.element.category.priority < $1.element.category.priority
            }
            guard oldestFirst else { return $0.offset < $1.offset }
            let a = $0.element.changedAt ?? .distantFuture
            let b = $1.element.changedAt ?? .distantFuture
            return a == b ? $0.offset < $1.offset : a < b
        }.map(\.element)
    }

    var priority: Int {
        switch self {
        case .permission, .question, .error: return 0
        case .other, .all: return 1
        case .completed: return 2
        }
    }

    var groupTitle: String {
        switch priority {
        case 0: return "Needs a decision"
        case 1: return "Other attention"
        default: return "Completed turns"
        }
    }
}
