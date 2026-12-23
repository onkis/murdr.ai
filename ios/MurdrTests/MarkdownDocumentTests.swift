import XCTest
@testable import Murdr

final class MarkdownDocumentTests: XCTestCase {
    private func blocks(_ source: String) -> [MarkdownBlock] { MarkdownDocument(source).blocks }

    private func text(_ block: MarkdownBlock) -> String {
        switch block.content {
        case .paragraph(let text), .heading(_, let text): String(text.characters)
        case .code(_, let code): code
        case .math(let formula, _): String(formula.inline.characters)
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

    func testTypesetsInlineMathWhereverTextGoes() {
        let source = #"""
            # On \(\sigma\)

            weights \( \theta_i \)\(x\) and **\(a_b\)**, `\(x\)`

            - item \(\alpha\)

            | \(|x|\) |
            |---|
            | \(\mu\) |
            """#
        XCTAssertEqual(blocks(source).map(text), ["On σ", #"weights θix and ab, \(x\)"#, "item α", "|x|\nμ"])

        guard case .paragraph(let content) = blocks(source)[1].content else { return XCTFail("not a paragraph") }
        let code = content.runs.filter { $0.inlinePresentationIntent?.contains(.code) == true }
        XCTAssertEqual(code.map { String(content[$0.range].characters) }, [#"\(x\)"#])
        XCTAssertTrue(code.allSatisfy { $0[MathStyleAttribute.self] == nil })
        let bold = content.runs.filter { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true }
        XCTAssertEqual(bold.map { String(content[$0.range].characters) }, ["a", "b"])
    }

    func testUnsupportedMathKeepsItsSource() {
        let source = #"see \(\unknown{x}\) here"#
        XCTAssertEqual(blocks(source).map(text), [source])
        let display = "\\begin{aligned}\na &= b\n\\end{aligned}"
        XCTAssertEqual(blocks("\\[\n\(display)\n\\]")[0].content, .code(language: "latex", display))
    }

    func testDisplayMathStaysInItsListItem() {
        let result = blocks("1. evaluate:\n   \\[\n   R_i\n   = R(\\theta)\n   \\]\n2. next")
        XCTAssertEqual(result.map(text), ["evaluate:", "Ri\u{A0}= R(θ)", "next"])
        guard case .math(_, source: "R_i\n= R(\\theta)") = result[1].content else { return XCTFail("not math") }
        XCTAssertEqual(result[1].listDepth, 1)
        XCTAssertEqual(result.map(\.marker), ["1.", nil, "2."])
        guard case .math(_, source: "x^2") = blocks("$$x^2$$")[0].content else { return XCTFail("not math") }
    }

    func testMathInsideCodeAndPricesAreLeftAlone() {
        let source = "`\\(x\\)` from $5 to $10\n```latex\n\\[\nx\n\\]\n```"
        XCTAssertEqual(MarkdownDocument.protectingMath(source), .init(markdown: source))
        XCTAssertEqual(blocks(source)[1].content, .code(language: "latex", "\\[\nx\n\\]"))
        // Indented code, which only the parser can recognize.
        XCTAssertEqual(blocks("    f \\(x\\)")[0].content, .code(language: nil, "f \\(x\\)"))
    }

    func testUnfinishedMathKeepsItsDelimiter() {
        XCTAssertEqual(blocks(#"so \( x"#).map(text), [#"so \( x"#])
        XCTAssertEqual(blocks("so\n\\[\nx").map(text), ["so\n\\[\nx"])
    }

    func testEmpty() {
        XCTAssertEqual(blocks(""), [])
    }
}
