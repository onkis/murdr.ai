import Foundation

/// Thin async wrapper over `URLSession` for the tiga-bot API.
///
/// Every route here sits behind `middleware.RequiresUser`, which reads the
/// session cookie. Each call names the Go handler behind it so the mapping
/// stays checkable against `pkg/router/router.go`.
///
/// A value type holding a snapshot of the session, not a reference to
/// `AuthStore`, so it is `Sendable` and can be used off the main actor.
struct APIClient: Sendable {
    let cookie: SessionCookie?
    private let session: URLSession
    /// Called when the server answers 401 for this client's session.
    private let onUnauthorized: @Sendable (SessionCookie) -> Void
    /// Called when a response replaces the session cookie.
    private let onCookieRefreshed: @Sendable (SessionCookie) -> Void

    init(
        cookie: SessionCookie?,
        session: URLSession = HTTPSession.shared,
        onUnauthorized: @escaping @Sendable (SessionCookie) -> Void = { _ in },
        onCookieRefreshed: @escaping @Sendable (SessionCookie) -> Void = { _ in }
    ) {
        self.cookie = cookie
        self.session = session
        self.onUnauthorized = onUnauthorized
        self.onCookieRefreshed = onCookieRefreshed
    }

    // MARK: - Decoding

    /// Go marshals `time.Time` as RFC 3339 / RFC 3339Nano, with fractional
    /// seconds on some fields and not others, so both spellings have to parse.
    ///
    /// Uses `Date.ISO8601FormatStyle` rather than `ISO8601DateFormatter`
    /// because `dateDecodingStrategy`'s closure is `@Sendable` and the
    /// formatter class is not `Sendable`. The format style is a value type.
    static let decoder: JSONDecoder = {
        let decoder = JSONDecoder()
        let withFraction = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
        let plain = Date.ISO8601FormatStyle()

        decoder.dateDecodingStrategy = .custom { decoder in
            let raw = try decoder.singleValueContainer().decode(String.self)
            if let date = (try? withFraction.parse(raw)) ?? (try? plain.parse(raw)) {
                return date
            }
            throw DecodingError.dataCorrupted(
                .init(codingPath: decoder.codingPath, debugDescription: "Unparseable date: \(raw)")
            )
        }
        return decoder
    }()

    // MARK: - Requests

    private func request(_ path: String, query: [URLQueryItem] = []) throws -> URLRequest {
        guard let cookie, !cookie.isExpired else { throw APIError.notAuthenticated }

        var components = URLComponents(
            url: cookie.server.appending(path: path),
            resolvingAgainstBaseURL: false
        )!
        if !query.isEmpty { components.queryItems = query }

        var request = URLRequest(url: components.url!)
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue(cookie.headerValue, forHTTPHeaderField: "Cookie")
        return request
    }

    /// Checks the status of any response made with this client's session, and
    /// reports a rejected or replaced session to `AuthStore`.
    func validate(_ response: URLResponse, body: @autoclosure () -> String) throws {
        guard let http = response as? HTTPURLResponse else {
            throw APIError.http(status: 0, body: "")
        }
        if let cookie, let refreshed = SessionCookie.from(response: http, server: cookie.server),
           refreshed.value != cookie.value {
            onCookieRefreshed(refreshed)
        }
        switch http.statusCode {
        case 200..<300:
            return
        case 401:
            if let cookie { onUnauthorized(cookie) }
            throw APIError.unauthorized
        case 403:
            throw APIError.forbidden
        default:
            throw APIError.http(status: http.statusCode, body: body())
        }
    }

    private func send<T: Decodable>(_ request: URLRequest, as _: T.Type) async throws -> T {
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch {
            throw APIError.transport(underlying: error)
        }

        try validate(response, body: String(decoding: data, as: UTF8.self))

        do {
            return try Self.decoder.decode(T.self, from: data)
        } catch {
            throw APIError.decoding(underlying: error, path: request.url?.path ?? "?")
        }
    }

    // MARK: - Account

    /// `handlers.GetCurrentUser`
    func currentUser() async throws -> CurrentUser {
        try await send(request("/api/current-user"), as: CurrentUser.self)
    }

    /// `handlers.GetOrgForUser`
    func org() async throws -> Org {
        try await send(request("/api/org"), as: Org.self)
    }

