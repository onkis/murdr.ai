import SwiftUI

/// The concept sets `font-family: Figtree, system-ui, sans-serif` and uses
/// weights 400/500/600/700/800.
///
/// No Figtree binaries ship in this repo — the concept bundled woff2 subsets,
/// which iOS cannot register. Drop the TTFs into `Resources/Fonts` and list
/// them under `UIAppFonts` (see `Resources/Fonts/README.md`); until then every
/// call here falls back to the system font at the same weight, so layout is
/// correct and only the typeface differs.
enum Typography {
    static let familyName = "Figtree"

    /// True once Figtree is registered, so callers don't have to care.
    static let isBrandFontAvailable: Bool = {
        UIFont(name: familyName + "-Regular", size: 12) != nil
            || UIFont(name: familyName, size: 12) != nil
    }()

    static func font(size: CGFloat, weight: Font.Weight = .regular) -> Font {
        guard isBrandFontAvailable else {
            return .system(size: size, weight: weight)
        }
        return .custom(familyName, size: size).weight(weight)
    }

    // Scale as used by the screens.
    static var screenTitle: Font { font(size: 24, weight: .bold) }        // "Agents", "People"
    static var cardTitle: Font { font(size: 17, weight: .semibold) }      // "Clarence", "New List"
    static var rowTitle: Font { font(size: 15, weight: .semibold) }       // person name
    static var body: Font { font(size: 15, weight: .regular) }
    static var meta: Font { font(size: 13, weight: .regular) }           // "6 days ago"
    static var statValue: Font { font(size: 20, weight: .bold) }          // "1 of 1"
    static var sectionLabel: Font { font(size: 11, weight: .semibold) }   // "THREADS", "AGENT ACTIVITY"
    static var tabLabel: Font { font(size: 10, weight: .medium) }
}

enum Metrics {
    static let screenPadding: CGFloat = 16
    static let cardRadius: CGFloat = 12
    static let controlRadius: CGFloat = 10
    static let chipRadius: CGFloat = 8
    static let rowSpacing: CGFloat = 12
    static let avatarSize: CGFloat = 36
}
