import SwiftUI

/// Iridescent dark palette for murdr.ai (matching murdr.ai-v5).
enum Palette {
    // Brand
    static let night = Color(hex: 0x0E0F13)           // deepest ground, button ink on bright violet
    static let accent = Color(hex: 0x8B7DF5)          // primary CTA fill, active tab
    static let accentPressed = Color(hex: 0x7C6CF2)   // sheen violet
    static let accentLink = Color(hex: 0xB9B2FF)      // lavender wordmark & inline links
    static let accentWash = Color(hex: 0x2A2550)      // subtle violet wash
    static let accentWashStrong = Color(hex: 0x3A336E)
    static let teal = Color(hex: 0x3FB8AF)            // sheen teal — .ai suffix, progress bars

    // Text
    static let ink = Color(hex: 0xEDEBE6)             // bone — primary titles & text
    static let inkBody = Color(hex: 0xEDEBE6)
    static let inkSecondary = Color(hex: 0xA3A6B4)    // muted — subtitles, meta
    static let inkTertiary = Color(hex: 0x6B6F7B)     // subtle — section labels

    // Surfaces
    static let surface = Color(hex: 0x1B1D24)         // feather — cards & panels
    static let canvas = Color(hex: 0x121318)          // app viewport background
    static let canvasAlt = Color(hex: 0x0E0F13)       // night — inset rows & inputs
    static let fill = Color(hex: 0x1F2130)            // active surface / neutral badge
    static let hairline = Color(hex: 0x2A2D38)        // borders, dividers
    static let hairlineStrong = Color(hex: 0x383C4B)

    // Status
    static let success = Color(hex: 0x3FB8AF)         // sheen teal — live dots
    static let warning = Color(hex: 0xF5B942)         // dark-tuned amber
    static let danger = Color(hex: 0xF87171)          // dark-tuned red ink
    static let dangerWash = Color(hex: 0x31171B)
    static let dangerBorder = Color(hex: 0x7F1D1D)
    static let warningBorder = Color(hex: 0x2D2414)
    static let warningInk = Color(hex: 0xF5B942)
    static let inverseSurface = Color(hex: 0xEDEBE6)
    static let successInk = Color(hex: 0x7FE0D6)      // teal ink
    static let successWash = Color(hex: 0x12332F)     // teal wash
    static let indigoInk = Color(hex: 0xCFC8FF)
    static let indigoWash = Color(hex: 0x2A2550)

    // Code — the dark `--murdr-code-*` values in frontend/tailwind/core.css
    static let codeComment = Color(hex: 0x7D8294)
    static let codeKeyword = Color(hex: 0xB9B2FF)
    static let codeString = Color(hex: 0x7FE0D6)
    static let codeNumber = Color(hex: 0xF5B942)
    static let codeKey = Color(hex: 0x82BEFF)
}

extension Color {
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
