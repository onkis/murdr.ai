import Foundation

/// What `POST /auth/login` (the email step) answered.
enum EmailStepOutcome: Equatable, Sendable {
    /// A code is on its way; ask for it.
    case codeSent
    /// Nobody with that address can sign in here: no such user, or a user with
    /// no role. The server renders the same page for both.
    case unknownAccount
    case invalidEmail
    /// The account exists but the email could not be sent.
    case sendFailed
    case rateLimited
    case unexpected(status: Int)
}

/// What `POST /auth/enter-code` (the code step) answered.
enum CodeStepOutcome: Equatable, Sendable {
    case signedIn
    /// Wrong, already used, or older than ten minutes.
    case wrongCode
    case rateLimited
    case unexpected(status: Int)
}

/// Reads the result of the two sign-in requests off their status codes.
///
/// These endpoints were written for a browser form, so they answer with
/// redirects and HTML rather than JSON (`pkg/handlers/auth.go`). The mapping
/// below is the whole contract, and is why `HTTPSession` refuses redirects:
///
/// | Email step                | Meaning                      |
/// |---------------------------|------------------------------|
/// | 301 → `/login-code`       | code sent                    |
/// | 200 (login page again)    | no account for that address  |
/// | 400                       | not an email address         |
/// | 503                       | email could not be sent      |
/// | 429                       | too many attempts            |
///
/// | Code step                 | Meaning                      |
/// |---------------------------|------------------------------|
/// | 302 → `/agent` + cookie   | signed in                    |
/// | 401                       | wrong or expired code        |
/// | 429                       | too many attempts            |
enum LoginResponse {
    static func classifyEmailStep(status: Int, location: String?) -> EmailStepOutcome {
        switch status {
        case 301, 302, 303:
            path(of: location) == "/login-code" ? .codeSent : .unexpected(status: status)
        case 200: .unknownAccount
        case 400: .invalidEmail
        case 429: .rateLimited
        case 503: .sendFailed
        default: .unexpected(status: status)
        }
    }

    static func classifyCodeStep(status: Int, location: String?, hasSessionCookie: Bool) -> CodeStepOutcome {
        switch status {
        case 301, 302, 303:
            path(of: location) == "/agent" && hasSessionCookie ? .signedIn : .unexpected(status: status)
        case 401: .wrongCode
        case 429: .rateLimited
        default: .unexpected(status: status)
        }
    }

    /// `Location` is a bare path today, but an absolute URL means the same.
    private static func path(of location: String?) -> String? {
        guard let location, let components = URLComponents(string: location) else { return nil }
        return components.path
    }
}

enum LoginError: LocalizedError, Equatable {
    case invalidServer
    case serverUnreachable(String)
    case unknownAccount
    case invalidEmail
    case sendFailed
    case rateLimited
    case wrongCode
    case unexpected(status: Int)

    var errorDescription: String? {
        switch self {
        case .invalidServer:
            "Enter your team's server address, like bot.example.com."
        case .serverUnreachable(let detail):
            "Couldn't reach that server. \(detail)"
        case .unknownAccount:
            "No account for that email here. Ask an admin to invite you."
        case .invalidEmail:
            "That doesn't look like an email address."
        case .sendFailed:
            "The server couldn't send the email. Try again in a moment."
        case .rateLimited:
            "Too many attempts. Wait a minute and try again."
        case .wrongCode:
            "That code is wrong or has expired."
        case .unexpected(let status):
            "The server gave an unexpected answer (\(status))."
        }
    }
}

/// The two-step email-code sign-in, against the same endpoints the web login
/// page posts to.
struct LoginService: Sendable {
    let server: URL
    var session: URLSession = HTTPSession.shared

    /// Confirms there is a tiga-bot server at this address before an email is
    /// asked for, so a typo fails as "couldn't reach" rather than as a
    /// confusing login error.
    func checkServer() async throws {
        var request = URLRequest(url: server.appending(path: "/healthcheck"))
        request.timeoutInterval = 15
        do {
            let (_, response) = try await session.data(for: request)
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            guard (200..<300).contains(status) else {
                throw LoginError.serverUnreachable("It answered \(status).")
            }
        } catch let error as LoginError {
            throw error
        } catch {
            throw LoginError.serverUnreachable(error.localizedDescription)
        }
    }

    /// Step 1: asks the server to email a code.
    func requestCode(email: String) async throws {
        let (_, response) = try await post("/auth/login", form: ["email": email])
        let outcome = LoginResponse.classifyEmailStep(
            status: response.statusCode,
            location: response.value(forHTTPHeaderField: "Location")
        )
        switch outcome {
        case .codeSent: return
        case .unknownAccount: throw LoginError.unknownAccount
        case .invalidEmail: throw LoginError.invalidEmail
        case .sendFailed: throw LoginError.sendFailed
        case .rateLimited: throw LoginError.rateLimited
        case .unexpected(let status): throw LoginError.unexpected(status: status)
        }
    }

    /// Step 2: trades the code for a session.
    func submitCode(_ code: String) async throws -> SessionCookie {
        let (_, response) = try await post("/auth/enter-code", form: ["code": code])
        let cookie = SessionCookie.from(response: response, server: server)
        let outcome = LoginResponse.classifyCodeStep(
            status: response.statusCode,
            location: response.value(forHTTPHeaderField: "Location"),
            hasSessionCookie: cookie != nil
        )
        switch outcome {
        case .signedIn:
            guard let cookie else { throw LoginError.unexpected(status: response.statusCode) }
            return cookie
        case .wrongCode: throw LoginError.wrongCode
        case .rateLimited: throw LoginError.rateLimited
        case .unexpected(let status): throw LoginError.unexpected(status: status)
        }
    }

    private func post(_ path: String, form: [String: String]) async throws -> (Data, HTTPURLResponse) {
        var request = URLRequest(url: server.appending(path: path))
        request.httpMethod = "POST"
        request.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        request.httpBody = Data(Self.formEncode(form).utf8)
        do {
            let (data, response) = try await session.data(for: request)
            guard let http = response as? HTTPURLResponse else {
                throw LoginError.unexpected(status: 0)
            }
            return (data, http)
        } catch let error as LoginError {
            throw error
        } catch {
            throw LoginError.serverUnreachable(error.localizedDescription)
        }
    }

    static func formEncode(_ fields: [String: String]) -> String {
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        return fields
            .sorted { $0.key < $1.key }
            .map { key, value in
                let encoded = value.addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
                return "\(key)=\(encoded)"
            }
            .joined(separator: "&")
    }
}
