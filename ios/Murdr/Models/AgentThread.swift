import Foundation

/// `GET /api/openhands/agents/:id/threads` — mirrors `model.AgentConvoThread`.
struct AgentThread: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var agentConfigId: String?
    /// Auto-derived from the first user message; empty until the thread has one.
    var title: String
    var externalThreadId: String?
    var createdAt: Date?
    var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, title
        case agentConfigId = "agent_config_id"
        case externalThreadId = "external_thread_id"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    var displayTitle: String {
        title.isEmpty ? "New thread" : title
    }
}
