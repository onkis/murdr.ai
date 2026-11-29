import Foundation
import Observation

/// Owns the signed-in session.
///
/// tiga-bot authenticates people with a server-side session and a cookie
/// (`middleware.RequiresUser`); there is no token endpoint. So the app signs in
/// the way the web login page does — email, then an emailed code — and keeps
/// the resulting `tiga_bot_session` cookie in the Keychain as its credential.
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
        case signedIn
    }

    private(set) var phase: Phase = .restoring
    private(set) var cookie: SessionCookie?
    private(set) var user: CurrentUser?
    private(set) var org: Org?

    /// Shown on the login screen, e.g. after the session expired.
    var notice: String?

    var isAuthenticated: Bool { phase == .signedIn }
    var serverURL: URL? { cookie?.server }

    /// A client carrying the current session. Built on demand, so it always
    /// reflects the latest sign-in state.
    var client: APIClient {
        APIClient(
            cookie: cookie,
            onUnauthorized: { [weak self] rejected in
                Task { @MainActor in self?.sessionRejected(rejected) }
            },
            onCookieRefreshed: { [weak self] refreshed in
                Task { @MainActor in self?.adoptRefreshed(refreshed) }
            }
        )
    }

    // MARK: - Launch

    /// Reloads the saved session and asks the server whether it still holds.
    ///
    /// Only a 401 signs out. Any other failure (no network, server down) keeps
    /// the session, so being offline at launch does not throw away a login.
    func restore() async {
        guard let saved = SessionCookieStore.load(), !saved.isExpired else {
            SessionCookieStore.clear()
            phase = .signedOut
            return
        }
        cookie = saved
        do {
            user = try await client.currentUser()
            phase = .signedIn
            await loadOrg()
        } catch APIError.unauthorized {
            clear()
            notice = "Your session has expired. Sign in again."
            phase = .signedOut
        } catch {
            phase = .signedIn
        }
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

    /// Step 2. Trades the code for a session and saves it.
    func submitCode(_ code: String, server: URL) async throws {
        let issued = try await LoginService(server: server)
            .submitCode(code.trimmingCharacters(in: .whitespacesAndNewlines))
        SessionCookieStore.save(issued)
        cookie = issued
        notice = nil
        phase = .signedIn
        await refreshProfile()
    }

    /// Reloads the signed-in user and org. Failures are left for the screens
    /// to surface; identity is not required to use the app.
    func refreshProfile() async {
        if let fetched = try? await client.currentUser() { user = fetched }
        await loadOrg()
    }

    private func loadOrg() async {
        if let fetched = try? await client.org() { org = fetched }
    }

    // MARK: - Sign out

    func signOut() async {
        let ending = client
        clear()
        phase = .signedOut
        // Best effort: the local session is gone either way.
        await ending.logout()
    }

    /// The server answered 401 for `rejected`. Ignored when that session has
    /// already been replaced, so a slow request from before a fresh sign-in
    /// cannot sign the new session out.
    private func sessionRejected(_ rejected: SessionCookie) {
        guard phase == .signedIn, cookie?.value == rejected.value else { return }
        clear()
        notice = "Your session has expired. Sign in again."
        phase = .signedOut
    }

    private func adoptRefreshed(_ refreshed: SessionCookie) {
        guard phase == .signedIn, cookie?.server == refreshed.server else { return }
        cookie = refreshed
        SessionCookieStore.save(refreshed)
    }

    private func clear() {
        SessionCookieStore.clear()
        cookie = nil
        user = nil
        org = nil
    }
}
