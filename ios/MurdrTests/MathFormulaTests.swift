import XCTest
@testable import Murdr

final class MathFormulaTests: XCTestCase {
    /// The one-line form, with scripts as "^(…)" and "_(…)", and every space
    /// as a plain one.
    private func line(_ latex: String) -> String? {
        guard let text = MathFormula(latex)?.inline else { return nil }
        var result = ""
        var shift = 0.0
        for run in text.runs {
            let next = run[MathStyleAttribute.self]?.shift ?? 0
            if next != shift {
                if shift != 0 { result += ")" }
                if next != 0 { result += next > 0 ? "^(" : "_(" }
                shift = next
            }
            result += String(text[run.range].characters)
        }
        if shift != 0 { result += ")" }
        return String(result.map { $0.isWhitespace ? " " : $0 })
    }

    private func assertLines(_ cases: [(String, String)], line number: UInt = #line) {
        for (latex, expected) in cases {
            XCTAssertEqual(line(latex), expected, latex, line: number)
        }
    }

    /// Every formula of a real reply.
    func testFormulasFromAReply() {
        assertLines([
            (#"\theta"#, "θ"), ("N", "N"), ("s_i", "s_(i)"), (#"\epsilon_i"#, "ϵ_(i)"),
            (#"R_i = R(\theta + \sigma \epsilon_i)"#, "R_(i) = R(θ + σϵ_(i))"),
            (#"z_i = (R_i-\mu_R)/(\sigma_R+\varepsilon)"#, "z_(i) = (R_(i) − μ_(R))/(σ_(R) + ε)"),
            (#"\theta \leftarrow \theta + \frac{\alpha}{N}\sum_i z_i\epsilon_i"#, "θ ← θ + α/N ∑_(i) z_(i)ϵ_(i)"),
            (#"1/\sigma"#, "1/σ"), (#"\alpha"#, "α"), ("i", "i"), ("N=30", "N = 30"),
            (#"N, \sigma, \alpha"#, "N, σ, α"),
            (#"\text{rollouts per ES iteration} = N \times B"#, "rollouts per ES iteration = N × B"),
            ("B", "B"), ("B=1{,}024", "B = 1,024"),
            (#"N=30,\sigma=0.001,\alpha=5\times10^{-4}"#, "N = 30, σ = 0.001, α = 5 × 10^(−4)"),
            (#"N=30,\sigma=0.001,\alpha=\sigma^2"#, "N = 30, σ = 0.001, α = σ^(2)"),
        ])
    }

    func testSignsAreSpacedOnlyBetweenOperands() {
        assertLines([("-x", "−x"), ("a-b", "a − b"), ("a=-b", "a = −b"), ("(-1)", "(−1)"), ("x^{a+b}", "x^(a+b)")])
    }

    func testFractionsStayUnambiguousOnOneLine() {
        assertLines([
            (#"\frac{a+b}{c}"#, "(a + b)/c"), (#"\frac12"#, "1/2"), (#"x\frac{1}{2}"#, "x(1/2)"),
            (#"\frac{a}{b}c"#, "(a/b)c"), (#"\frac{a}{b}\,c"#, "(a/b) c"), (#"\frac{a}{bc}"#, "a/(bc)"),
            (#"\frac{a}{b}^2"#, "(a/b)^(2)"),
        ])
    }

    func testConstructs() {
        assertLines([
            (#"\sqrt{x}"#, "√x"), (#"\sqrt{a+b}"#, "√(a + b)"), (#"\sqrt[3]{x}"#, "^(3)√x"),
            (#"\left( x \right]"#, "(x]"), (#"\left. x \right|"#, "x|"), (#"\bigl( x \bigr)"#, "(x)"),
            (#"\log x"#, "log x"), (#"\log(x)"#, "log(x)"), (#"\operatorname*{argmax}_x f"#, "argmax_(x) f"),
            (#"x \in \mathbb{R}^d"#, "x ∈ ℝ^(d)"), (#"\mathbb{E}"#, "𝔼"), (#"\mathcal{LN}"#, "ℒ𝒩"),
            (#"\hat{x}"#, "x\u{302}"), (#"\{a, b\}"#, "{a, b}"), (#"\mathrm{KL}(p \| q)"#, "KL(p‖q)"),
            (#"x \rightarrow y"#, "x → y"), (#"f'(x)"#, "f′(x)"), (#"\text{50\% of }x"#, "50% of x"),
            ("10^45", "10^(4)5"), (#"a \quad b"#, "a b"), ("α", "α"),
        ])
    }

    func testVariablesAreItalicAndTheRestIsNot() {
        let text = MathFormula(#"2x\log\mathrm{d}\mathbf{v}"#)?.inline ?? AttributedString()
        let italic = text.runs.filter { $0.inlinePresentationIntent == .emphasized }
        let bold = text.runs.filter { $0.inlinePresentationIntent == .stronglyEmphasized }
        XCTAssertEqual(italic.map { String(text[$0.range].characters) }, ["x"])
        XCTAssertEqual(bold.map { String(text[$0.range].characters) }, ["v"])
    }

    func testRejectsWhatItCannotDrawWhole() {
        for latex in [
            "", " ", #"\unknown"#, #"a \unknown{b}"#, #"\begin{matrix} a \end{matrix}"#, "a & b", #"a \\ b"#,
            "{a", "a}", "x^", "x^a^b", #"\frac{a}"#, #"\left( x"#, #"x \right)"#, #"\text{a"#, #"\text{\bf a}"#,
            #"\mathbb{x}"#, #"\hat{ab}"#, #"\sqrt[3"#, "\\", "50%",
        ] {
            XCTAssertNil(MathFormula(latex), latex)
        }
    }

    func testBoundsNestingAndLength() {
        XCTAssertNotNil(MathFormula(String(repeating: "{", count: 10) + "x" + String(repeating: "}", count: 10)))
        XCTAssertNil(MathFormula(String(repeating: "{", count: 900) + "x" + String(repeating: "}", count: 900)))
        XCTAssertNil(MathFormula(String(repeating: #"\sqrt"#, count: 300) + "x"))
        XCTAssertNil(MathFormula(String(repeating: "x", count: MathFormula.maxLength + 1)))
    }
}