    /// `handlers.HandleLogout`. Answers with a redirect to `/login`, which is
    /// success here; the caller clears its own copy of the session either way.
    func logout() async {
        guard let request = try? request("/logout") else { return }
        _ = try? await session.data(for: request)
    }

    // MARK: - Agents

    /// `handlers.ListOpenHandsAgents`, with today's spend per agent.
    ///
    /// `ownedBy` narrows to one owner. The server only honours it for agent
    /// admins — everyone else is given their own agents regardless.
    func agents(ownedBy userId: String? = nil) async throws -> [Agent] {
        var query = [URLQueryItem(name: "include_spend", value: "true")]
        if let userId, !userId.isEmpty {
            query.append(URLQueryItem(name: "user_id", value: userId))
        }
        return try await send(request("/api/openhands/agents", query: query), as: [Agent].self)
    }

    /// `handlers.ListOpenHandsThreads`
    func threads(agentId: String) async throws -> [AgentThread] {
        try await send(request("/api/openhands/agents/\(agentId)/threads"), as: [AgentThread].self)
    }

    /// `handlers.ListOpenHandsMessageHistory`: one page of whole turns, newest
    /// first. `before` is the id of the oldest prompt already loaded.
    func history(threadId: String, before promptId: String? = nil, turns: Int = 20) async throws -> MessageHistoryPage {
        var query = [URLQueryItem(name: "turns", value: String(turns))]
        if let promptId {
            query.append(URLQueryItem(name: "before", value: promptId))
        }
        return try await send(
            request("/api/openhands/thread/\(threadId)/messages/history", query: query),
            as: MessageHistoryPage.self
        )
    }

    /// `handlers.SubmitOpenHandsMessage`.
    ///
    /// An empty `thread_id` is meaningful: the handler then creates the thread
    /// itself, titled from this message. That is how a conversation should
    /// begin — a thread with no messages is not worth persisting, and the web
    /// client posts `thread_id: ""` for exactly this reason.
    ///
    /// Returns the stored prompt row straight away; the reply arrives on the
    /// stream. Its `agent_convo_thread_id` is how a new conversation learns
    /// the id it was just given. Answers 409 when the agent is not running or
    /// the thread already has a run in progress.
    @discardableResult
    func submit(message: String, agentId: String, threadId: String?) async throws -> AgentMessage {
        var req = try request("/api/openhands/agents/\(agentId)/messages")
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONEncoder().encode([
            "content": message,
            "thread_id": threadId ?? "",
        ])
        return try await send(req, as: AgentMessage.self)
    }

    /// `handlers.StopOpenHandsRun`. Answers 409 when there is nothing to stop.
    func stopRun(threadId: String) async throws {
        var req = try request("/api/openhands/thread/\(threadId)/stop")
        req.httpMethod = "POST"
        _ = try await send(req, as: EmptyResponse.self)
    }

    /// `handlers.StreamOpenHandsMessages`, handed to `AgentMessageStream`.
    ///
    /// The cursor is `Last-Event-ID` when a previous connection saw one, else
    /// `since`. With neither the server replays the thread from its first row.
    func streamRequest(threadId: String, lastEventId: String?, since: Date?) throws -> URLRequest {
        var query: [URLQueryItem] = []
        if lastEventId == nil, let since {
            let stamp = since.formatted(Date.ISO8601FormatStyle(includingFractionalSeconds: true))
            query.append(URLQueryItem(name: "since", value: stamp))
        }
        var req = try request("/api/openhands/thread/\(threadId)/stream", query: query)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        // The server sends a heartbeat every 25s; anything much longer than
        // that with no bytes is a dead connection worth replacing.
        req.timeoutInterval = 75
        if let lastEventId {
            req.setValue(lastEventId, forHTTPHeaderField: "Last-Event-ID")
        }
        return req
    }

    /// Opens the stream's byte sequence on this client's session.
    func bytes(for request: URLRequest) async throws -> (URLSession.AsyncBytes, URLResponse) {
        do {
            return try await session.bytes(for: request)
        } catch {
            throw APIError.transport(underlying: error)
        }
    }
}

/// For endpoints whose body we don't care about.
struct EmptyResponse: Decodable {
    init() {}
    init(from decoder: Decoder) throws {}
}
