import SwiftUI

/// Dark-mode iridescent avatar pairs so agents and people stay distinguishable
/// at a glance against Feather (`#1B1D24`) cards.
enum AvatarPalette {
    struct Pair: Sendable {
        let background: Color
        let foreground: Color
    }

    static let pairs: [Pair] = [
        Pair(background: Color(hex: 0x12332F), foreground: Color(hex: 0x7FE0D6)), // sheen teal
        Pair(background: Color(hex: 0x2A2550), foreground: Color(hex: 0xCFC8FF)), // sheen violet
        Pair(background: Color(hex: 0x172940), foreground: Color(hex: 0x93C5FD)), // moonlight blue
        Pair(background: Color(hex: 0x2D2414), foreground: Color(hex: 0xF5B942)), // ember gold
        Pair(background: Color(hex: 0x331B2A), foreground: Color(hex: 0xF0ABCE)), // dusk rose
        Pair(background: Color(hex: 0x143025), foreground: Color(hex: 0x6EE7B7)), // oil slick green
        Pair(background: Color(hex: 0x282138), foreground: Color(hex: 0xD8B4FE)), // plum
        Pair(background: Color(hex: 0x1F2130), foreground: Color(hex: 0xEDEBE6)), // slate bone
    ]

    static func pair(for seed: String) -> Pair {
        guard !seed.isEmpty else { return pairs[0] }
        var hash: UInt64 = 5381
        for byte in seed.utf8 {
            hash = (hash &* 33) &+ UInt64(byte)
        }
        return pairs[Int(hash % UInt64(pairs.count))]
    }
}
