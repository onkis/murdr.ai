import SwiftUI
import UIKit

/// A formula on lines of its own, with stacked fractions and limits.
struct DisplayMathView: View {
    let formula: MathFormula
    let source: String

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            MathNodeView(node: formula.root, size: 17)
                .fixedSize()
                .padding(.vertical, 4)
        }
        .defaultScrollAnchor(.topLeading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(String(formula.inline.characters))
        .contextMenu {
            Button("Copy LaTeX", systemImage: "doc.on.doc") { UIPasteboard.general.string = source }
        }
    }
}

extension AttributedString {
    /// Sizes and raises the scripts of formulas in text of the given font.
    func stylingMath(size: CGFloat, weight: Font.Weight = .regular) -> AttributedString {
        var result = self
        for run in runs {
            guard let style = run[MathStyleAttribute.self], style != MathStyle() else { continue }
            result[run.range].font = Typography.font(size: size * style.scale, weight: weight)
            result[run.range].baselineOffset = size * style.shift
        }
        return result
    }
}

private struct MathNodeView: View {
    let node: MathNode
    let size: CGFloat

    var body: some View {
        if node.isTall { tall } else { text(node.inline()) }
    }

    private func text(_ text: AttributedString) -> some View {
        Text(text.stylingMath(size: size)).font(Typography.font(size: size))
    }

    // Erased, because the views nest as deep as the formula does.
    private var tall: AnyView {
        switch node {
        case .row(let nodes):
            AnyView(row(nodes))
        case .fraction(let top, let bottom):
            AnyView(FractionLayout(axis: size * 0.27) {
                MathNodeView(node: top, size: size)
                Rectangle().fill(Palette.ink)
                MathNodeView(node: bottom, size: size)
            })
        case .root(let radicand, let index):
            AnyView(root(radicand, index: index))
        case .fenced(let open, let body, let close):
            AnyView(
                MathNodeView(node: body, size: size)
                    .padding(.horizontal, size * 0.5)
                    .overlay(alignment: .leading) { delimiter(open) }
                    .overlay(alignment: .trailing) { delimiter(close) }
            )
        case .scripts(let base, let sub, let sup):
            AnyView(scripts(base, sub: sub, sup: sup))
        case .symbol(let symbol):
            AnyView(Text(symbol.text).font(Typography.font(size: size * 1.4)))
        case .space:
            AnyView(EmptyView())
        }
    }

    /// Neighbours that fit on one line are drawn as one text.
    private func row(_ nodes: [MathNode]) -> some View {
        var parts: [(text: AttributedString, tall: MathNode?)] = []
        var line = AttributedString()
        for (space, node) in MathNode.spaced(nodes, isScript: false) {
            // A text does not measure an ordinary space at its end.
            line += AttributedString(space.replacingOccurrences(of: " ", with: "\u{A0}"))
            if node.isTall {
                parts.append((line, node))
                line = AttributedString()
            } else {
                line += node.inline()
            }
        }
        parts.append((line, nil))

        return HStack(alignment: .firstTextBaseline, spacing: 0) {
            ForEach(parts.indices, id: \.self) { index in
                if !parts[index].text.characters.isEmpty { text(parts[index].text) }
                if let node = parts[index].tall { MathNodeView(node: node, size: size) }
            }
        }
    }

    @ViewBuilder
    private func scripts(_ base: MathNode, sub: MathNode?, sup: MathNode?) -> some View {
        ScriptsLayout(hasLimits: base.hasLimits, hasSuperscript: sup != nil) {
            MathNodeView(node: base, size: size)
            if let sup { MathNodeView(node: sup, size: size * 0.7) }
            if let sub { MathNodeView(node: sub, size: size * 0.7) }
        }
    }

    private func root(_ radicand: MathNode, index: MathNode?) -> some View {
        MathNodeView(node: radicand, size: size)
            .padding(.leading, size * 0.75)
            .padding(.trailing, 2)
            .padding(.top, 3)
            .overlay { RadicalShape(hook: size * 0.65).stroke(Palette.ink, lineWidth: 1.2) }
            .padding(.leading, index == nil ? 0 : size * 0.3)
            .overlay(alignment: .topLeading) {
                if let index { MathNodeView(node: index, size: size * 0.55).fixedSize() }
            }
    }

    private func delimiter(_ text: String) -> some View {
        GeometryReader { area in
            Text(text)
                .font(Typography.font(size: area.size.height * 0.8, weight: .light))
                .fixedSize()
                .scaleEffect(x: 0.6)
                .frame(width: area.size.width, height: area.size.height)
        }
        .frame(width: size * 0.5)
    }
}

