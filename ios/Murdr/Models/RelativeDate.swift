import Foundation

extension Date {
    /// "6 days ago" — the concept's only date format.
    ///
    /// Deliberately not a member of any view model: list and person rows format
    /// dates from nonisolated code, and hanging this off a `@MainActor` type
    /// forces those call sites to hop actors for a pure string transform.
    var relativeDescription: String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter.localizedString(for: self, relativeTo: .now)
    }
}
