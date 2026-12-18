import XCTest
@testable import Murdr

final class SessionCookieTests: XCTestCase {
    private let server = URL(string: "https://murdr.example.com")!

    func testReadsSessionCookieAmongOthers() throws {
        let expires = "Wed, 01 Jan 2099 00:00:00 GMT"
        let header = "chrome_ext_token=lax123; Path=/; Expires=\(expires); HttpOnly; Secure; SameSite=Lax, "
            + "murdr_session=abc+/=123; Path=/; Max-Age=2592000; Expires=\(expires); HttpOnly; Secure; SameSite=Strict"
        let cookie = try XCTUnwrap(SessionCookie.from(headerFields: ["Set-Cookie": header], server: server))

        XCTAssertEqual(cookie.value, "abc+/=123")
        XCTAssertEqual(cookie.server, server)
        XCTAssertEqual(cookie.headerValue, "murdr_session=abc+/=123")
        XCTAssertFalse(cookie.isExpired)
        XCTAssertNotNil(cookie.expiresAt)
    }

    func testReadsLegacySessionCookie() throws {
        let expires = "Wed, 01 Jan 2099 00:00:00 GMT"
        let header = "tiga_bot_session=legacy123; Path=/; Max-Age=2592000; Expires=\(expires); HttpOnly; Secure; SameSite=Strict"
        let cookie = try XCTUnwrap(SessionCookie.from(headerFields: ["Set-Cookie": header], server: server))

        XCTAssertEqual(cookie.value, "legacy123")
        XCTAssertEqual(cookie.headerValue, "tiga_bot_session=legacy123")
    }

    func testNoSessionCookie() {
        XCTAssertNil(SessionCookie.from(headerFields: [:], server: server))
        XCTAssertNil(SessionCookie.from(
            headerFields: ["Set-Cookie": "other=1; Path=/"], server: server
        ))
    }

    func testClearedCookieIsNotASession() {
        // How the server removes the cookie on logout.
        let header = "murdr_session=gone; Path=/; Max-Age=-1; Expires=Thu, 01 Jan 1970 00:00:00 GMT"
        XCTAssertNil(SessionCookie.from(headerFields: ["Set-Cookie": header], server: server))
    }

    func testWorksForPlainHTTPDevServer() throws {
        let dev = URL(string: "http://localhost:3000")!
        let cookie = try XCTUnwrap(SessionCookie.from(
            headerFields: ["Set-Cookie": "murdr_session=dev; Path=/; Max-Age=2592000; HttpOnly; SameSite=Strict"],
            server: dev
        ))
        XCTAssertEqual(cookie.value, "dev")
        XCTAssertEqual(cookie.server, dev)
    }

    func testExpiry() {
        let past = SessionCookie(value: "x", expiresAt: .now.addingTimeInterval(-60), server: server)
        let future = SessionCookie(value: "x", expiresAt: .now.addingTimeInterval(60), server: server)
        let none = SessionCookie(value: "x", expiresAt: nil, server: server)
        XCTAssertTrue(past.isExpired)
        XCTAssertFalse(future.isExpired)
        XCTAssertFalse(none.isExpired)
    }

    func testKeychainRoundTrip() throws {
        SessionCookieStore.clear()
        addTeardownBlock { SessionCookieStore.clear() }
        XCTAssertNil(SessionCookieStore.load())

        let expiresAt = Date(timeIntervalSince1970: 4_000_000_000)
        let saved = SessionCookie(value: "abc+/=123", expiresAt: expiresAt, server: server)
        SessionCookieStore.save(saved)
        XCTAssertEqual(SessionCookieStore.load(), saved)

        // Saving a cookie with no expiry must not leave the old one behind.
        let sessionOnly = SessionCookie(value: "next", expiresAt: nil, server: URL(string: "http://localhost:3000")!)
        SessionCookieStore.save(sessionOnly)
        XCTAssertEqual(SessionCookieStore.load(), sessionOnly)

        SessionCookieStore.clear()
        XCTAssertNil(SessionCookieStore.load())
    }
}
