import Foundation

/// One block of an agent's reply, in reading order.
///
/// Lists and quotes are not containers here: a block carries how deep it sits
/// in them, which is all the view needs to indent it.
struct MarkdownBlock: Identifiable, Equatable, Sendable {
    enum Content: Equatable, Sendable {
        case paragraph(AttributedString)
        case heading(level: Int, AttributedString)
        case code(language: String?, String)
        /// A formula on lines of its own, and its LaTeX.
        case math(MathFormula, source: String)
        case table(MarkdownTable)
        case rule
    }

    /// Position in the document. Stable while a reply streams in, because text
    /// only arrives at the end.
    let id: Int
    var content: Content
    var listDepth = 0
    /// "•" or "2." on the first block of a list item.
    var marker: String?
    var quoteDepth = 0
}

struct MarkdownTable: Equatable, Sendable {
    enum Alignment: Sendable { case leading, center, trailing }

    var alignments: [Alignment]
    /// The header first. Every row has one cell per column.
    var rows: [[AttributedString]]
}

/// An agent's reply parsed from Markdown.
///
/// Foundation's parser does the work; this groups its flat list of runs back
/// into blocks. Formulas travel through it as placeholders: see
/// `protectingMath`. One that `MathFormula` cannot read is shown as code.
struct MarkdownDocument: Equatable, Sendable {
    private(set) var blocks: [MarkdownBlock] = []

    init(_ source: String) {
        let protected = Self.protectingMath(source)
        guard let parsed = try? AttributedString(
            markdown: protected.markdown,
            options: .init(
                interpretedSyntax: .full,
                failurePolicy: .returnPartiallyParsedIfPossible
            )
        ) else {
            let text = AttributedString(source).linkingBareURLs()
            blocks = [MarkdownBlock(id: 0, content: .paragraph(text))]
            return
        }
        build(from: parsed, math: protected)
    }

    // MARK: - Runs to blocks

    private mutating func build(from parsed: AttributedString, math: ProtectedMath) {
        var currentLeaf: Int?
        var startedItems: Set<Int> = []

        for run in parsed.runs {
            // Innermost first: a paragraph, then the list item it is in, ...
            let components = run.presentationIntent?.components ?? []
            let table = components.first { if case .table = $0.kind { true } else { false } }
            let leaf = (table ?? components.first)?.identity

            if leaf == nil || leaf != currentLeaf || blocks.isEmpty {
                currentLeaf = leaf
                blocks.append(Self.emptyBlock(
                    id: blocks.count, components: components, startedItems: &startedItems
                ))
            }
            var text = Self.inlineText(parsed[run.range], intent: run.inlinePresentationIntent)
            // The formulas in a code block go back once it is whole.
            if case .code = blocks[blocks.count - 1].content {} else if !math.formulas.isEmpty {
                text = Self.typesettingMath(in: text, math: math)
            }
            blocks[blocks.count - 1].append(text, components: components)
        }

        for index in blocks.indices { blocks[index].finish(math: math) }
    }

    private static func emptyBlock(
        id: Int, components: [PresentationIntent.IntentType], startedItems: inout Set<Int>
    ) -> MarkdownBlock {
        var block = MarkdownBlock(id: id, content: .paragraph(AttributedString()))
        for (index, component) in components.enumerated() {
            switch component.kind {
            case .header(let level):
                block.content = .heading(level: level, AttributedString())
            case .codeBlock(let hint):
                // The hint is the whole info string: "python title=a.py".
                let language = hint?.split(whereSeparator: { " {:,".contains($0) }).first
                block.content = .code(language: language.map { $0.lowercased() }, "")
            case .thematicBreak:
                block.content = .rule
            case .table(let columns):
                block.content = .table(MarkdownTable(alignments: columns.map {
                    switch $0.alignment {
                    case .center: .center
                    case .right: .trailing
                    default: .leading
                    }
                }, rows: []))
            case .blockQuote:
                block.quoteDepth += 1
            case .listItem(let ordinal):
                block.listDepth += 1
                // Only the innermost item, and only its first block.
                guard block.listDepth == 1, startedItems.insert(component.identity).inserted else { break }
                let list = components.dropFirst(index + 1).first
                block.marker = list?.kind == .orderedList ? "\(ordinal)." : "•"
            default:
                break
            }
        }
        return block
    }

    private static func inlineText(
        _ slice: AttributedSubstring, intent: InlinePresentationIntent?
    ) -> AttributedString {
        // Agents break lines on purpose, so a single newline is kept, as on
        // the web.
        if intent?.contains(.softBreak) == true || intent?.contains(.lineBreak) == true {
            return AttributedString("\n")
        }
        var text = AttributedString(slice)
        text.presentationIntent = nil
        // An image is shown as a link to it, and never loaded: its address is
        // the agent's choice, and a request can carry data out.
        if let image = slice.runs.first?.imageURL {
            text.imageURL = nil
            if text.link == nil { text.link = image }
        }
        if let link = text.link {
            let isWebLink = ["http", "https", "mailto"].contains(link.scheme?.lowercased() ?? "")
            text.link = isWebLink ? link : nil
            if isWebLink { text.underlineStyle = .single }
        }
        return text
    }

