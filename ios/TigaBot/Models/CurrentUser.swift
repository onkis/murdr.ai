import Foundation

/// `GET /api/current-user` — `model.User` plus the role in the session's org
/// (`getCurrentUserResponse` in `pkg/handlers/user.go`).
struct CurrentUser: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var name: String
    var email: String
    var timezone: String?
    var isAdmin: Bool?
    var permissions: Permissions?

    struct Permissions: Codable, Hashable, Sendable {
        var isAgentAdmin: Bool?

        enum CodingKeys: String, CodingKey {
            case isAgentAdmin = "is_agent_admin"
        }
    }

    enum CodingKeys: String, CodingKey {
        case id, name, email, timezone, permissions
        case isAdmin = "is_admin"
    }

    /// Agent admins see every agent in the org; everyone else only their own.
    var isAgentAdmin: Bool { permissions?.isAgentAdmin ?? false }

    var initials: String {
        let letters = name.split(separator: " ").compactMap(\.first).prefix(2)
        return letters.isEmpty ? "?" : String(letters).uppercased()
    }
}

/// `GET /api/org` — the one team this instance serves (`model.Org`).
struct Org: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var name: String
}
