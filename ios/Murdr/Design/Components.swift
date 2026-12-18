import SwiftUI

/// Small repeated pieces from the concept, pulled out so the feature views stay
/// readable. Everything here is presentation-only.

/// "RUNNING ● 1 of 1" / "ERRORED 0" / "STARTING 0" — the row of three on
/// Agents home.
///
/// Each tone carries its own label and border colour, so a non-zero errored or
/// starting count registers before the number is read. "1 of 1" renders its
/// two halves differently: the count is emphasised, the total is not.
struct StatTile: View {
    enum Tone { case running, errored, starting }

    let label: String
    let value: String
    var tone: Tone = .running

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label.uppercased())
                .font(Typography.sectionLabel)
                .foregroundStyle(labelColor)
            HStack(spacing: 5) {
                if tone == .running, leadingValue != "0" {
                    Circle()
                        .fill(Palette.success)
                        .frame(width: 7, height: 7)
                }
                Text(leadingValue)
                    .font(Typography.statValue)
                    .foregroundStyle(valueColor)
                if let trailing = trailingValue {
                    Text(trailing)
                        .font(Typography.font(size: 15, weight: .medium))
                        .foregroundStyle(Palette.inkTertiary)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(background, in: RoundedRectangle(cornerRadius: Metrics.cardRadius))
        .overlay(
            RoundedRectangle(cornerRadius: Metrics.cardRadius)
                .stroke(borderColor, lineWidth: 1)
        )
    }

    /// "1 of 1" splits so only the count is emphasised.
    private var leadingValue: String {
        value.split(separator: " ").first.map(String.init) ?? value
    }

    private var trailingValue: String? {
        let parts = value.split(separator: " ")
        guard parts.count > 1 else { return nil }
        return parts.dropFirst().joined(separator: " ")
    }

    private var labelColor: Color {
        switch tone {
        case .running: Palette.inkTertiary
        case .errored: Palette.danger
        case .starting: Palette.warningInk
        }
    }

    private var valueColor: Color {
        tone == .errored ? Palette.danger : Palette.ink
    }

    private var borderColor: Color {
        switch tone {
        case .running: Palette.hairline
        case .errored: Palette.dangerBorder
        case .starting: Palette.warningBorder
        }
    }

    // All three tiles stay white in the mockups; the tone shows in the border
    // and the label, not as a fill.
    private var background: Color { Palette.surface }
}

/// Initials avatar — "C" for Clarence, "KC" for Kyle Coleman.
///
/// `colorSeed` opts into the per-person pastel colouring the mockups use. Left
/// nil, the avatar stays on the brand blue, which is what the agent avatars do.
struct InitialsAvatar: View {
    let initials: String
    var size: CGFloat = Metrics.avatarSize
    var colorSeed: String?
    var tint: Color = Palette.accentWashStrong
    var textColor: Color = Palette.accent

    private var pair: AvatarPalette.Pair? {
        colorSeed.map(AvatarPalette.pair(for:))
    }

    var body: some View {
        Text(initials)
            .font(Typography.font(size: size * 0.38, weight: .semibold))
            .foregroundStyle(pair?.foreground ?? textColor)
            .frame(width: size, height: size)
            .background(pair?.background ?? tint, in: Circle())
    }
}

/// Agent avatar: a rounded square rather than a circle, with a status dot
/// notched into the corner — the mockups use that shape to tell an agent apart
/// from a person at a glance.
struct AgentAvatar: View {
    let initials: String
    var size: CGFloat = 44
    /// Raw `OH_AGENT_STATUS_*` value; resolved through `Agent.Status` so the
    /// dot can never disagree with the pill beside it.
    var status: Int?
    /// Opts into a per-agent colour. A fleet of agents reads as a list of
    /// distinct things rather than one repeated tile — the same reason people
    /// get coloured avatars. Left nil, the agent keeps the brand indigo.
    var colorSeed: String?

    private var pair: AvatarPalette.Pair? {
        colorSeed.map(AvatarPalette.pair(for:))
    }

    var body: some View {
        Text(initials)
            .font(Typography.font(size: size * 0.42, weight: .bold))
            .foregroundStyle(pair?.foreground ?? Palette.indigoInk)
            .frame(width: size, height: size)
            .background(
                pair?.background ?? Palette.indigoWash,
                in: RoundedRectangle(cornerRadius: size * 0.28)
            )
            .overlay(alignment: .bottomTrailing) {
                if let status, let tint = Self.statusTint(status) {
                    Circle()
                        .fill(tint)
                        .frame(width: size * 0.3, height: size * 0.3)
                        .overlay(Circle().stroke(Palette.surface, lineWidth: 2))
                        .offset(x: size * 0.08, y: size * 0.08)
                }
            }
    }

