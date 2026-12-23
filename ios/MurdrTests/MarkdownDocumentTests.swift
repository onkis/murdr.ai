import XCTest
@testable import Murdr

final class MarkdownDocumentTests: XCTestCase {
    private func blocks(_ source: String) -> [MarkdownBlock] { MarkdownDocument(source).blocks }

    private func text(_ block: MarkdownBlock) -> String {
        switch block.content {
        case .paragraph(let text), .heading(_, let text): String(text.characters)
        case .code(_, let code): code
        case .table(let table): table.rows.map { $0.map { String($0.characters) }.joined(separator: "|") }.joined(separator: "\n")
        case .rule: "---"
        }
    }

    private func links(_ block: MarkdownBlock) -> [String] {
        guard case .paragraph(let text) = block.content else { return [] }
        return text.runs.compactMap { $0.link?.absoluteString }
    }

    func testHeadingsParagraphsAndRules() {
        let result = blocks("## Title\n\nSome **bold** text\n\n---\n\nEnd")
        XCTAssertEqual(result.map(text), ["Title", "Some bold text", "---", "End"])
        guard case .heading(level: 2, _) = result[0].content else { return XCTFail("not a heading") }
        XCTAssertEqual(result.map(\.id), [0, 1, 2, 3])
    }

    func testKeepsSingleLineBreaks() {
        XCTAssertEqual(blocks("one\ntwo").map(text), ["one\ntwo"])
    }

    func testNestedListsMarkOnlyTheFirstBlockOfAnItem() {
        let result = blocks("1. one\n\n   more\n   - nested\n2. two")
        XCTAssertEqual(result.map(text), ["one", "more", "nested", "two"])
        XCTAssertEqual(result.map(\.marker), ["1.", nil, "•", "2."])
        XCTAssertEqual(result.map(\.listDepth), [1, 1, 2, 1])
    }

    func testCodeKeepsItsLanguageAndText() {
        let result = blocks("- item\n  ```Python title=a.py\n  x = 1\n\n  y = 2\n  ```\n\n```\nplain")
        XCTAssertEqual(result[1].content, .code(language: "python", "x = 1\n\ny = 2"))
        XCTAssertEqual(result[1].listDepth, 1)
        // Still streaming: no closing fence yet.
        XCTAssertEqual(result[2].content, .code(language: nil, "plain"))
    }

    func testTablePlacesCellsAroundEmptyOnes() {
        let result = blocks("| a | b | c |\n|---|:-:|--:|\n| 1 |  | `3` |")
        XCTAssertEqual(result.map(text), ["a|b|c\n1||3"])
        guard case .table(let table) = result[0].content else { return XCTFail("not a table") }
        XCTAssertEqual(table.alignments, [.leading, .center, .trailing])
    }

    func testQuotes() {
        let result = blocks("> quoted\n\nnot")
        XCTAssertEqual(result.map(\.quoteDepth), [1, 0])
    }

    func testLinks() {
        XCTAssertEqual(links(blocks("see https://a.com/x and [b](https://b.com)")[0]), ["https://a.com/x", "https://b.com"])
        XCTAssertEqual(links(blocks("`https://a.com`")[0]), [])
    }

    func testDropsUnsafeLinksAndNeverKeepsImages() {
        XCTAssertEqual(links(blocks("[x](javascript:alert) [y](otherapp://z) [z](page)")[0]), [])
        let image = blocks("![chart](https://e.com/i.png)")[0]
        XCTAssertEqual(text(image), "chart")
        XCTAssertEqual(links(image), ["https://e.com/i.png"])
        guard case .paragraph(let content) = image.content else { return XCTFail("not a paragraph") }
        XCTAssertTrue(content.runs.allSatisfy { $0.imageURL == nil })
    }

    func testInlineMathStaysAsWritten() {
        let source = #"weights \( \theta_i \) and \(a_b * c_d\)"#
        XCTAssertEqual(blocks(source).map(text), [source])
    }

    func testDisplayMathInAListBecomesACodeBlock() {
        let result = blocks("1. evaluate:\n   \\[\n   R_i\n   = R(\\theta)\n   \\]\n2. next")
        XCTAssertEqual(result.map(text), ["evaluate:", "R_i\n= R(\\theta)", "next"])
        XCTAssertEqual(result[1].content, .code(language: "latex", "R_i\n= R(\\theta)"))
        XCTAssertEqual(result.map(\.marker), ["1.", nil, "2."])
        XCTAssertEqual(blocks("$$x^2$$")[0].content, .code(language: "latex", "x^2"))
    }

    func testMathInsideCodeAndPricesAreLeftAlone() {
        let source = "`\\(x\\)` from $5 to $10\n```\n\\[\nx\n\\]\n```"
        XCTAssertEqual(MarkdownDocument.protectingMath(source), source)
    }

    func testUnfinishedMathKeepsItsDelimiter() {
        XCTAssertEqual(blocks(#"so \( x"#).map(text), [#"so \( x"#])
        XCTAssertEqual(blocks("so\n\\[\nx").map(text), ["so\n\\[\nx"])
    }

    func testEmpty() {
        XCTAssertEqual(blocks(""), [])
    }
}
