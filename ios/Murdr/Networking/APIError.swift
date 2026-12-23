import Foundation

enum APIError: LocalizedError {
    /// No session to send. Raised before a request leaves the device.
    case notAuthenticated
    /// 401: the session is gone or expired. `AuthStore` ends that session.
    case unauthorized
    /// 403: signed in, but not allowed to do this. Does not sign out.
    case forbidden
    case http(status: Int, body: String)
    case decoding(underlying: Error, path: String)
    case transport(underlying: Error)

    var errorDescription: String? {
        switch self {
        case .notAuthenticated:
            "You are not signed in."
        case .unauthorized:
            "Your session has expired. Sign in again."
        case .forbidden:
            "You don't have access to that."
        case .http(let status, let body):
            Self.message(status: status, body: body)
        case .decoding(let underlying, let path):
            "Could not read the response from \(path): \(underlying.localizedDescription)"
        case .transport(let underlying):
            underlying.localizedDescription
        }
    }

    /// The handlers answer errors with a short plain sentence ("Agent container
    /// is not running"), which is the best thing to show. Anything that looks
    /// like a page or runs long is replaced with the status.
    private static func message(status: Int, body: String) -> String {
        let text = body.trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty, text.count <= 200, !text.hasPrefix("<"), !text.hasPrefix("{") {
            return text
        }
        return "Request failed (\(status))."
    }
}
