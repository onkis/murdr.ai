import SwiftUI
import Observation

@main
struct MurdrApp: App {
    @State private var appState = AppState()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            Group {
                switch appState.auth.phase {
                case .restoring:
                    LaunchView()
                case .signedOut:
                    // At most one server is saved here, and its session ended.
                    let ended = appState.auth.servers.first
                    LoginView(server: ended?.server.absoluteString, email: ended?.accountEmail)
                case .choosingServer:
                    ServerChooserView()
                case .signedIn:
                    RootTabView()
                }
            }
            .environment(appState)
            .tint(Palette.accent)
            // Iridescent dark identity.
            .preferredColorScheme(.dark)
            .task { await appState.auth.restore() }
            .onChange(of: scenePhase) { _, phase in
                if phase == .active { appState.auth.expireOutdated() }
            }
        }
    }
}

/// Shown for the moment it takes to check a saved session, so a signed-in
/// person never sees the login screen flash by.
private struct LaunchView: View {
    var body: some View {
        ZStack {
            Palette.night.ignoresSafeArea()
            VStack(spacing: 16) {
                Image("MurdrMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 64, height: 64)
                    .clipShape(RoundedRectangle(cornerRadius: 15))
                ProgressView().tint(Palette.teal)
            }
        }
    }
}

@MainActor
@Observable
final class AppState {
    let auth = AuthStore()
}
