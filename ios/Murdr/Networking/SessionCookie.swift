import Foundation

/// The signed-in session: the `murdr_session` cookie the server sets after a correct login code (`pkg/middleware/session.go`).
///
/// The value is opaque — the server encrypts it — and is good for 30 days. It
/// is tied to the server that issued it so it is never sent anywhere else.
struct SessionCookie: Codable, Equatable, Sendable {
    static let name = "murdr_session"
    var value: String
    var expiresAt: Date?
    var server: URL

    /// The `Cookie` request header.
    var headerValue: String { "\(Self.name)=\(value)" }

    var isExpired: Bool {
        guard let expiresAt else { return false }
        return expiresAt <= .now
    }

    /// Reads the session cookie out of a response's `Set-Cookie` headers.
    ///
    /// Returns nil when the response sets none, or sets one that is already
    /// expired (which is how the server clears it on logout).
    static func from(headerFields: [String: String], server: URL) -> SessionCookie? {
        let cookies = HTTPCookie.cookies(withResponseHeaderFields: headerFields, for: server)
        guard let cookie = cookies.first(where: { $0.name == name }), !cookie.value.isEmpty else { return nil }
        let session = SessionCookie(value: cookie.value, expiresAt: cookie.expiresDate, server: server)
        return session.isExpired ? nil : session
    }

    static func from(response: HTTPURLResponse, server: URL) -> SessionCookie? {
        var fields: [String: String] = [:]
        for (key, value) in response.allHeaderFields {
            if let key = key as? String, let value = value as? String { fields[key] = value }
        }
        return from(headerFields: fields, server: server)
    }
}
