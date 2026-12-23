import Foundation

/// Splits code into colored pieces.
///
/// A small scanner, not a parser: it knows comments, strings, numbers and
/// keywords, which is most of what makes code readable on a phone. The web
/// client uses highlight.js and colors more.
enum CodeHighlighter {
    enum Kind: Equatable, Sendable { case plain, comment, string, number, keyword, key }

    struct Token: Equatable, Sendable {
        var kind: Kind
        var text: String
    }

    /// Longer code is shown without colors, to keep streaming smooth.
    private static let maxLength = 20_000

    /// The tokens of `code`, in order. Joined, their text is `code`.
    static func tokens(in code: String, language: String?) -> [Token] {
        guard let language, let grammar = Grammar.named(language), code.utf8.count <= maxLength else {
            return code.isEmpty ? [] : [Token(kind: .plain, text: code)]
        }
        var scanner = Scanner(text: Array(code), grammar: grammar)
        return scanner.scan()
    }

    // MARK: - Grammars

    private struct Grammar: Sendable {
        var lineComments: [String] = []
        var hasBlockComments = false
        var quotes: Set<Character> = ["\"", "'"]
        /// Quotes whose strings run over line ends.
        var multilineQuotes: Set<Character> = []
        var hasTripleQuotes = false
        var keywords: Set<String> = []
        var ignoresCase = false
        /// Words and strings before a colon are keys (JSON, YAML).
        var hasKeys = false

        static func named(_ language: String) -> Grammar? {
            switch language {
            case "bash", "sh", "shell", "zsh", "console": shell
            case "dockerfile", "docker": dockerfile
            case "go", "golang": go
            case "javascript", "js", "jsx", "typescript", "ts", "tsx": javascript
            case "c", "h", "cpp", "c++": c
            case "swift": swift
            case "php": php
            case "python", "py": python
            case "sql": sql
            case "json", "jsonc": json
            case "yaml", "yml": yaml
            default: nil
            }
        }

        private static func words(_ list: String) -> Set<String> {
            Set(list.split(separator: " ").map(String.init))
        }

        static let shell = Grammar(
            lineComments: ["#"], multilineQuotes: ["\"", "'"],
            keywords: words("if then else elif fi for while until do done case esac in function select return exit break continue export local readonly declare unset set source alias sudo cd echo")
        )
        static let dockerfile = Grammar(
            lineComments: ["#"],
            keywords: words("FROM AS RUN CMD LABEL EXPOSE ENV ADD COPY ENTRYPOINT VOLUME USER WORKDIR ARG ONBUILD STOPSIGNAL HEALTHCHECK SHELL")
        )
        static let go = Grammar(
            lineComments: ["//"], hasBlockComments: true, quotes: ["\"", "'", "`"], multilineQuotes: ["`"],
            keywords: words("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false iota")
        )
        static let javascript = Grammar(
            lineComments: ["//"], hasBlockComments: true, quotes: ["\"", "'", "`"], multilineQuotes: ["`"],
            keywords: words("async await break case catch class const continue debugger default delete do else enum export extends false finally for from function if implements import in instanceof interface let new null of private protected public readonly return static super switch this throw true try type typeof undefined var void while yield")
        )
        static let c = Grammar(
            lineComments: ["//"], hasBlockComments: true,
            keywords: words("auto bool break case char class const constexpr continue default delete do double else enum extern false float for goto if inline int long namespace new nullptr NULL private protected public register return short signed sizeof static struct switch template this true typedef union unsigned using virtual void volatile while")
        )
        static let swift = Grammar(
            lineComments: ["//"], hasBlockComments: true, quotes: ["\""], hasTripleQuotes: true,
            keywords: words("actor any as associatedtype async await break case catch class continue default defer do else enum extension fallthrough false fileprivate final for func guard if import in init inout internal is let mutating nil nonisolated open override private protocol public repeat rethrows return self Self some static struct subscript super switch throw throws true try typealias var weak where while")
        )
        static let php = Grammar(
            lineComments: ["//", "#"], hasBlockComments: true, multilineQuotes: ["\"", "'"],
            keywords: words("abstract array as break case catch class const continue declare default do echo else elseif extends false final finally fn for foreach function global if implements include instanceof interface isset match namespace new null private protected public readonly require require_once return static switch throw trait true try unset use var while yield")
        )
        static let python = Grammar(
            lineComments: ["#"], hasTripleQuotes: true,
            keywords: words("and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return True try while with yield")
        )
        static let sql = Grammar(
            lineComments: ["--"], hasBlockComments: true, multilineQuotes: ["'"],
            keywords: words("add all alter and as asc begin between by case check column commit constraint create cross default delete desc distinct drop else end exists foreign from full group having if in index inner insert into is join key left like limit not null offset on or order outer primary references returning right rollback select set table then transaction trigger union unique update using values view when where with"),
            ignoresCase: true
        )
        static let json = Grammar(
            lineComments: ["//"], quotes: ["\""], keywords: words("true false null"), hasKeys: true
        )
        static let yaml = Grammar(
            lineComments: ["#"], keywords: words("true false null yes no on off"), hasKeys: true
        )
    }