extension MathNode {
    /// Whether a display formula draws this in more than one line of text.
    fileprivate var isTall: Bool {
        switch self {
        case .symbol(let symbol): symbol.role == .largeOperator
        case .space: false
        case .row(let nodes): nodes.contains(where: \.isTall)
        case .scripts(let base, _, _): base.isTall || base.hasLimits
        case .fraction, .root: true
        case .fenced(_, let body, _): body.isTall
        }
    }

    fileprivate var hasLimits: Bool {
        if case .symbol(let symbol) = self { symbol.hasLimits } else { false }
    }
}

/// Numerator, bar, denominator, with the bar where a minus sign would be.
private struct FractionLayout: Layout {
    /// Height of a minus sign above the baseline.
    let axis: CGFloat
    private let gap: CGFloat = 2
    private let bar: CGFloat = 1

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let top = subviews[0].sizeThatFits(.unspecified)
        let bottom = subviews[2].sizeThatFits(.unspecified)
        return CGSize(width: max(top.width, bottom.width) + 6, height: top.height + bottom.height + 2 * gap + bar)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let barY = bounds.minY + subviews[0].sizeThatFits(.unspecified).height + gap
        subviews[0].place(at: CGPoint(x: bounds.midX, y: bounds.minY), anchor: .top, proposal: .unspecified)
        subviews[1].place(
            at: CGPoint(x: bounds.minX + 1, y: barY), proposal: ProposedViewSize(width: bounds.width - 2, height: bar)
        )
        subviews[2].place(at: CGPoint(x: bounds.midX, y: bounds.maxY), anchor: .bottom, proposal: .unspecified)
    }

    func explicitAlignment(
        of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()
    ) -> CGFloat? {
        guard guide == .firstTextBaseline || guide == .lastTextBaseline else { return nil }
        return bounds.minY + subviews[0].sizeThatFits(.unspecified).height + gap + axis
    }
}

/// A base with its scripts: above and below it, or beside its top and bottom.
private struct ScriptsLayout: Layout {
    let hasLimits: Bool
    let hasSuperscript: Bool

    /// Where each view goes, from the top left.
    private func frames(_ subviews: Subviews) -> [CGRect] {
        let sizes = subviews.map { $0.sizeThatFits(.unspecified) }
        let base = sizes[0]
        let sup = hasSuperscript ? sizes[1] : .zero
        let sub = subviews.count > (hasSuperscript ? 2 : 1) ? sizes[sizes.count - 1] : .zero

        var origins: [CGPoint]
        if hasLimits {
            let width = max(base.width, sup.width, sub.width)
            origins = [CGPoint(x: (width - base.width) / 2, y: sup.height)]
            if hasSuperscript { origins.append(CGPoint(x: (width - sup.width) / 2, y: 0)) }
            origins.append(CGPoint(x: (width - sub.width) / 2, y: sup.height + base.height))
        } else {
            // Half of each script reaches past the base.
            let top = sup.height / 3
            origins = [CGPoint(x: 0, y: top)]
            if hasSuperscript { origins.append(CGPoint(x: base.width, y: 0)) }
            origins.append(CGPoint(x: base.width, y: top + base.height - sub.height * 2 / 3))
        }
        return zip(origins, sizes).map { CGRect(origin: $0, size: $1) }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let all = frames(subviews).reduce(CGRect.null) { $0.union($1) }
        return CGSize(width: all.maxX, height: all.maxY)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        for (view, frame) in zip(subviews, frames(subviews)) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY), proposal: .unspecified)
        }
    }

    func explicitAlignment(
        of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()
    ) -> CGFloat? {
        guard guide == .firstTextBaseline || guide == .lastTextBaseline else { return nil }
        return bounds.minY + frames(subviews)[0].minY + subviews[0].dimensions(in: .unspecified)[guide]
    }
}

private struct RadicalShape: Shape {
    /// Width of the part before the bar.
    let hook: CGFloat

    func path(in rect: CGRect) -> Path {
        Path { path in
            path.move(to: CGPoint(x: rect.minX + 1, y: rect.midY + 2))
            path.addLine(to: CGPoint(x: rect.minX + hook * 0.3, y: rect.midY))
            path.addLine(to: CGPoint(x: rect.minX + hook * 0.6, y: rect.maxY - 2))
            path.addLine(to: CGPoint(x: rect.minX + hook, y: rect.minY + 1))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + 1))
        }
    }
}
