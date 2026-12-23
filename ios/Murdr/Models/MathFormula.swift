import Foundation

/// One piece of a formula.
indirect enum MathNode: Equatable, Sendable {
    /// What a symbol does, which decides the space around it.
    enum Role: Sendable {
        case ordinary, binary, relation, punctuation, opening, closing
        /// "log", "max"
        case function
        /// "∑", "∫"
        case largeOperator
    }

    struct Symbol: Equatable, Sendable {
        var text: String
        var role = Role.ordinary
        var isItalic = false
        var isBold = false
        /// Scripts go above and below in a display formula, not beside.
        var hasLimits = false
    }

    case symbol(Symbol)
    case space(String)
    case row([MathNode])
    case scripts(base: MathNode, sub: MathNode?, sup: MathNode?)
    case fraction(MathNode, MathNode)
    case root(MathNode, index: MathNode?)
    /// `\left( … \right)`. An empty string is an invisible delimiter.
    case fenced(String, MathNode, String)
}

/// How a character of a one-line formula is drawn, relative to the text it is
/// in. The view turns this into a font, since only it knows the text's size.
struct MathStyle: Hashable, Sendable {
    /// Font size, where 1 is the size of the text around the formula.
    var scale = 1.0
    /// Distance above the baseline, in the same unit.
    var shift = 0.0

    func superscript() -> MathStyle { MathStyle(scale: scale * 0.7, shift: shift + 0.36 * scale) }
    func subscripted() -> MathStyle { MathStyle(scale: scale * 0.7, shift: shift - 0.16 * scale) }
}

/// Marks the text of a formula inside a paragraph, heading or table cell.
enum MathStyleAttribute: AttributedStringKey {
    typealias Value = MathStyle
    static let name = "ai.murdr.mathStyle"
}

/// A LaTeX formula, for the part of LaTeX that agents use in chat.
///
/// Anything outside that part makes `init` fail as a whole, so that the caller
/// shows the source: a formula with a piece missing would be wrong, not just
/// ugly.
struct MathFormula: Equatable, Sendable {
    static let maxLength = 2_000

    let root: MathNode

    init?(_ latex: String) {
        guard latex.count <= Self.maxLength else { return nil }
        var parser = MathParser(latex)
        guard let root = parser.parse() else { return nil }
        self.root = root
    }

    /// The formula on one line, with fractions as "a/b".
    var inline: AttributedString { root.inline() }
}

// MARK: - One-line form

extension MathNode {
    func inline(_ style: MathStyle = MathStyle()) -> AttributedString {
        switch self {
        case .symbol(let symbol):
            var text = AttributedString(symbol.text)
            var intent: InlinePresentationIntent = []
            if symbol.isItalic { intent.insert(.emphasized) }
            if symbol.isBold { intent.insert(.stronglyEmphasized) }
            if !intent.isEmpty { text.inlinePresentationIntent = intent }
            text[MathStyleAttribute.self] = style
            return text
        case .space(let space):
            return Self.plain(space, style)
        case .row(let nodes):
            return Self.spaced(nodes, isScript: style.scale < 1).enumerated().reduce(into: AttributedString()) { result, item in
                let (index, (space, node)) = item
                result += Self.plain(space, style)
                let text = node.inline(style)
                result += node.needsParentheses(in: nodes, at: index) ? Self.parenthesized(text, style) : text
            }
        case .scripts(let base, let sub, let sup):
            var result = base.inline(style)
            switch base {
            case .fraction, .root: result = Self.parenthesized(result, style)
            default: break
            }
            if let sub { result += sub.inline(style.subscripted()) }
            if let sup { result += sup.inline(style.superscript()) }
            return result
        case .fraction(let top, let bottom):
            return top.inlineOperand(style) + Self.plain("/", style) + bottom.inlineOperand(style)
        case .root(let radicand, let index):
            let sign = Self.plain("√", style)
            return (index?.inline(style.superscript()) ?? AttributedString()) + sign + radicand.inlineOperand(style)
        case .fenced(let open, let body, let close):
            return Self.plain(open, style) + body.inline(style) + Self.plain(close, style)
        }
    }