    private static func statusTint(_ status: Int) -> Color? {
        switch Agent.Status(rawValue: status) {
        case .running: Palette.success
        case .starting, .deleting: Palette.warning
        case .errored, .terminated: Palette.danger
        default: nil
        }
    }
}

/// Status pill: "Running", "Membership verified", "Finished successfully".
struct StatusPill: View {
    enum Tone { case neutral, success, accent, indigo, warning, danger }

    let text: String
    var tone: Tone = .neutral

    var body: some View {
        Text(text)
            .font(Typography.font(size: 11, weight: .semibold))
            .foregroundStyle(foreground)
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(background, in: Capsule())
    }

    private var foreground: Color {
        switch tone {
        case .neutral: Palette.inkSecondary
        case .success: Palette.successInk
        case .accent: Palette.accent
        case .indigo: Palette.indigoInk
        case .warning: Palette.warningInk
        case .danger: Palette.danger
        }
    }

    private var background: Color {
        switch tone {
        case .neutral: Palette.fill
        case .success: Palette.successWash
        case .accent: Palette.accentWash
        case .indigo: Palette.indigoWash
        case .warning: Palette.warningBorder
        case .danger: Palette.dangerWash
        }
    }
}

/// Tappable chip — "Add filter", "Sort: Name", suggestion chips in chat.
struct Chip: View {
    let text: String
    var systemImage: String?
    var action: () -> Void = {}

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                if let systemImage {
                    Image(systemName: systemImage).font(.system(size: 11, weight: .semibold))
                }
                Text(text).font(Typography.font(size: 13, weight: .medium))
            }
            .foregroundStyle(Palette.inkBody)
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(Palette.surface, in: Capsule())
            .overlay(Capsule().stroke(Palette.hairlineStrong, lineWidth: 1))
        }
        .buttonStyle(.plain)
    }
}

/// Uppercase section header — "THREADS", "AGENT ACTIVITY", "OR USE YOUR EMAIL".
struct SectionLabel: View {
    let text: String

    var body: some View {
        Text(text.uppercased())
            .font(Typography.sectionLabel)
            .tracking(0.6)
            .foregroundStyle(Palette.inkTertiary)
    }
}

/// White rounded container with a hairline border — the concept's one card style.
struct Card<Content: View>: View {
    var padding: CGFloat = 14
    @ViewBuilder var content: Content

    var body: some View {
        content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.surface, in: RoundedRectangle(cornerRadius: Metrics.cardRadius))
            .overlay(
                RoundedRectangle(cornerRadius: Metrics.cardRadius)
                    .stroke(Palette.hairline, lineWidth: 1)
            )
    }
}

/// Full-width filled button — "Sign in", "Email me a code".
struct PrimaryButton: View {
    let title: String
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .font(Typography.font(size: 15, weight: .semibold))
                .foregroundStyle(Palette.night)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 13)
                .background(Palette.accent, in: RoundedRectangle(cornerRadius: Metrics.controlRadius))
        }
        .buttonStyle(.plain)
    }
}

/// Bordered button on white — "Continue with Google", "Export", "Add people".
struct SecondaryButton: View {
    let title: String
    var systemImage: String?
    /// An asset-catalog image, for brand marks that have no SF Symbol.
    var assetImage: String?
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 10) {
                if let assetImage {
                    Image(assetImage)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 20, height: 20)
                } else if let systemImage {
                    Image(systemName: systemImage)
                }
                Text(title)
                    .font(Typography.font(size: 15, weight: .medium))
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
            }
            .foregroundStyle(Palette.inkBody)
            // minWidth: 0 keeps a longer label from claiming extra width, so a
            // row of these stays evenly divided.
            .frame(minWidth: 0, maxWidth: .infinity)
            .padding(.vertical, 12)
            .background(Palette.surface, in: RoundedRectangle(cornerRadius: Metrics.controlRadius))
            .overlay(
                RoundedRectangle(cornerRadius: Metrics.controlRadius)
                    .stroke(Palette.hairlineStrong, lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
    }
}
