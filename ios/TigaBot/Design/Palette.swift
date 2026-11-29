import SwiftUI

/// Colors lifted from `Tiga Mobile Concept.html`. The concept is built on the
/// Tailwind blue/gray ramps, so these are the Tailwind hexes it actually used
/// rather than approximations — `accent` is blue-700, not blue-600, because
/// that is the shade the screens lean on for primary surfaces and buttons.
enum Palette {
    // Brand
    static let accent = Color(hex: 0x1D4ED8)        // blue-700 — primary buttons, active tab
    static let accentPressed = Color(hex: 0x1E40AF) // blue-800
    static let accentLink = Color(hex: 0x2563EB)    // blue-600 — inline links, chips
    static let accentWash = Color(hex: 0xEFF6FF)    // blue-50 — card tints
    static let accentWashStrong = Color(hex: 0xDBEAFE) // blue-100 — avatars, badges

    // Text
    static let ink = Color(hex: 0x111827)           // gray-900 — titles
    static let inkBody = Color(hex: 0x374151)       // gray-700 — body
    static let inkSecondary = Color(hex: 0x4B5563)  // gray-600 — subtitles, meta
    static let inkTertiary = Color(hex: 0x6B7280)   // gray-500 — section labels

    // Surfaces
    static let surface = Color.white
    static let canvas = Color(hex: 0xF7F8FA)        // app background
    static let canvasAlt = Color(hex: 0xF9FAFB)     // gray-50 — inset rows
    static let fill = Color(hex: 0xF1F2F4)          // segmented control track
    static let hairline = Color(hex: 0xE5E7EB)      // gray-200 — borders, dividers
    static let hairlineStrong = Color(hex: 0xD1D5DB) // gray-300

    // Status
    static let success = Color(hex: 0x16A34A)       // green-600 — live dots
    static let warning = Color(hex: 0xF59E0B)       // amber-500
    static let danger = Color(hex: 0xDC2626)        // red-600
    static let dangerWash = Color(hex: 0xFEF2F2)    // red-50
    static let dangerBorder = Color(hex: 0xFECACA)  // red-200
    static let warningBorder = Color(hex: 0xFDE68A) // amber-200
    static let warningInk = Color(hex: 0xB45309)    // amber-700
    /// The floating "Ask Clarence" pill is near-black in the mockups, not blue.
    static let inverseSurface = Color(hex: 0x111827)
    static let successInk = Color(hex: 0x166534)    // green-800
    static let successWash = Color(hex: 0xDCFCE7)   // green-100
    static let indigoInk = Color(hex: 0x3730A3)     // indigo-800
    static let indigoWash = Color(hex: 0xEEF2FF)    // indigo-50
}

extension Color {
    /// `Color(hex: 0x1D4ED8)` — keeps the token table readable against the
    /// hexes in the concept's CSS.
    init(hex: UInt32, opacity: Double = 1) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255,
            opacity: opacity
        )
    }
}
