import Foundation

/// One user prompt and everything the agent emitted in response, which is how
/// `parent_user_message_id` groups rows.
struct Turn: Identifiable, Equatable, Sendable {
    /// The prompt row's id. Rows with no prompt (old or orphaned ones) form a
    /// turn of their own under their own id.
    let id: String
    var prompt: AgentMessage?
    var children: [AgentMessage]

    /// The turn is in progress while its prompt row says so.
    var isRunning: Bool { prompt?.isInProgress ?? false }

    /// What the transcript shows: everything except the agent's internal step
    /// machinery.
    var visibleRows: [AgentMessage] {
        children.filter { !$0.isInternalActivity }
    }

    /// `tool_use` rows, surfaced as one collapsed "View activity · N actions"
    /// disclosure rather than as individual lines.
    var activityRows: [AgentMessage] {
        children.filter { $0.resolvedKind == .toolUse }
    }

    /// What the agent is doing right now, from its most recent tool row.
    var runningLabel: String {
        activityRows.last?.runningActivityLabel ?? "Working…"
    }

    var date: Date {
        prompt?.createdAt ?? children.first?.createdAt ?? .distantPast
    }
}

/// A thread's rows, grouped into turns.
///
/// Rows arrive from three places — a history page, the stream, and the reply
/// to a send — in any order and often more than once. `merge` is idempotent:
/// a row already present is replaced by id, never duplicated.
struct Transcript: Equatable, Sendable {
    private(set) var turns: [Turn] = []

    var hasRunningTurn: Bool { turns.contains(where: \.isRunning) }

    func hasTurn(_ id: String) -> Bool {
        turns.contains { $0.id == id }
    }

    /// Where a new stream connection should start: just before the newest row
    /// held, so nothing is missed and little is repeated. Nil when empty.
    var resumeDate: Date? {
        let newest = turns
            .flatMap { [$0.prompt].compactMap { $0 } + $0.children }
            .compactMap(\.createdAt)
            .max()
        return newest?.addingTimeInterval(-0.002)
    }

    mutating func merge(_ rows: [AgentMessage]) {
        guard !rows.isEmpty else { return }
        for row in rows {
            let isPrompt = row.parentUserMessageId == nil && row.isFromUser
            let turnId = row.parentUserMessageId ?? row.id

            if let index = turns.firstIndex(where: { $0.id == turnId }) {
                if isPrompt {
                    turns[index].prompt = row
                } else if let existing = turns[index].children.firstIndex(where: { $0.id == row.id }) {
                    turns[index].children[existing] = row
                } else {
                    turns[index].children.append(row)
                }
            } else {
                turns.append(Turn(id: turnId, prompt: isPrompt ? row : nil, children: isPrompt ? [] : [row]))
            }
        }
        // Stable sorts: rows with equal or missing timestamps keep arrival order.
        for index in turns.indices {
            turns[index].children.sort {
                ($0.createdAt ?? .distantFuture) < ($1.createdAt ?? .distantFuture)
            }
        }
        turns.sort { $0.date < $1.date }
    }
}