    /// Each node with the space that goes before it.
    static func spaced(_ nodes: [MathNode], isScript: Bool) -> [(space: String, node: MathNode)] {
        // A sign is only a binary operator between two operands: not in "-1".
        var roles: [Role?] = []
        for (index, node) in nodes.enumerated() {
            var role = node.role
            if role == .binary {
                let next = index + 1 < nodes.count ? nodes[index + 1].role : nil
                let hasLeft = [.ordinary, .closing].contains(roles.last ?? nil)
                let hasRight = next != nil && ![.relation, .closing, .punctuation].contains(next)
                if !hasLeft || !hasRight { role = .ordinary }
            }
            roles.append(role)
        }
        return nodes.enumerated().map { index, node in
            guard index > 0, let left = roles[index - 1], let right = roles[index] else { return ("", node) }
            return (space(between: left, and: right, isScript: isScript), node)
        }
    }

    private static func space(between left: Role, and right: Role, isScript: Bool) -> String {
        let isOperator = { (role: Role) in role == .function || role == .largeOperator }
        if isOperator(left), right == .ordinary || isOperator(right) { return "\u{202F}" }
        if isOperator(right), left == .ordinary || left == .closing { return "\u{202F}" }
        if isScript { return "" }
        // As in TeX, a line may break after an operator but not before it.
        if left == .relation { return right == .relation ? "" : " " }
        if right == .relation { return "\u{A0}" }
        if left == .binary { return " " }
        if right == .binary { return "\u{A0}" }
        if left == .punctuation { return right == .closing ? "" : " " }
        return ""
    }

    /// Nil for explicit space, which replaces the automatic kind.
    private var role: Role? {
        switch self {
        case .symbol(let symbol): symbol.role
        case .scripts(let base, _, _): base.role
        case .space: nil
        case .row, .fraction, .root, .fenced: .ordinary
        }
    }

    /// A fraction beside another factor: "x(1/2)", since "x1/2" says
    /// something else.
    private func needsParentheses(in nodes: [MathNode], at index: Int) -> Bool {
        guard case .fraction = self else { return false }
        let neighbours = nodes.enumerated().filter { abs($0.offset - index) <= 2 && $0.offset != index }
        let left = neighbours.last { $0.offset < index && $0.element.role != nil }?.element.role
        let right = neighbours.first { $0.offset > index && $0.element.role != nil }?.element.role
        return left == .ordinary || left == .closing || right == .ordinary || right == .opening
    }

    /// As one side of a fraction or under a root.
    private func inlineOperand(_ style: MathStyle) -> AttributedString {
        isSingle ? inline(style) : Self.parenthesized(inline(style), style)
    }

    private var isSingle: Bool {
        switch self {
        case .symbol, .fenced, .scripts: true
        case .row(let nodes): nodes.count == 1 && nodes[0].isSingle
        case .space, .fraction, .root: false
        }
    }

    private static func plain(_ text: String, _ style: MathStyle) -> AttributedString {
        var result = AttributedString(text)
        result[MathStyleAttribute.self] = style
        return result
    }

    private static func parenthesized(_ text: AttributedString, _ style: MathStyle) -> AttributedString {
        plain("(", style) + text + plain(")", style)
    }
}

// MARK: - Parser

private struct MathParser {
    /// The text is an agent's, so nesting is bounded before it can exhaust
    /// the stack here or in the views.
    private static let maxDepth = 16

    private let source: [Character]
    private var position = 0
    private var depth = 0

    init(_ latex: String, depth: Int = 0) {
        // A "\r\n" pair is one Character; both are just space here.
        source = Array(latex)
        self.depth = depth
    }

    mutating func parse() -> MathNode? {
        guard let row = parseRow(), position == source.count else { return nil }
        if case .row(let nodes) = row, nodes.isEmpty { return nil }
        return row
    }

