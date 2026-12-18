import Foundation

/// A row of a thread's message log — mirrors `model.AgentMessageLog`. The
/// history endpoint and the stream both carry these.
///
/// `kind` says what produced the row and is what the renderer switches on;
/// `role` is filled in alongside it. Very old rows have an empty `kind`.
struct AgentMessage: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var threadId: String?
    var role: String?
    var content: String
    var status: String?
    var kind: Kind?
    /// Groups a turn's children under the `user_prompt` row that caused them.
    /// Null on the `user_prompt` row itself.
    var parentUserMessageId: String?
    var payload: Payload?
    var errorDetail: String?
    var createdAt: Date?
    var completedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, role, content, status, kind
        case threadId = "agent_convo_thread_id"
        case parentUserMessageId = "parent_user_message_id"
        case payload
        case errorDetail = "error_detail"
        case createdAt = "created_at"
        case completedAt = "completed_at"
    }

    /// The `kind` values `AgentPage.vue` branches on. Decoding is
    /// lenient: an unrecognized kind lands in `.unknown` rather than failing
    /// the whole page, since the backend can add event types independently.
    enum Kind: RawRepresentable, Codable, Hashable, Sendable {
        case userPrompt
        case assistantText
        case toolUse
        case stepStart
        case result
        case fileUpload
        case scheduledTaskOutcome
        case error
        case unknown(String)

        init(rawValue: String) {
            switch rawValue {
            case "user_prompt": self = .userPrompt
            case "assistant_text": self = .assistantText
            case "tool_use": self = .toolUse
            case "step_start": self = .stepStart
            case "result": self = .result
            case "file_upload": self = .fileUpload
            case "scheduled_task_outcome": self = .scheduledTaskOutcome
            case "error": self = .error
            default: self = .unknown(rawValue)
            }
        }

        var rawValue: String {
            switch self {
            case .userPrompt: "user_prompt"
            case .assistantText: "assistant_text"
            case .toolUse: "tool_use"
            case .stepStart: "step_start"
            case .result: "result"
            case .fileUpload: "file_upload"
            case .scheduledTaskOutcome: "scheduled_task_outcome"
            case .error: "error"
            case .unknown(let raw): raw
            }
        }

        // Written out rather than synthesised: for an enum with an associated
        // value the compiler would encode `{"unknown":{"_0":"…"}}`, not the
        // bare string the API sends.
        init(from decoder: Decoder) throws {
            self.init(rawValue: try decoder.singleValueContainer().decode(String.self))
        }

        func encode(to encoder: Encoder) throws {
            var container = encoder.singleValueContainer()
            try container.encode(rawValue)
        }
    }

    /// `kind` is absent on rows that predate streaming. Those are plain
    /// assistant prose, so they render as `.assistantText` — this keeps the
    /// renderer switching over a non-optional.
    var resolvedKind: Kind {
        guard let kind, kind != .unknown("") else { return .assistantText }
        return kind
    }

    /// The subset of `AgentMessageLog.Payload` the transcript needs. Tool rows
    /// drop their input and output server-side, so `tool` and `status` are
    /// effectively all that is there; `file_upload` rows describe the file.
    struct Payload: Codable, Hashable, Sendable {
        var tool: String?
        var status: String?
        var fileName: String?
        var fileSize: Int?
        var isMissing: Bool?

        enum CodingKeys: String, CodingKey {
            case tool, status
            case fileName = "file_name"
            case fileSize = "file_size"
            case isMissing = "is_missing"
        }

        init(tool: String? = nil, status: String? = nil, fileName: String? = nil,
             fileSize: Int? = nil, isMissing: Bool? = nil) {
            self.tool = tool
            self.status = status
            self.fileName = fileName
            self.fileSize = fileSize
            self.isMissing = isMissing
        }

        init(from decoder: Decoder) throws {
            // Usually a JSON object. A string containing JSON is tolerated
            // because the web client tolerates it; anything else is empty.
            if let container = try? decoder.container(keyedBy: CodingKeys.self) {
                self = Self.read(container)
                return
            }
            if let raw = try? decoder.singleValueContainer().decode(String.self),
               let data = raw.data(using: .utf8),
               let nested = try? JSONDecoder().decode(Payload.self, from: data) {
                self = nested
                return
            }
            self.init()
        }

        /// Field by field and forgiving: one oddly typed value must not cost
        /// the whole row.
        private static func read(_ container: KeyedDecodingContainer<CodingKeys>) -> Payload {
            Payload(
                tool: try? container.decodeIfPresent(String.self, forKey: .tool),
                status: try? container.decodeIfPresent(String.self, forKey: .status),
                fileName: try? container.decodeIfPresent(String.self, forKey: .fileName),
                fileSize: try? container.decodeIfPresent(Int.self, forKey: .fileSize),
                isMissing: try? container.decodeIfPresent(Bool.self, forKey: .isMissing)
            )
        }
    }

    var isFromUser: Bool { kind == .userPrompt || role == "user" }

    /// Rows the transcript must not show. They are the agent's internal step
    /// machinery. `tool_use` rows are kept aside to drive the collapsed
    /// activity disclosure; the rest are discarded outright.
    var isInternalActivity: Bool {
        switch resolvedKind {
        case .stepStart, .toolUse, .result: true
        default: false
        }
    }

    /// A safe, high-level description of a tool row.
    ///
    /// Deliberately derived from `payload.tool` alone, never from `content` or
    /// `title`, which can carry commands, paths, URLs and credentials. The web
    /// client takes the same precaution.
    var activityLabel: String {
        switch (payload?.tool ?? "").lowercased() {
        case "memory": "Checked memory"
        case "skill": "Loaded a capability"
        case "read": "Read context"
        case "glob": "Searched files"
        case "webfetch": "Fetched information"
        case "bash": "Ran an operation"
        default: "Completed an operation"
        }
    }

    /// The same row while it is still happening, for the "Working…" line.
    /// Wording from `TOOL_ACTIVITY_LABELS` in `AgentPage.vue`.
    var runningActivityLabel: String {
        switch (payload?.tool ?? "").lowercased() {
        case "memory": "Checking memory…"
        case "skill": "Loading a capability…"
        case "read": "Reading context…"
        case "glob": "Searching files…"
        case "webfetch": "Fetching information…"
        default: "Working…"
        }
    }

    /// A turn is in progress while its prompt row says so. The server refuses
    /// another prompt on the thread until then (409).
    var isInProgress: Bool {
        status == "running" || status == "pending"
    }

    /// "report.pdf · 1.2 MB" for a `file_upload` row.
    var fileLabel: String {
        let name = payload?.fileName ?? content
        guard let size = payload?.fileSize, size > 0 else { return name }
        return "\(name) · \(Int64(size).formatted(.byteCount(style: .file)))"
    }
}

/// `GET /api/openhands/thread/:id/messages/history`: whole turns, and whether
/// older ones remain.
struct MessageHistoryPage: Codable, Sendable {
    var messages: [AgentMessage]
    var hasMore: Bool

    enum CodingKeys: String, CodingKey {
        case messages
        case hasMore = "has_more"
    }
}
