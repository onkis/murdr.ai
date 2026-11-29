import XCTest
@testable import TigaBot

final class LoginResponseTests: XCTestCase {
    // MARK: Email step (POST /auth/login)

    func testEmailStepCodeSent() {
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 301, location: "/login-code"), .codeSent)
        XCTAssertEqual(
            LoginResponse.classifyEmailStep(status: 302, location: "https://bot.example.com/login-code"),
            .codeSent
        )
    }

    func testEmailStepRerenderedLoginPageMeansNoAccount() {
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 200, location: nil), .unknownAccount)
    }

    func testEmailStepErrors() {
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 400, location: nil), .invalidEmail)
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 503, location: nil), .sendFailed)
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 429, location: nil), .rateLimited)
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 500, location: nil), .unexpected(status: 500))
    }

    func testEmailStepRedirectElsewhereIsNotSuccess() {
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 302, location: "/agent"), .unexpected(status: 302))
        XCTAssertEqual(LoginResponse.classifyEmailStep(status: 301, location: nil), .unexpected(status: 301))
    }

    // MARK: Code step (POST /auth/enter-code)

    func testCodeStepSignedInNeedsRedirectAndCookie() {
        XCTAssertEqual(
            LoginResponse.classifyCodeStep(status: 302, location: "/agent", hasSessionCookie: true), .signedIn
        )
        XCTAssertEqual(
            LoginResponse.classifyCodeStep(status: 302, location: "/agent", hasSessionCookie: false),
            .unexpected(status: 302)
        )
        XCTAssertEqual(
            LoginResponse.classifyCodeStep(status: 302, location: "/login", hasSessionCookie: true),
            .unexpected(status: 302)
        )
    }

    func testCodeStepErrors() {
        XCTAssertEqual(LoginResponse.classifyCodeStep(status: 401, location: nil, hasSessionCookie: false), .wrongCode)
        XCTAssertEqual(LoginResponse.classifyCodeStep(status: 429, location: nil, hasSessionCookie: false), .rateLimited)
        XCTAssertEqual(
            LoginResponse.classifyCodeStep(status: 500, location: nil, hasSessionCookie: false),
            .unexpected(status: 500)
        )
    }

    // MARK: Form body

    func testFormEncodingEscapesReservedCharacters() {
        XCTAssertEqual(LoginService.formEncode(["email": "a+b@example.com"]), "email=a%2Bb%40example.com")
        XCTAssertEqual(LoginService.formEncode(["code": "AB 1&2="]), "code=AB%201%262%3D")
    }
}