    // MARK: - Scanner

    private struct Scanner {
        let text: [Character]
        let grammar: Grammar
        var position = 0
        var tokens: [Token] = []

        mutating func scan() -> [Token] {
            while position < text.count {
                let start = position
                let kind = next()
                let piece = String(text[start..<position])
                if tokens.last?.kind == kind {
                    tokens[tokens.count - 1].text += piece
                } else {
                    tokens.append(Token(kind: kind, text: piece))
                }
            }
            return tokens
        }

        /// Moves past one token and says what it is.
        private mutating func next() -> Kind {
            let character = text[position]

            if grammar.lineComments.contains(where: startsComment) {
                skip { !$0.isNewline }
                return .comment
            }
            if grammar.hasBlockComments, isAt("/*") {
                position += 2
                skip(past: "*/")
                return .comment
            }
            if grammar.quotes.contains(character) {
                skipString(quote: character)
                return isFollowedByColon ? .key : .string
            }
            if character.isASCII, character.isNumber {
                skip { $0.isLetter || $0.isNumber || $0 == "." || $0 == "_" }
                return .number
            }
            if Self.isWordStart(character) {
                let start = position
                let allowsHyphen = grammar.hasKeys
                skip { Self.isWordStart($0) || $0.isNumber || (allowsHyphen && $0 == "-") }
                if isFollowedByColon { return .key }
                let word = String(text[start..<position])
                return grammar.keywords.contains(grammar.ignoresCase ? word.lowercased() : word) ? .keyword : .plain
            }
            position += 1
            return .plain
        }

        private static func isWordStart(_ character: Character) -> Bool {
            character.isLetter || character == "_"
        }

        private func isAt(_ marker: String) -> Bool {
            text[position...].starts(with: marker)
        }

        /// "#" and "//" also occur inside words and URLs (`$#`, `https://`),
        /// so a comment starts a line or follows a space or punctuation that
        /// ends a statement.
        private func startsComment(_ marker: String) -> Bool {
            guard isAt(marker) else { return false }
            guard position > 0 else { return true }
            let previous = text[position - 1]
            return previous.isWhitespace || ";,(){}[]".contains(previous)
        }

        /// Only for languages with keys. Looks past spaces on the same line.
        private var isFollowedByColon: Bool {
            guard grammar.hasKeys else { return false }
            var index = position
            while index < text.count, text[index] == " " { index += 1 }
            guard index < text.count, text[index] == ":" else { return false }
            // `a:b` in YAML is one plain value, such as an image tag.
            return index + 1 == text.count || text[index + 1].isWhitespace || text[position - 1] == "\""
        }

        private mutating func skip(while condition: (Character) -> Bool) {
            while position < text.count, condition(text[position]) { position += 1 }
        }

        private mutating func skip(past marker: String) {
            while position < text.count {
                if isAt(marker) {
                    position += marker.count
                    return
                }
                position += 1
            }
        }

        private mutating func skipString(quote: Character) {
            let triple = String(repeating: quote, count: 3)
            if grammar.hasTripleQuotes, isAt(triple) {
                position += 3
                skip(past: triple)
                return
            }
            position += 1
            while position < text.count {
                let character = text[position]
                if character.isNewline, !grammar.multilineQuotes.contains(quote) { return }
                position += 1
                if character == quote { return }
                if character == "\\", position < text.count, !text[position].isNewline { position += 1 }
            }
        }
    }
}
