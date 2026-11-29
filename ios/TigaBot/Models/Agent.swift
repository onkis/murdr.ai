import Foundation

/// `GET /api/openhands/agents` — mirrors `model.AgentConfig`, plus the two
/// fields the list handler adds (`agentConfigWithOwner`).
struct Agent: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var userId: String?
    var name: String
    var status: Int
    var ownerName: String?
    var settings: AgentSettings?
    var creditLimits: AgentCreditLimits?
    /// Only present when the list was asked for `include_spend`.
    var creditsUsedToday: Int?
    /// What this agent is for. Set on agents that belong to a working group,
    /// and the closest thing to a one-line summary the record carries.
    var roleName: String?
    var roleDescription: String?
    var createdAt: Date?
    var updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, name, status, settings
        case userId = "user_id"
        case ownerName = "owner_name"
        case creditLimits = "agent_credit_limits"
        case creditsUsedToday = "credits_used_today"
        case roleName = "role_name"
        case roleDescription = "role_description"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    /// Agent lifecycle states, from `OH_AGENT_STATUS_*` in
    /// `pkg/model/agentconfig.go`.
    enum Status: Int, Sendable {
        case notFound = 0
        case starting = 1
        case running = 2
        case errored = 3
        case deleting = 4
        case terminated = 5
        case deactivated = 6
    }

    var state: Status? { Status(rawValue: status) }

    /// Wording copied from `statusLabel` in `frontend/agent/pages/models.js`,
    /// so an agent reads the same in both clients.
    var statusLabel: String {
        switch state {
        case .notFound: "Not Found"
        case .starting: "Starting…"
        case .running: "Running"
        case .errored: "Errored"
        case .deleting: "Deleting"
        case .terminated: "Terminated"
        case .deactivated: "Deactivated"
        case nil: "Unknown"
        }
    }

    var isRunning: Bool { state == .running }
    var isErrored: Bool { state == .errored }
    var isStarting: Bool { state == .starting }

    /// Why a message cannot be sent right now, or nil when it can. The server
    /// refuses prompts with 409 unless the agent is running.
    var unavailableReason: String? {
        switch state {
        case .running: nil
        case .starting: "This agent is still starting."
        case .errored: "This agent failed to start. Fix it in the web app."
        case .deactivated: "This agent is deactivated."
        default: "This agent isn't running."
        }
    }

    var initials: String {
        String(name.prefix(1)).uppercased()
    }
}

struct AgentSettings: Codable, Hashable, Sendable {
    var model: String?
}

/// `model.AgentCreditLimitSettings`. Only the daily limit is shown.
struct AgentCreditLimits: Codable, Hashable, Sendable {
    var dailyLimit: Int?

    enum CodingKeys: String, CodingKey {
        case dailyLimit = "daily_limit"
    }

    /// `DefaultAgentDailyCreditLimit`: an unset daily limit is not unlimited.
    static let defaultDailyLimit = 35_000

    var effectiveDailyLimit: Int {
        guard let dailyLimit, dailyLimit > 0 else { return Self.defaultDailyLimit }
        return dailyLimit
    }
}

/// Today's spend against the daily limit, for the bar on the agent card.
struct AgentDailyUsage: Hashable, Sendable {
    var used: Int
    var limit: Int

    var fraction: Double {
        guard limit > 0 else { return 0 }
        return min(1, Double(used) / Double(limit))
    }

    /// "0 / 35,000"
    var label: String {
        "\(used.formatted(.number)) / \(limit.formatted(.number))"
    }
}

extension Agent {
    /// Nil when the response carried no spend figure.
    var dailyUsage: AgentDailyUsage? {
        guard let creditsUsedToday else { return nil }
        let limit = (creditLimits ?? AgentCreditLimits()).effectiveDailyLimit
        return AgentDailyUsage(used: creditsUsedToday, limit: limit)
    }
}