    /// Reads up to the end, a "}" or a `\right`, and leaves that unread.
    private mutating func parseRow() -> MathNode? {
        depth += 1
        defer { depth -= 1 }
        guard depth <= Self.maxDepth else { return nil }

        var nodes: [MathNode] = []
        while true {
            skipSpace()
            guard let character = peek, character != "}", !isAt("\\right", asCommand: true) else {
                return .row(nodes)
            }
            if character == "^" || character == "_" {
                position += 1
                guard let script = parseArgument(),
                      let node = Self.attach(script, isSuper: character == "^", to: nodes.popLast())
                else { return nil }
                nodes.append(node)
            } else if character.isASCII, character.isNumber {
                nodes.append(.symbol(.init(text: readNumber())))
            } else if let node = parseItem() {
                nodes.append(node)
            } else {
                return nil
            }
        }
    }

    private static func attach(_ script: MathNode, isSuper: Bool, to node: MathNode?) -> MathNode? {
        guard case .scripts(let base, let sub, let sup) = node else {
            return .scripts(base: node ?? .row([]), sub: isSuper ? nil : script, sup: isSuper ? script : nil)
        }
        // "x^a^b" is an error in TeX too.
        if isSuper { return sup == nil ? .scripts(base: base, sub: sub, sup: script) : nil }
        return sub == nil ? .scripts(base: base, sub: script, sup: sup) : nil
    }

    /// What a command or script applies to: a group, or a single item.
    private mutating func parseArgument() -> MathNode? {
        depth += 1
        defer { depth -= 1 }
        guard depth <= Self.maxDepth else { return nil }
        skipSpace()
        guard let character = peek, !"}^_".contains(character) else { return nil }
        return parseItem()
    }

    private mutating func parseItem() -> MathNode? {
        guard let character = next() else { return nil }
        switch character {
        case "{":
            guard let row = parseRow(), next() == "}" else { return nil }
            return row
        case "\\":
            return parseCommand()
        case "~":
            return .space("\u{A0}")
        case "'":
            return .symbol(.init(text: "′"))
        case "-":
            return .symbol(.init(text: "−", role: .binary))
        case "+":
            return .symbol(.init(text: "+", role: .binary))
        case "*":
            return .symbol(.init(text: "∗", role: .binary))
        case "=", "<", ">", ":":
            return .symbol(.init(text: String(character), role: .relation))
        case ",", ";":
            return .symbol(.init(text: String(character), role: .punctuation))
        case "(", "[":
            return .symbol(.init(text: String(character), role: .opening))
        case ")", "]", "!", "?":
            return .symbol(.init(text: String(character), role: .closing))
        case "/", "|", ".", "@":
            return .symbol(.init(text: String(character)))
        case _ where character.isLetter:
            return .symbol(.init(text: String(character), isItalic: true))
        case _ where character.isASCII && character.isNumber, _ where !character.isASCII:
            return .symbol(.init(text: String(character)))
        default:
            // "&", "%", "#", "$" and the like mean something this cannot draw.
            return nil
        }
    }

