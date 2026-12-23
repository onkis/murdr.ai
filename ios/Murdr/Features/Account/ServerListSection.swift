import SwiftUI

/// The saved servers: tap one to use it, sign in again where the session
/// ended, sign out of any, or connect to another.
struct ServerListSection: View {
    @Environment(AppState.self) private var appState
    @State private var login: LoginRequest?

    /// What the login sheet starts with.
    private struct LoginRequest: Identifiable {
        let id = UUID()
        var server = ""
        var email = ""
    }

    private var auth: AuthStore { appState.auth }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionLabel(text: "Servers")
            Card(padding: 0) {
                VStack(spacing: 0) {
                    ForEach(auth.servers) { saved in
                        row(saved)
                        Divider().overlay(Palette.hairline)
                    }
                    connectButton
                }
            }
        }
        .sheet(item: $login) { request in
            LoginView(server: request.server, email: request.email) { login = nil }
        }
    }

    private func row(_ saved: SavedServer) -> some View {
        let isActive = saved.server == auth.serverURL
        return HStack(spacing: 0) {
            Button { open(saved) } label: {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(saved.title)
                            .font(Typography.font(size: 16, weight: .semibold))
                            .foregroundStyle(Palette.ink)
                        if saved.title != saved.address { detail(saved.address) }
                        if let email = saved.accountEmail { detail(email) }
                    }
                    .lineLimit(1)
                    Spacer(minLength: 8)
                    if !saved.isConnected {
                        StatusPill(text: "Sign in again", tone: .warning)
                    }
                }
                .padding(.leading, 14)
                .padding(.vertical, 12)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(isActive ? .isSelected : [])

            if isActive {
                Image(systemName: "checkmark")
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(Palette.accent)
                    .frame(width: 48)
                    .accessibilityHidden(true)
            } else {
                rowMenu(saved)
            }
        }
    }

    private func detail(_ text: String) -> some View {
        Text(text)
            .font(Typography.meta)
            .foregroundStyle(Palette.inkSecondary)
    }

    private func rowMenu(_ saved: SavedServer) -> some View {
        Menu {
            Button(role: .destructive) {
                Task { await auth.signOut(of: saved.server) }
            } label: {
                if saved.isConnected {
                    Label("Sign out", systemImage: "rectangle.portrait.and.arrow.right")
                } else {
                    Label("Remove", systemImage: "trash")
                }
            }
        } label: {
            Image(systemName: "ellipsis")
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(Palette.inkSecondary)
                .frame(width: 48, height: 44)
                .contentShape(Rectangle())
        }
        .accessibilityLabel("Options for \(saved.title)")
    }

    private var connectButton: some View {
        Button { login = LoginRequest() } label: {
            HStack(spacing: 8) {
                Image(systemName: "plus").font(.system(size: 14, weight: .semibold))
                Text("Connect to another server").font(Typography.font(size: 15, weight: .semibold))
                Spacer()
            }
            .foregroundStyle(Palette.accent)
            .padding(14)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private func open(_ saved: SavedServer) {
        if saved.isConnected {
            auth.switchTo(saved.server)
        } else {
            login = LoginRequest(server: saved.server.absoluteString, email: saved.accountEmail ?? "")
        }
    }
}
