import XCTest
@testable import TigaBot

final class ServerURLTests: XCTestCase {
    func testBareHostBecomesHTTPS() {
        XCTAssertEqual(ServerURL.normalize("bot.example.com")?.absoluteString, "https://bot.example.com")
        XCTAssertEqual(ServerURL.normalize("  bot.example.com/agent#/agents ")?.absoluteString, "https://bot.example.com")
    }

    func testLocalHostsDefaultToHTTP() {
        XCTAssertEqual(ServerURL.normalize("localhost:3000")?.absoluteString, "http://localhost:3000")
        XCTAssertEqual(ServerURL.normalize("192.168.1.20:3000")?.absoluteString, "http://192.168.1.20:3000")
        XCTAssertEqual(ServerURL.normalize("mikes-mac.local:3000")?.absoluteString, "http://mikes-mac.local:3000")
    }

    func testExplicitSchemeIsKeptAndPathDropped() {
        XCTAssertEqual(ServerURL.normalize("http://localhost:3000/login")?.absoluteString, "http://localhost:3000")
        XCTAssertEqual(ServerURL.normalize("HTTPS://Bot.Example.com/")?.scheme, "https")
        XCTAssertEqual(ServerURL.normalize("https://user:pw@bot.example.com")?.absoluteString, "https://bot.example.com")
    }

    func testRejectsNonsense() {
        XCTAssertNil(ServerURL.normalize(""))
        XCTAssertNil(ServerURL.normalize("   "))
        XCTAssertNil(ServerURL.normalize("ftp://bot.example.com"))
    }
}