    private mutating func parseCommand() -> MathNode? {
        guard let first = peek else { return nil }
        guard first.isASCII, first.isLetter else {
            position += 1
            switch first {
            case ",", ":", ";", ">": return .space("\u{202F}")
            case " ", "\n": return .space("\u{A0}")
            case "!": return .space("")
            case "{": return .symbol(.init(text: "{", role: .opening))
            case "}": return .symbol(.init(text: "}", role: .closing))
            case "|": return .symbol(.init(text: "‖"))
            case "%", "$", "#", "&", "_": return .symbol(.init(text: String(first)))
            default: return nil
            }
        }
        let name = readCommandName()

        if let symbol = MathSymbols.commands[name] { return .symbol(symbol) }
        if let space = MathSymbols.spaces[name] { return .space(space) }
        if let mark = MathSymbols.accents[name] {
            guard var symbol = parseArgument()?.onlySymbol, symbol.text.count == 1 else { return nil }
            symbol.text += mark
            return .symbol(symbol)
        }
        if MathSymbols.sizes.contains(name) { return parseSizedDelimiter(name) }

        switch name {
        case "frac", "dfrac", "tfrac":
            guard let top = parseArgument(), let bottom = parseArgument() else { return nil }
            return .fraction(top, bottom)
        case "sqrt":
            return parseRoot()
        case "left":
            guard let open = readDelimiter(), let body = parseRow(),
                  isAt("\\right", asCommand: true) else { return nil }
            position += "\\right".count
            guard let close = readDelimiter() else { return nil }
            return .fenced(open, body, close)
        case "text", "textrm", "textnormal", "textit", "textbf":
            guard let text = readText() else { return nil }
            return .symbol(.init(text: text, isItalic: name == "textit", isBold: name == "textbf"))
        case "operatorname":
            let hasLimits = peek == "*"
            if hasLimits { position += 1 }
            guard let text = readText() else { return nil }
            return .symbol(.init(text: text, role: .function, hasLimits: hasLimits))
        case "mathrm", "mathbf", "boldsymbol", "bm", "mathit":
            return parseArgument()?.mappingSymbols { symbol in
                if name != "boldsymbol", name != "bm" { symbol.isItalic = name == "mathit" }
                if name != "mathrm", name != "mathit" { symbol.isBold = true }
                return true
            }
        case "mathbb", "mathcal":
            let alphabet = name == "mathbb" ? MathSymbols.doubleStruck : MathSymbols.script
            return parseArgument()?.mappingSymbols { symbol in
                guard let letter = alphabet[symbol.text] else { return false }
                symbol.text = letter
                symbol.isItalic = false
                return true
            }
        default:
            return nil
        }
    }

    private mutating func parseRoot() -> MathNode? {
        skipSpace()
        var index: MathNode?
        if peek == "[" {
            guard let end = source[position...].firstIndex(of: "]") else { return nil }
            var parser = MathParser(String(source[(position + 1)..<end]), depth: depth)
            index = parser.parse()
            guard index != nil else { return nil }
            position = end + 1
        }
        guard let radicand = parseArgument() else { return nil }
        return .root(radicand, index: index)
    }

    /// `\big(` and its relatives. The size itself is not reproduced.
    private mutating func parseSizedDelimiter(_ name: String) -> MathNode? {
        guard let text = readDelimiter() else { return nil }
        let role: MathNode.Role = switch name.last {
        case "l": .opening
        case "r": .closing
        default: name == "middle" ? .relation : "([{⟨⌊⌈".contains(text) ? .opening : ")]}⟩⌋⌉".contains(text) ? .closing : .ordinary
        }
        return .symbol(.init(text: text, role: role))
    }

    // MARK: Reading

    private var peek: Character? { position < source.count ? source[position] : nil }

    private mutating func next() -> Character? {
        guard let character = peek else { return nil }
        position += 1
        return character
    }

    private mutating func skipSpace() {
        while let character = peek, character.isWhitespace { position += 1 }
    }

    private func isAt(_ text: String, asCommand: Bool) -> Bool {
        let end = position + text.count
        guard end <= source.count, source[position..<end].elementsEqual(text) else { return false }
        // `\right` but not `\rightarrow`.
        return !asCommand || end == source.count || !(source[end].isASCII && source[end].isLetter)
    }

    private mutating func readCommandName() -> String {
        let start = position
        while let character = peek, character.isASCII, character.isLetter { position += 1 }
        return String(source[start..<position])
    }

    private mutating func readNumber() -> String {
        let start = position
        while let character = peek {
            let isPoint = character == "." && position + 1 < source.count
                && source[position + 1].isASCII && source[position + 1].isNumber
            guard isPoint || (character.isASCII && character.isNumber) else { break }
            position += 1
        }
        return String(source[start..<position])
    }

    /// Nil if there is none, and "" for ".", the invisible one.
    private mutating func readDelimiter() -> String? {
        skipSpace()
        guard let character = next() else { return nil }
        switch character {
        case ".": return ""
        case "(", ")", "[", "]", "|", "/": return String(character)
        case "<": return "⟨"
        case ">": return "⟩"
        case "\\":
            guard let first = peek else { return nil }
            if first.isASCII, first.isLetter { return MathSymbols.delimiters[readCommandName()] }
            position += 1
            return ["{": "{", "}": "}", "|": "‖"][first]
        default: return nil
        }
    }