    /// Puts formulas back in the text of one run, with the run's attributes.
    private static func typesettingMath(in text: AttributedString, math: ProtectedMath) -> AttributedString {
        let pieces = math.pieces(of: String(text.characters))
        guard pieces.contains(where: \.isFormula), let attributes = text.runs.first?.attributes else { return text }
        let intent = attributes.inlinePresentationIntent ?? []

        return pieces.reduce(into: AttributedString()) { result, piece in
            // Inside code a formula is only text.
            if piece.isFormula, !intent.contains(.code), let formula = MathFormula(undelimited(piece.text)) {
                var typeset = formula.inline
                for run in typeset.runs {
                    let own = run.inlinePresentationIntent ?? []
                    typeset[run.range].mergeAttributes(attributes)
                    typeset[run.range].inlinePresentationIntent = own.union(intent)
                }
                result += typeset
            } else {
                var plain = AttributedString(piece.text, attributes: attributes)
                if piece.isFormula { plain.inlinePresentationIntent = intent.union(.code) }
                result += plain
            }
        }
    }

    /// Every delimiter is two characters long.
    fileprivate static func undelimited(_ formula: String) -> String {
        String(formula.dropFirst(2).dropLast(2)).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    // MARK: - Math

    /// Markdown whose formulas are replaced by placeholders.
    struct ProtectedMath: Equatable {
        /// Private-use characters, which Markdown treats like letters.
        static let open: Character = "\u{E000}"
        static let close: Character = "\u{E001}"

        var markdown: String
        /// With their delimiters. A placeholder holds an index into this.
        var formulas: [String] = []

        mutating func placeholder(for formula: String) -> String {
            formulas.append(formula)
            return "\(Self.open)\(formulas.count - 1)\(Self.close)"
        }

        /// The text cut at its placeholders.
        func pieces(of text: String) -> [(text: String, isFormula: Bool)] {
            var pieces: [(String, Bool)] = []
            var rest = text[...]
            while let open = rest.firstIndex(of: Self.open),
                  let close = rest[open...].firstIndex(of: Self.close),
                  let index = Int(rest[rest.index(after: open)..<close]), formulas.indices.contains(index) {
                if open > rest.startIndex { pieces.append((String(rest[..<open]), false)) }
                pieces.append((formulas[index], true))
                rest = rest[rest.index(after: close)...]
            }
            if !rest.isEmpty { pieces.append((String(rest), false)) }
            return pieces
        }

        func restoring(_ text: String) -> String {
            pieces(of: text).map(\.text).joined()
        }
    }

    /// Takes LaTeX out of the way of the Markdown parser.
    ///
    /// To the parser `\(` is an escaped parenthesis and `_` is emphasis, so a
    /// formula would lose its backslashes and more. `\(…\)` becomes a
    /// placeholder in the text; `\[…\]` and `$$…$$` on lines of their own
    /// become one in a fenced block, which keeps them in their list item. A
    /// formula still being written keeps its opening delimiter.
    static func protectingMath(_ source: String) -> ProtectedMath {
        guard source.contains("\\(") || source.contains("\\[") || source.contains("$$") else {
            return ProtectedMath(markdown: source)
        }
        var result = ProtectedMath(markdown: "")
        // A placeholder of the agent's own would be taken for one of ours.
        let lines = source
            .replacingOccurrences(of: String(ProtectedMath.open), with: "\u{FFFD}")
            .components(separatedBy: "\n")
        var output: [String] = []
        var fence: String?
        var index = 0

        while index < lines.count {
            let line = lines[index]
            index += 1

            if let open = fence {
                output.append(line)
                if closesFence(line, open: open) { fence = nil }
                continue
            }
            if let open = openingFence(line) {
                fence = open
                output.append(line)
                continue
            }
            if let (body, next) = displayMath(in: lines, at: index - 1) {
                let indent = String(line.prefix(while: \.isWhitespace))
                output.append(indent + "```" + String(ProtectedMath.open))
                output.append(indent + result.placeholder(for: body))
                output.append(indent + "```")
                index = next
                continue
            }
            output.append(protectingInlineMath(line, in: &result))
        }
        result.markdown = output.joined(separator: "\n")
        return result
    }

    /// A display formula, with its delimiters, that starts on `lines[start]` and ends at
    /// the end of a line, and the index of the line after it.
    private static func displayMath(in lines: [String], at start: Int) -> (String, Int)? {
        let first = lines[start].trimmingCharacters(in: .whitespaces)
        guard let (open, close) = [("\\[", "\\]"), ("$$", "$$")].first(where: { first.hasPrefix($0.0) })
        else { return nil }

        var body: [String] = []
        for index in start..<lines.count {
            var text = lines[index].trimmingCharacters(in: .whitespaces)
            if index == start { text.removeFirst(open.count) }
            guard let end = text.range(of: close) else {
                body.append(text)
                continue
            }
            guard end.upperBound == text.endIndex else { return nil }
            body.append(String(text[..<end.lowerBound]))
            let formula = body
                .map { $0.trimmingCharacters(in: .whitespaces) }
                .filter { !$0.isEmpty }
            return formula.isEmpty ? nil : (open + formula.joined(separator: "\n") + close, index + 1)
        }
        return nil
    }

    private static func protectingInlineMath(_ line: String, in result: inout ProtectedMath) -> String {
        var output = ""
        var rest = line[...]
        while let character = rest.first {
            if character == "`" {
                // A code span: copy it whole.
                let ticks = rest.prefix { $0 == "`" }
                let body = rest[ticks.endIndex...]
                let end = body.range(of: String(ticks))?.upperBound ?? ticks.endIndex
                output += rest[..<end]
                rest = rest[end...]
                continue
            }
            let delimiters = [("\\(", "\\)"), ("\\[", "\\]"), ("$$", "$$")]
            guard let (open, close) = delimiters.first(where: { rest.hasPrefix($0.0) }) else {
                // Take an escaped backslash as a pair, so "\\(" is not math.
                let count = rest.hasPrefix("\\\\") ? 2 : 1
                output += rest.prefix(count)
                rest = rest.dropFirst(count)
                continue
            }
            let body = rest.dropFirst(open.count)
            if let end = body.range(of: close), !body[..<end.lowerBound].contains("`"),
               !body[..<end.lowerBound].allSatisfy(\.isWhitespace) {
                output += result.placeholder(for: String(rest[..<end.upperBound]))
                rest = rest[end.upperBound...]
            } else {
                output += open == "$$" ? open : "\\" + open
                rest = body
            }
        }
        return output
    }

    /// The backticks or tildes that open a fenced code block, if this line
    /// does. The fence may follow a list or quote marker.
    private static func openingFence(_ line: String) -> String? {
        guard let match = line.firstMatch(of: /^[\s>]*(?:(?:[-*+]|\d+[.)])\s+)*(`{3,}|~{3,})(.*)$/) else { return nil }
        // "```x```" on one line is a code span.
        if match.1.hasPrefix("`"), match.2.contains("`") { return nil }
        return String(match.1)
    }

    private static func closesFence(_ line: String, open: String) -> Bool {
        let text = line.drop { $0.isWhitespace || $0 == ">" }.trimmingCharacters(in: .whitespaces)
        return text.count >= open.count && text.allSatisfy { $0 == open.first }
    }
}

private extension MarkdownBlock {
    mutating func append(_ text: AttributedString, components: [PresentationIntent.IntentType]) {
        switch content {
        case .paragraph(let current):
            content = .paragraph(current + text)
        case .heading(let level, let current):
            content = .heading(level: level, current + text)
        case .code(let language, let current):
            content = .code(language: language, current + String(text.characters))
        case .table(var table):
            table.append(text, components: components)
            content = .table(table)
        case .rule, .math:
            break
        }
    }

    /// Links addresses and puts display formulas back, once the text is whole.
    mutating func finish(math: MarkdownDocument.ProtectedMath) {
        switch content {
        case .paragraph(let text):
            content = .paragraph(text.linkingBareURLs())
        case .heading(let level, let text):
            content = .heading(level: level, text.linkingBareURLs())
        case .table(var table):
            table.rows = table.rows.map { $0.map { $0.linkingBareURLs() } }
            content = .table(table)
        case .code(let language, let text):
            // The parser ends a block with the newline before its fence.
            let code = math.restoring(text.hasSuffix("\n") ? String(text.dropLast()) : text)
            guard language == String(MarkdownDocument.ProtectedMath.open) else {
                content = .code(language: language, code)
                return
            }
            let source = MarkdownDocument.undelimited(code)
            content = MathFormula(source).map { .math($0, source: source) } ?? .code(language: "latex", source)
        case .rule, .math:
            break
        }
    }
}

private extension MarkdownTable {
    /// Adds text to the cell it belongs to. An empty cell has no text in the
    /// parser's output, so cells are placed by number, not by counting.
    mutating func append(_ text: AttributedString, components: [PresentationIntent.IntentType]) {
        var row = 0
        var column = 0
        for component in components {
            switch component.kind {
            case .tableRow(let index): row = index
            case .tableCell(let index): column = index
            default: break
            }
        }
        while rows.count <= row {
            rows.append(Array(repeating: AttributedString(), count: alignments.count))
        }
        guard rows[row].indices.contains(column) else { return }
        rows[row][column] += text
    }
}

/// Parsed replies, so that redrawing the transcript (it polls while a turn is
/// running) does not parse every message again.
@MainActor
enum MarkdownCache {
    private final class Entry {
        let document: MarkdownDocument
        init(_ document: MarkdownDocument) { self.document = document }
    }

    private static let entries: NSCache<NSString, Entry> = {
        let cache = NSCache<NSString, Entry>()
        cache.countLimit = 200
        return cache
    }()

    static func document(for source: String) -> MarkdownDocument {
        if let entry = entries.object(forKey: source as NSString) { return entry.document }
        let document = MarkdownDocument(source)
        entries.setObject(Entry(document), forKey: source as NSString)
        return document
    }
}
