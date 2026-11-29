import SwiftUI

/// The mockups give every person a different pastel avatar — Andre blue, Bryce
/// peach, Jessica pink — so a list reads as distinct rows at a glance rather
/// than as one column of identical blue circles.
///
/// The colour is derived from the person's identity, not their position, so it
/// stays the same as a list is sorted, filtered, or paged.
enum AvatarPalette {
    struct Pair: Sendable {
        let background: Color
        let foreground: Color
    }

    /// Tailwind 100/800 pairs, matching the ramps the concept is built on.
    static let pairs: [Pair] = [
        Pair(background: Color(hex: 0xDBEAFE), foreground: Color(hex: 0x1E40AF)), // blue
        Pair(background: Color(hex: 0xFFEDD5), foreground: Color(hex: 0x9A3412)), // orange
        Pair(background: Color(hex: 0xE0E7FF), foreground: Color(hex: 0x3730A3)), // indigo
        Pair(background: Color(hex: 0xFCE7F3), foreground: Color(hex: 0x9D174D)), // pink
        Pair(background: Color(hex: 0xFEF3C7), foreground: Color(hex: 0x92400E)), // amber
        Pair(background: Color(hex: 0xDCFCE7), foreground: Color(hex: 0x166534)), // green
        Pair(background: Color(hex: 0xCFFAFE), foreground: Color(hex: 0x155E75)), // cyan
        Pair(background: Color(hex: 0xE5E7EB), foreground: Color(hex: 0x374151)), // gray
    ]

    /// Stable across launches and devices: `Hasher` is seeded per process, so
    /// using it here would recolour everyone on every run.
    static func pair(for seed: String) -> Pair {
        guard !seed.isEmpty else { return pairs[0] }
        var hash: UInt64 = 5381
        for byte in seed.utf8 {
            hash = (hash &* 33) &+ UInt64(byte)
        }
        return pairs[Int(hash % UInt64(pairs.count))]
    }
}
