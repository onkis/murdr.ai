import XCTest
@testable import Murdr

final class ServerListTests: XCTestCase {
    private let a = URL(string: "https://a.example.com")!
    private let b = URL(string: "http://localhost:3000")!

    private func entry(_ server: URL, _ value: String = "cookie", expiresIn: TimeInterval = 600) -> SavedServer {
        SavedServer(
            server: server,
            cookie: SessionCookie(value: value, expiresAt: .now.addingTimeInterval(expiresIn), server: server),
            email: "me@example.com"
        )
    }

    private func list(_ entries: SavedServer...) -> ServerList {
        var list = ServerList()
        for entry in entries { list.signIn(entry) }
        return list
    }

    private func user(_ name: String) -> CurrentUser {
        CurrentUser(id: name, name: name, email: "\(name)@example.com")
    }

    // MARK: - Signing in and switching

    func testSignInAddsAndActivates() {
        let list = list(entry(a), entry(b))
        XCTAssertEqual(list.servers.map(\.server), [a, b])
        XCTAssertEqual(list.activeServer, b)
        XCTAssertEqual(list.landing, .signedIn)
    }

    func testSignInAgainReplacesInPlace() {
        let list = list(entry(a, "old"), entry(b), entry(a, "new"))
        XCTAssertEqual(list.servers.map(\.server), [a, b])
        XCTAssertEqual(list[a]?.cookie?.value, "new")
        XCTAssertEqual(list.activeServer, a)
    }

    func testActivateNeedsASession() throws {
        var list = list(entry(a), entry(b))
        list.activate(a)
        XCTAssertEqual(list.activeServer, a)

        list.expire(try XCTUnwrap(list[b]?.cookie))
        list.activate(b)
        XCTAssertEqual(list.activeServer, a)
        list.activate(URL(string: "https://unknown.example.com")!)
        XCTAssertEqual(list.activeServer, a)
    }

    // MARK: - Ending sessions

    func testRemove() {
        var list = list(entry(a), entry(b))
        list.remove(a)
        XCTAssertEqual(list.activeServer, b, "removing another server leaves the active one")
        list.remove(b)
        XCTAssertEqual(list, ServerList())
        XCTAssertEqual(list.landing, .login)
    }

    func testEndingTheActiveOneAsksWhichIsNext() throws {
        var removed = list(entry(a), entry(b))
        removed.remove(b)
        XCTAssertNil(removed.activeServer)
        XCTAssertEqual(removed.landing, .choose)

        var expired = list(entry(a), entry(b))
        expired.expire(try XCTUnwrap(expired[b]?.cookie))
        XCTAssertEqual(expired.landing, .choose)
        expired.expire(try XCTUnwrap(expired[a]?.cookie))
        XCTAssertEqual(expired.landing, .choose, "two ended sessions are still a choice")
    }

    func testExpireKeepsTheOnlyServerForLogin() throws {
        var list = list(entry(a))
        list.expire(try XCTUnwrap(list[a]?.cookie))
        XCTAssertEqual(list.landing, .login)
        XCTAssertEqual(list.servers.first?.accountEmail, "me@example.com")
        XCTAssertEqual(list.servers.first?.isConnected, false)
    }

    func testExpireOutdated() {
        var list = list(entry(a), entry(b, expiresIn: -1))
        list.expireOutdated()
        XCTAssertNil(list.activeServer)
        XCTAssertEqual(list[a]?.isConnected, true)
        XCTAssertNil(list[b]?.cookie)
    }

    // MARK: - Late answers

    func testAnswersForAReplacedSessionAreIgnored() throws {
        let old = entry(a, "old")
        let oldCookie = try XCTUnwrap(old.cookie)
        var list = list(old, entry(a, "new"))
        let before = list

        list.expire(oldCookie)
        list.refresh(oldCookie, with: SessionCookie(value: "late", expiresAt: nil, server: a))
        list.updateProfile(of: a, signInID: old.signInID, user: user("old"), org: nil)
        XCTAssertEqual(list, before)
    }

    func testProfileSurvivesACookieRefresh() throws {
        let first = entry(a, "one")
        var list = list(first)
        list.refresh(try XCTUnwrap(first.cookie), with: SessionCookie(value: "two", expiresAt: nil, server: a))
        list.updateProfile(of: a, signInID: first.signInID, user: user("me"), org: Org(id: "1", name: "Team"))
        XCTAssertEqual(list[a]?.cookie?.value, "two")
        XCTAssertEqual(list.active?.user?.name, "me")
        XCTAssertEqual(list.active?.title, "Team")

        // A failed reload keeps what is known.
        list.updateProfile(of: a, signInID: first.signInID, user: nil, org: nil)
        XCTAssertEqual(list.active?.user?.name, "me")
    }

    // MARK: - Keychain

    func testKeychainRoundTrip() {
        ServerListStore.clear()
        addTeardownBlock { ServerListStore.clear() }
        XCTAssertEqual(ServerListStore.load(), ServerList())

        var saved = entry(a, "abc+/=123")
        saved.user = user("me")
        saved.org = Org(id: "1", name: "Team")
        let list = list(saved, entry(b))
        ServerListStore.save(list)
        XCTAssertEqual(ServerListStore.load(), list)
    }

    func testMigratesTheSingleSession() throws {
        ServerListStore.clear()
        addTeardownBlock { ServerListStore.clear() }
        KeychainStore.save("abc+/=123", for: .sessionCookie)
        KeychainStore.save("https://A.example.com", for: .sessionServer)
        KeychainStore.save("4000000000.0", for: .sessionExpiry)

        let list = ServerListStore.load()
        XCTAssertEqual(list.activeServer, a)
        XCTAssertEqual(list.active?.cookie, SessionCookie(
            value: "abc+/=123", expiresAt: Date(timeIntervalSince1970: 4_000_000_000), server: a
        ))
        XCTAssertNil(KeychainStore.read(.sessionCookie))
        XCTAssertEqual(ServerListStore.load(), list, "the second launch reads the new item")
    }
}