    /// The words of `\text{…}`, with their spaces.
    private mutating func readText() -> String? {
        skipSpace()
        guard next() == "{" else { return nil }
        var text = ""
        while let character = next() {
            switch character {
            case "}": return text
            case "{", "$": return nil
            case "~": text += "\u{A0}"
            case "\\":
                guard let escaped = next(), "%$#&_{} ".contains(escaped) else { return nil }
                text.append(escaped)
            default: text.append(character.isNewline ? " " : character)
            }
        }
        return nil
    }
}

private extension MathNode {
    var onlySymbol: Symbol? {
        switch self {
        case .symbol(let symbol): symbol
        case .row(let nodes) where nodes.count == 1: nodes[0].onlySymbol
        default: nil
        }
    }

    /// Restyles every symbol; nil if the change does not apply to one.
    func mappingSymbols(_ change: (inout Symbol) -> Bool) -> MathNode? {
        switch self {
        case .symbol(var symbol):
            return change(&symbol) ? .symbol(symbol) : nil
        case .space:
            return self
        case .row(let nodes):
            let mapped = nodes.compactMap { $0.mappingSymbols(change) }
            return mapped.count == nodes.count ? .row(mapped) : nil
        case .scripts(let base, let sub, let sup):
            guard let newBase = base.mappingSymbols(change) else { return nil }
            let newSub = sub?.mappingSymbols(change)
            let newSup = sup?.mappingSymbols(change)
            guard (newSub == nil) == (sub == nil), (newSup == nil) == (sup == nil) else { return nil }
            return .scripts(base: newBase, sub: newSub, sup: newSup)
        case .fraction, .root, .fenced:
            return nil
        }
    }
}

// MARK: - Symbols

private enum MathSymbols {
    static let commands: [String: MathNode.Symbol] = {
        var result: [String: MathNode.Symbol] = [:]
        /// "name text name text …"
        func add(_ list: String, _ role: MathNode.Role = .ordinary, isItalic: Bool = false, hasLimits: Bool = false) {
            let words = list.split(whereSeparator: \.isWhitespace).map(String.init)
            for index in stride(from: 0, to: words.count - 1, by: 2) {
                result[words[index]] = .init(text: words[index + 1], role: role, isItalic: isItalic, hasLimits: hasLimits)
            }
        }
        add("""
            alpha α beta β gamma γ delta δ epsilon ϵ varepsilon ε zeta ζ eta η theta θ vartheta ϑ iota ι
            kappa κ lambda λ mu μ nu ν xi ξ pi π varpi ϖ rho ρ varrho ϱ sigma σ varsigma ς tau τ
            upsilon υ phi ϕ varphi φ chi χ psi ψ omega ω ell ℓ
            """, isItalic: true)
        add("""
            Gamma Γ Delta Δ Theta Θ Lambda Λ Xi Ξ Pi Π Sigma Σ Upsilon Υ Phi Φ Psi Ψ Omega Ω
            infty ∞ partial ∂ nabla ∇ hbar ℏ Re ℜ Im ℑ aleph ℵ emptyset ∅ varnothing ∅ forall ∀ exists ∃
            nexists ∄ neg ¬ lnot ¬ top ⊤ bot ⊥ angle ∠ degree ° prime ′ dots … ldots … cdots ⋯ vdots ⋮
            ddots ⋱ checkmark ✓ vert | Vert ‖
            """)
        add("""
            times × cdot · pm ± mp ∓ div ÷ ast ∗ star ⋆ circ ∘ bullet • oplus ⊕ ominus ⊖ otimes ⊗ odot ⊙
            cup ∪ cap ∩ setminus ∖ wedge ∧ land ∧ vee ∨ lor ∨ dagger † sqcup ⊔ sqcap ⊓
            """, .binary)
        add("""
            le ≤ leq ≤ ge ≥ geq ≥ ne ≠ neq ≠ lt < gt > ll ≪ gg ≫ approx ≈ sim ∼ simeq ≃ cong ≅ equiv ≡
            propto ∝ to → rightarrow → leftarrow ← gets ← leftrightarrow ↔ Rightarrow ⇒ Leftarrow ⇐
            Leftrightarrow ⇔ implies ⟹ iff ⟺ mapsto ↦ longrightarrow ⟶ longleftarrow ⟵ uparrow ↑
            downarrow ↓ in ∈ notin ∉ ni ∋ subset ⊂ subseteq ⊆ supset ⊃ supseteq ⊇ mid | parallel ∥ perp ⊥
            vdash ⊢ models ⊨ prec ≺ succ ≻ preceq ⪯ succeq ⪰ triangleq ≜ coloneqq ≔
            """, .relation)
        add("langle ⟨ lfloor ⌊ lceil ⌈ lbrace { lbrack [ lvert | lVert ‖", .opening)
        add("rangle ⟩ rfloor ⌋ rceil ⌉ rbrace } rbrack ] rvert | rVert ‖", .closing)
        add("colon :", .punctuation)
        add("sum ∑ prod ∏ coprod ∐ bigcup ⋃ bigcap ⋂ bigoplus ⨁ bigotimes ⨂", .largeOperator, hasLimits: true)
        add("int ∫ iint ∬ iiint ∭ oint ∮", .largeOperator)
        for name in "log ln lg exp sin cos tan cot sec csc sinh cosh tanh arcsin arccos arctan arg deg dim ker hom".split(separator: " ") {
            result[String(name)] = .init(text: String(name), role: .function)
        }
        for name in "max min sup inf lim det gcd Pr".split(separator: " ") {
            result[String(name)] = .init(text: String(name), role: .function, hasLimits: true)
        }
        return result
    }()

