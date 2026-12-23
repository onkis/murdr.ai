import Foundation
import Observation

/// Owns the signed-in sessions: one per saved server, one of them active.
///
/// murdr.ai authenticates people with a server-side session and a cookie
/// (`middleware.RequiresUser`); there is no token endpoint. So the app signs in
/// the way the web login page does — email, then an emailed code — and keeps
/// the resulting `murdr_session` cookie in the Keychain as its credential for that server.
///
/// Google and Microsoft sign-in are not available here: that flow finishes on a
/// web page and has no way to hand a session back to an app.
@MainActor
@Observable
final class AuthStore {
    enum Phase: Equatable {
        /// Launch: checking whether the saved session still works.
        case restoring
        case signedOut
        /// No active server, but others are saved to pick from.
        case choosingServer
        case signedIn
    }

    private var isRestoring = true
    private var list = ServerList()

    /// Shown on the login and server screens, e.g. after a session expired.
    var notice: String?

    var phase: Phase {
        if isRestoring { return .restoring }
        return switch list.landing {
        case .signedIn: .signedIn
        case .choose: .choosingServer
        case .login: .signedOut
        }
    }

    var servers: [SavedServer] { list.servers }
    var active: SavedServer? { list.active }
    var user: CurrentUser? { active?.user }
    var org: Org? { active?.org }
    var serverURL: URL? { list.activeServer }

    func saved(_ server: URL) -> SavedServer? { list[server] }

    /// A client carrying the current session on `server`. Built on demand, so
    /// it always reflects the latest sign-in state.
    ///
    /// Screens name the server they were opened for instead of asking for the
    /// active one: a task that outlives a switch must not send one server's ids
    /// to another.
    func client(for server: URL) -> APIClient {
        client(cookie: list[server]?.cookie)
    }

    private func client(cookie: SessionCookie?) -> APIClient {
        APIClient(
            cookie: cookie,
            onUnauthorized: { [weak self] rejected in
                Task { @MainActor in self?.sessionRejected(rejected) }
            },
            onCookieRefreshed: { [weak self] refreshed in
                guard let cookie else { return }
                Task { @MainActor in self?.update { $0.refresh(cookie, with: refreshed) } }
            }
        )
    }

    // MARK: - Launch

    /// Reloads the saved servers and asks the active one whether its session
    /// still holds.
    ///
    /// Only a 401 ends it. Any other failure (no network, server down) keeps
    /// the session, so being offline at launch does not throw away a login.
    func restore() async {
        guard isRestoring else { return }
        list = ServerListStore.load()
        expireOutdated()
        defer { isRestoring = false }
        guard let active, let cookie = active.cookie else { return }
        do {
            let user = try await client(for: active.server).currentUser()
            update { $0.updateProfile(of: active.server, signInID: active.signInID, user: user, org: nil) }
        } catch APIError.unauthorized {
            sessionRejected(cookie)
        } catch {
            // Kept; see above.
        }
        Task { await refreshProfile() }
    }

    // MARK: - Sign in

    /// Step 1. Remembers the server and asks it to email a code.
    func requestCode(email: String, server rawServer: String) async throws -> URL {
        guard let server = ServerURL.normalize(rawServer) else { throw LoginError.invalidServer }
        let login = LoginService(server: server)
        try await login.checkServer()
        ServerURL.store(server)
        try await login.requestCode(email: email.trimmingCharacters(in: .whitespacesAndNewlines))
        return server
    }

    /// Step 2. Trades the code for a session, saves it and makes it active.
    func submitCode(_ code: String, email: String, server: URL) async throws {
        let issued = try await LoginService(server: server)
            .submitCode(code.trimmingCharacters(in: .whitespacesAndNewlines))

        // The profile comes first: the agents list needs the user's id to ask
        // for "Mine". Going without it is still better than failing a sign-in.
        let fresh = client(cookie: issued)
        async let user = try? fresh.currentUser()
        async let org = try? fresh.org()
        let entry = await SavedServer(
            server: server,
            cookie: issued,
            email: email.trimmingCharacters(in: .whitespacesAndNewlines),
            user: user,
            org: org
        )

        let replaced = list[server]?.cookie
        update { $0.signIn(entry) }
        notice = nil
        if let replaced {
            let old = client(cookie: replaced)
            Task { await old.logout() }
        }
    }

    /// Reloads the active server's user and org. Failures are left for the
    /// screens to surface; identity is not required to use the app.
    func refreshProfile() async {
        guard let active else { return }
        let client = client(for: active.server)
        async let user = try? client.currentUser()
        async let org = try? client.org()
        let (fetchedUser, fetchedOrg) = await (user, org)
        update {
            $0.updateProfile(of: active.server, signInID: active.signInID, user: fetchedUser, org: fetchedOrg)
        }
    }

    // MARK: - Switching

    func switchTo(_ server: URL) {
        update { $0.activate(server) }
        if serverURL == server { notice = nil }
    }

    // MARK: - Ending sessions

    /// Signs out of one server and takes it off the list.
    func signOut(of server: URL) async {
        let ending = client(for: server)
        if server == serverURL { notice = nil }
        update { $0.remove(server) }
        // Best effort: the local session is gone either way.
        await ending.logout()
    }

    /// Ends sessions that ran out while the app was not looking. Requests are
    /// not sent with an outdated cookie, so no 401 would report them.
    func expireOutdated() {
        endSessions { $0.expireOutdated() }
    }

    /// The server answered 401 for `rejected`.
    private func sessionRejected(_ rejected: SessionCookie) {
        endSessions { $0.expire(rejected) }
    }

    private func endSessions(_ change: (inout ServerList) -> Void) {
        let before = active
        update(change)
        if let before, serverURL == nil {
            notice = "Your session on \(before.title) has expired. Sign in again."
        }
    }

    private func update(_ change: (inout ServerList) -> Void) {
        var changed = list
        change(&changed)
        guard changed != list else { return }
        list = changed
        ServerListStore.save(changed)
    }
}
