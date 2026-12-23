import Foundation

extension Date {
    /// "3:42 PM" for today, "Oct 1, 3:42 PM" for anything older — matching
    /// `messageTimeLabel` in `AgentPage.vue` so the two clients read
    /// the same way.
    var transcriptTimeLabel: String {
        if Calendar.current.isDateInToday(self) {
            return formatted(.dateTime.hour().minute())
        }
        return formatted(.dateTime.month(.abbreviated).day().hour().minute())
    }
}

/// Creating a detector is slow, and a streaming reply is parsed for every delta.
private let linkDetector = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue)

extension AttributedString {
    /// Turns bare URLs into tappable links.
    ///
    /// Agent replies cite record URLs as plain text rather than markdown, so
    /// without this the sequence and person links in a transcript are dead
    /// text. Text that already has a link, code and formulas are left alone.
    func linkingBareURLs() -> AttributedString {
        let plain = String(characters)
        // Every address has a dot; most paragraphs, list items and cells do
        // not need the scan.
        guard plain.contains("."), let linkDetector else { return self }

        var attributed = self
        let matches = linkDetector.matches(
            in: plain,
            range: NSRange(plain.startIndex..., in: plain)
        )

        for match in matches {
            guard let url = match.url,
                  let range = Range(match.range, in: plain),
                  let lower = AttributedString.Index(range.lowerBound, within: attributed),
                  let upper = AttributedString.Index(range.upperBound, within: attributed)
            else { continue }

            let isTaken = attributed[lower..<upper].runs.contains {
                $0.link != nil || $0[MathStyleAttribute.self] != nil || $0.inlinePresentationIntent?.contains(.code) == true
            }
            if isTaken { continue }
            attributed[lower..<upper].link = url
            attributed[lower..<upper].underlineStyle = .single
        }
        return attributed
    }
}
