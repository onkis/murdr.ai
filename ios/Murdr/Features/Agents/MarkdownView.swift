import SwiftUI
import UIKit

/// An agent's reply: Markdown drawn as native views, one per block.
struct MarkdownView: View {
    let document: MarkdownDocument

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(document.blocks) { block in
                BlockView(block: block)
            }
        }
        .foregroundStyle(Palette.ink)
        .tint(Palette.accentLink)
        .textSelection(.enabled)
    }
}

private struct BlockView: View {
    let block: MarkdownBlock

    private static let indent: CGFloat = 22

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 0) {
            if block.listDepth > 0 {
                Text(block.marker ?? "")
                    .font(Typography.font(size: 17))
                    .foregroundStyle(Palette.inkSecondary)
                    .lineLimit(1)
                    .fixedSize()
                    .padding(.trailing, 6)
                    .frame(minWidth: Self.indent, alignment: .leading)
            }
            content
        }
        .padding(.leading, CGFloat(max(block.listDepth - 1, 0)) * Self.indent)
        .padding(.leading, CGFloat(block.quoteDepth) * 12)
        .overlay(alignment: .leading) {
            if block.quoteDepth > 0 {
                Rectangle().fill(Palette.hairlineStrong).frame(width: 3)
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        switch block.content {
        case .paragraph(let text):
            Text(text.markingCode().stylingMath(size: 17))
                .font(Typography.font(size: 17))
                .foregroundStyle(block.quoteDepth > 0 ? Palette.inkSecondary : Palette.ink)
                .fixedSize(horizontal: false, vertical: true)
        case .heading(let level, let text):
            let size: CGFloat = level == 1 ? 21 : level == 2 ? 19 : 17
            Text(text.markingCode().stylingMath(size: size, weight: .bold))
                .font(Typography.font(size: size, weight: .bold))
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, block.id == 0 ? 0 : 6)
                .accessibilityAddTraits(.isHeader)
        case .code(let language, let code):
            CodeBlockView(language: language, code: code)
        case .math(let formula, let source):
            DisplayMathView(formula: formula, source: source)
        case .table(let table):
            TableView(table: table)
        case .rule:
            Rectangle().fill(Palette.hairlineStrong).frame(height: 1).padding(.vertical, 4)
        }
    }
}

private struct CodeBlockView: View {
    let language: String?
    let code: String
    @State private var isCopied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(language ?? "text")
                    .font(Typography.font(size: 12))
                    .foregroundStyle(Palette.inkSecondary)
                Spacer()
                Button(action: copy) {
                    Label(isCopied ? "Copied" : "Copy", systemImage: isCopied ? "checkmark" : "doc.on.doc")
                        .font(Typography.font(size: 12, weight: .medium))
                        .foregroundStyle(Palette.inkSecondary)
                        .frame(minHeight: 36)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(isCopied ? "Copied" : "Copy code")
            }
            .padding(.horizontal, 12)

            Rectangle().fill(Palette.hairline).frame(height: 1)

            ScrollView(.horizontal, showsIndicators: false) {
                Text(highlighted)
                    .font(Typography.mono(size: 13))
                    .fixedSize()
                    .padding(12)
            }
            // The transcript's own bottom anchor would otherwise apply here
            // too and open the code scrolled to its middle.
            .defaultScrollAnchor(.topLeading)
        }
        .background(Palette.canvasAlt, in: RoundedRectangle(cornerRadius: Metrics.chipRadius))
        .overlay(
            RoundedRectangle(cornerRadius: Metrics.chipRadius)
                .stroke(Palette.hairlineStrong, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: Metrics.chipRadius))
    }

    private var highlighted: AttributedString {
        CodeHighlighter.tokens(in: code, language: language).reduce(into: AttributedString()) { result, token in
            var piece = AttributedString(token.text)
            piece.foregroundColor = token.kind.color
            result += piece
        }
    }

    private func copy() {
        UIPasteboard.general.string = code
        isCopied = true
        Task {
            try? await Task.sleep(for: .seconds(1.5))
            isCopied = false
        }
    }
}

