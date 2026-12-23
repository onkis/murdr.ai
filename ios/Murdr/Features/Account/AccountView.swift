import SwiftUI

/// Who is signed in, to which servers, and the way out.
struct AccountView: View {
    @Environment(AppState.self) private var appState

    private var auth: AuthStore { appState.auth }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    identityCard
                    detailsCard
                    ServerListSection()
                    signOutButton
                }
                .padding(Metrics.screenPadding)
            }
            .background(Palette.canvas)
            .navigationTitle("Account")
            .task(id: auth.serverURL) { await auth.refreshProfile() }
        }
    }

    private var identityCard: some View {
        Card {
            HStack(spacing: 12) {
                InitialsAvatar(initials: auth.user?.initials ?? "?", size: 44)
                VStack(alignment: .leading, spacing: 3) {
                    Text(auth.user?.name ?? "Signed in")
                        .font(Typography.cardTitle)
                        .foregroundStyle(Palette.ink)
                    if let email = auth.user?.email {
                        Text(email)
                            .font(Typography.meta)
                            .foregroundStyle(Palette.inkSecondary)
                    }
                }
                Spacer()
            }
        }
    }

    private var detailsCard: some View {
        Card(padding: 0) {
            VStack(spacing: 0) {
                if let orgName = auth.org?.name {
                    detailRow("Team", value: orgName)
                    Divider().overlay(Palette.hairline)
                }
                detailRow("Server", value: auth.serverURL.map(ServerURL.label) ?? "—")
                if let role = roleLabel {
                    Divider().overlay(Palette.hairline)
                    detailRow("Role", value: role)
                }
            }
        }
    }

    private var roleLabel: String? {
        guard let user = auth.user else { return nil }
        if user.isAdmin == true { return "Admin" }
        if user.isAgentAdmin { return "Agent admin" }
        return "Member"
    }

    private func detailRow(_ label: String, value: String) -> some View {
        HStack {
            Text(label)
                .font(Typography.meta)
                .foregroundStyle(Palette.inkSecondary)
            Spacer()
            Text(value)
                .font(Typography.font(size: 14, weight: .semibold))
                .foregroundStyle(Palette.ink)
                .lineLimit(1)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
    }

    private var signOutButton: some View {
        SecondaryButton(
            title: signOutTitle,
            systemImage: "rectangle.portrait.and.arrow.right"
        ) {
            guard let server = auth.serverURL else { return }
            Task { await auth.signOut(of: server) }
        }
    }

    /// Names the server when there are several, so it is clear which one ends.
    private var signOutTitle: String {
        guard auth.servers.count > 1, let active = auth.active else { return "Sign out" }
        return "Sign out of \(active.title)"
    }
}
