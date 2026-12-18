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

extension String {
    /// Turns bare URLs into tappable links.
    ///
    /// Agent replies cite record URLs as plain text rather than markdown, so
    /// without this the sequence and person links in a transcript are dead
    /// text. Markdown is parsed first for the cases that do use it.
    var linkified: AttributedString {
        var attributed = (try? AttributedString(
            markdown: self,
            options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        )) ?? AttributedString(self)

        guard let detector = try? NSDataDetector(
            types: NSTextCheckingResult.CheckingType.link.rawValue
        ) else {
            return attributed
        }

        let plain = String(attributed.characters)
        let matches = detector.matches(
            in: plain,
            range: NSRange(plain.startIndex..., in: plain)
        )

        for match in matches {
            guard let url = match.url,
                  let range = Range(match.range, in: plain),
                  let lower = AttributedString.Index(range.lowerBound, within: attributed),
                  let upper = AttributedString.Index(range.upperBound, within: attributed)
            else { continue }

            // Skip anything markdown already linked, so an explicit target is
            // never overwritten by the detector's guess.
            if attributed[lower..<upper].runs.contains(where: { $0.link != nil }) { continue }
            attributed[lower..<upper].link = url
            attributed[lower..<upper].underlineStyle = .single
        }
        return attributed
    }
}
