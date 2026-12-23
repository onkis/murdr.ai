import Foundation

/// A server this device has signed in to, and the account used there.
///
/// It outlives its session: once that ends without the person asking, the entry
/// stays so signing in again does not mean typing the address again.
struct SavedServer: Codable, Equatable, Identifiable, Sendable {
    /// A normalized origin (`ServerURL.normalize`). There is one entry per server.
    let server: URL
    /// Nil once the session has ended.
    var cookie: SessionCookie?
    /// The address typed at sign-in. Nil for a session saved before the app
    /// kept it, until the profile loads.
    var email: String?
    /// The last known profile, so switching shows it without waiting.
    var user: CurrentUser?
    var org: Org?
    /// Changes with every sign-in, unlike the cookie, which the server may also
    /// replace mid-session. Tells whether a late answer is still about this one.
    var signInID = UUID()

    var id: URL { server }
    var isConnected: Bool { cookie.map { !$0.isExpired } ?? false }
    var accountEmail: String? { user?.email ?? email }
    var address: String { ServerURL.label(for: server) }
    /// The team's name, or the address until it is known.
    var title: String { org?.name ?? address }
}

/// The saved servers and which one the app is showing.
struct ServerList: Codable, Equatable, Sendable {
    /// What the app should show for this list.
    enum Landing: Equatable {
        case signedIn, choose, login
    }

    private(set) var servers: [SavedServer] = []
    /// Nil when nobody is signed in, or the active session ended and the person
    /// has not picked another server yet.
    private(set) var activeServer: URL?

    var active: SavedServer? { activeServer.flatMap { self[$0] } }

    var landing: Landing {
        if activeServer != nil { return .signedIn }
        // A choice of one ended session is no choice: go straight to login.
        if servers.count > 1 || servers.contains(where: \.isConnected) { return .choose }
        return .login
    }

    subscript(server: URL) -> SavedServer? {
        servers.first { $0.server == server }
    }

    /// Adds a fresh sign-in, or replaces the entry for the same server in place,
    /// and makes it active.
    mutating func signIn(_ entry: SavedServer) {
        if let index = index(of: entry.server) {
            servers[index] = entry
        } else {
            servers.append(entry)
        }
        activeServer = entry.server
    }

    /// Does nothing for a server that needs a new sign-in first.
    mutating func activate(_ server: URL) {
        guard self[server]?.isConnected == true else { return }
        activeServer = server
    }

    mutating func remove(_ server: URL) {
        servers.removeAll { $0.server == server }
        if activeServer == server { activeServer = nil }
    }

    /// Ends the session that holds `cookie`. Ignored when it has already been
    /// replaced, so a slow request cannot end a newer session.
    mutating func expire(_ cookie: SessionCookie) {
        guard let index = index(of: cookie.server), servers[index].cookie?.value == cookie.value else { return }
        servers[index].cookie = nil
        if activeServer == cookie.server { activeServer = nil }
    }

    /// Ends every session that is past its expiry date.
    mutating func expireOutdated() {
        for cookie in servers.compactMap(\.cookie) where cookie.isExpired { expire(cookie) }
    }

    /// Swaps in the cookie the server sent to replace `old`.
    mutating func refresh(_ old: SessionCookie, with new: SessionCookie) {
        guard let index = index(of: old.server), servers[index].cookie?.value == old.value else { return }
        servers[index].cookie = new
    }

    /// Records a profile fetched during the sign-in `signInID`.
    mutating func updateProfile(of server: URL, signInID: UUID, user: CurrentUser?, org: Org?) {
        guard let index = index(of: server), servers[index].signInID == signInID else { return }
        if let user { servers[index].user = user }
        if let org { servers[index].org = org }
    }

    private func index(of server: URL) -> Int? {
        servers.firstIndex { $0.server == server }
    }
}

/// Keeps the list in the Keychain, as one item because it holds the session
/// cookies, so a relaunch stays signed in.
enum ServerListStore {
    static func save(_ list: ServerList) {
        guard let data = try? JSONEncoder().encode(list) else { return }
        KeychainStore.save(String(decoding: data, as: UTF8.self), for: .serverList)
    }

    static func load() -> ServerList {
        if let json = KeychainStore.read(.serverList),
           let list = try? JSONDecoder().decode(ServerList.self, from: Data(json.utf8)) {
            return list
        }
        return migrateSingleSession()
    }

    static func clear() {
        KeychainStore.delete(.serverList)
        clearSingleSession()
    }

    /// Versions before the server list kept one session in three items.
    private static func migrateSingleSession() -> ServerList {
        var list = ServerList()
        guard let value = KeychainStore.read(.sessionCookie), !value.isEmpty,
              let server = KeychainStore.read(.sessionServer).flatMap(ServerURL.normalize)
        else { return list }
        let expiresAt = KeychainStore.read(.sessionExpiry)
            .flatMap(TimeInterval.init)
            .map(Date.init(timeIntervalSince1970:))
        let cookie = SessionCookie(value: value, expiresAt: expiresAt, server: server)
        list.signIn(SavedServer(server: server, cookie: cookie))
        save(list)
        // Only once the new item is really there, so a failed save loses nothing.
        if KeychainStore.read(.serverList) != nil { clearSingleSession() }
        return list
    }

    private static func clearSingleSession() {
        KeychainStore.delete(.sessionCookie)
        KeychainStore.delete(.sessionServer)
        KeychainStore.delete(.sessionExpiry)
    }
}
