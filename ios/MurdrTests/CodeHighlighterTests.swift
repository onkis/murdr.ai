import XCTest
@testable import Murdr

final class CodeHighlighterTests: XCTestCase {
    private func pieces(_ code: String, _ language: String?, _ kind: CodeHighlighter.Kind) -> [String] {
        let tokens = CodeHighlighter.tokens(in: code, language: language)
        XCTAssertEqual(tokens.map(\.text).joined(), code, "highlighting must not change the code")
        return tokens.filter { $0.kind == kind }.map(\.text)
    }

    func testPython() {
        let code = "for x in y:  # loop\n    s = \"\"\"a\nb\"\"\" + 'it\\'s' + 1.5"
        XCTAssertEqual(pieces(code, "python", .keyword), ["for", "in"])
        XCTAssertEqual(pieces(code, "python", .comment), ["# loop"])
        XCTAssertEqual(pieces(code, "python", .string), ["\"\"\"a\nb\"\"\"", "'it\\'s'"])
        XCTAssertEqual(pieces(code, "python", .number), ["1.5"])
    }

    func testGo() {
        let code = "func a() { /* b\nc */ return `x\ny` } // z"
        XCTAssertEqual(pieces(code, "go", .keyword), ["func", "return"])
        XCTAssertEqual(pieces(code, "go", .comment), ["/* b\nc */", "// z"])
        XCTAssertEqual(pieces(code, "go", .string), ["`x\ny`"])
    }

    func testShellHashInsideAWordIsNotAComment() {
        XCTAssertEqual(pieces("echo $# a#b # c", "bash", .comment), ["# c"])
        XCTAssertEqual(pieces("curl https://a.com/b", "bash", .comment), [])
    }

    func testSQLIgnoresCase() {
        XCTAssertEqual(pieces("SELECT a from b -- c", "sql", .keyword), ["SELECT", "from"])
    }

    func testKeys() {
        XCTAssertEqual(pieces("{\"a\": \"b\", \"c\":1}", "json", .key), ["\"a\"", "\"c\""])
        XCTAssertEqual(pieces("my-image: go:1.27\nb: true", "yaml", .key), ["my-image", "b"])
    }

    func testUnterminatedStringStopsAtTheLineEnd() {
        XCTAssertEqual(pieces("a = \"b\nreturn", "go", .keyword), ["return"])
        XCTAssertEqual(pieces("\"a\\", "go", .string), ["\"a\\"])
    }

    func testUnknownLanguageIsPlain() {
        XCTAssertEqual(CodeHighlighter.tokens(in: "if x", language: nil), [.init(kind: .plain, text: "if x")])
        XCTAssertEqual(CodeHighlighter.tokens(in: "if x", language: "nope"), [.init(kind: .plain, text: "if x")])
        XCTAssertEqual(CodeHighlighter.tokens(in: "", language: "go"), [])
    }
}