private struct TableView: View {
    let table: MarkdownTable

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            TableLayout(columnCount: table.alignments.count, maxColumnWidth: 240) {
                ForEach(table.rows.indices, id: \.self) { row in
                    ForEach(table.alignments.indices, id: \.self) { column in
                        cell(row: row, column: column)
                    }
                }
            }
            .overlay(Rectangle().stroke(Palette.hairlineStrong, lineWidth: 1))
        }
        .defaultScrollAnchor(.topLeading)
    }

    private func cell(row: Int, column: Int) -> some View {
        let weight: Font.Weight = row == 0 ? .semibold : .regular
        return Text(table.rows[row][column].markingCode().stylingMath(size: 15, weight: weight))
            .font(Typography.font(size: 15, weight: weight))
            .multilineTextAlignment(table.alignments[column].textAlignment)
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: table.alignments[column].frameAlignment)
            .background(Rectangle().fill(row == 0 ? Palette.canvasAlt : .clear))
            .overlay(Rectangle().stroke(Palette.hairlineStrong, lineWidth: 0.5))
    }
}

/// Lays cells out row by row. A column is as wide as its widest cell, up to a
/// limit past which text wraps: inside a horizontal scroll view nothing else
/// limits it. A row is as tall as its tallest cell.
private struct TableLayout: Layout {
    struct Measurements {
        var widths: [CGFloat]
        var heights: [CGFloat]
    }

    let columnCount: Int
    let maxColumnWidth: CGFloat

    func makeCache(subviews: Subviews) -> Measurements {
        var widths = Array(repeating: CGFloat.zero, count: columnCount)
        for (index, cell) in subviews.enumerated() {
            let ideal = cell.sizeThatFits(.unspecified).width
            widths[index % columnCount] = max(widths[index % columnCount], min(ideal.rounded(.up), maxColumnWidth))
        }
        var heights = Array(repeating: CGFloat.zero, count: subviews.count / max(columnCount, 1))
        for (index, cell) in subviews.enumerated() {
            let proposal = ProposedViewSize(width: widths[index % columnCount], height: nil)
            heights[index / columnCount] = max(heights[index / columnCount], cell.sizeThatFits(proposal).height.rounded(.up))
        }
        return Measurements(widths: widths, heights: heights)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Measurements) -> CGSize {
        CGSize(width: cache.widths.reduce(0, +), height: cache.heights.reduce(0, +))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Measurements) {
        var y = bounds.minY
        for (row, height) in cache.heights.enumerated() {
            var x = bounds.minX
            for (column, width) in cache.widths.enumerated() {
                subviews[row * columnCount + column].place(
                    at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: width, height: height)
                )
                x += width
            }
            y += height
        }
    }
}

private extension AttributedString {
    /// Gives inline code a background. SwiftUI already sets its font.
    func markingCode() -> AttributedString {
        var result = self
        for run in runs where run.inlinePresentationIntent?.contains(.code) == true {
            result[run.range].backgroundColor = Palette.canvasAlt
        }
        return result
    }
}

private extension MarkdownTable.Alignment {
    var textAlignment: TextAlignment {
        switch self {
        case .leading: .leading
        case .center: .center
        case .trailing: .trailing
        }
    }

    var frameAlignment: SwiftUI.Alignment {
        switch self {
        case .leading: .topLeading
        case .center: .top
        case .trailing: .topTrailing
        }
    }
}

private extension CodeHighlighter.Kind {
    var color: Color {
        switch self {
        case .plain: Palette.ink
        case .comment: Palette.codeComment
        case .string: Palette.codeString
        case .number: Palette.codeNumber
        case .keyword: Palette.codeKeyword
        case .key: Palette.codeKey
        }
    }
}