    static let spaces = [
        "quad": "\u{2003}", "qquad": "\u{2003}\u{2003}", "enspace": "\u{2002}", "thinspace": "\u{202F}",
        "displaystyle": "", "textstyle": "",
    ]

    /// Combining marks, placed after the letter.
    static let accents = [
        "hat": "\u{302}", "widehat": "\u{302}", "tilde": "\u{303}", "widetilde": "\u{303}",
        "bar": "\u{304}", "overline": "\u{305}", "vec": "\u{20D7}", "dot": "\u{307}", "ddot": "\u{308}",
    ]

    static let sizes: Set<String> = [
        "big", "Big", "bigg", "Bigg", "bigl", "Bigl", "biggl", "Biggl", "bigr", "Bigr", "biggr", "Biggr", "middle",
    ]

    static let delimiters = [
        "langle": "⟨", "rangle": "⟩", "lfloor": "⌊", "rfloor": "⌋", "lceil": "⌈", "rceil": "⌉",
        "lbrace": "{", "rbrace": "}", "lbrack": "[", "rbrack": "]",
        "vert": "|", "lvert": "|", "rvert": "|", "Vert": "‖", "lVert": "‖", "rVert": "‖",
    ]

    /// Unicode put some of each alphabet elsewhere first, and left gaps.
    static let doubleStruck = alphabet(from: 0x1D538, except: [
        "C": "ℂ", "H": "ℍ", "N": "ℕ", "P": "ℙ", "Q": "ℚ", "R": "ℝ", "Z": "ℤ",
    ]).merging(["1": "𝟙"]) { $1 }
    static let script = alphabet(from: 0x1D49C, except: [
        "B": "ℬ", "E": "ℰ", "F": "ℱ", "H": "ℋ", "I": "ℐ", "L": "ℒ", "M": "ℳ", "R": "ℛ",
    ])

    private static func alphabet(from start: UInt32, except: [String: String]) -> [String: String] {
        var result = except
        for offset in UInt32(0)..<26 {
            guard let letter = Unicode.Scalar(65 + offset), let styled = Unicode.Scalar(start + offset),
                  result[String(letter)] == nil else { continue }
            result[String(letter)] = String(styled)
        }
        return result
    }
}
