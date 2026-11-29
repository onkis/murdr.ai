import SwiftUI
import Observation

@main
struct TigaBotApp: App {
    @State private var appState = AppState()

    var body: some Scene {
        WindowGroup {
            Group {
                switch appState.auth.phase {
                case .restoring:
                    LaunchView()
                case .signedOut:
                    LoginView()
                case .signedIn:
                    RootTabView()
                }
            }
            .environment(appState)
            .tint(Palette.accent)
            // The palette is light-only for now.
            .preferredColorScheme(.light)
            .task { await appState.auth.restore() }
        }
    }
}

/// Shown for the moment it takes to check a saved session, so a signed-in
/// person never sees the login screen flash by.
private struct LaunchView: View {
    var body: some View {
        ZStack {
            Palette.accent.ignoresSafeArea()
            ProgressView().tint(.white)
        }
    }
}

@MainActor
@Observable
final class AppState {
    let auth = AuthStore()

    var client: APIClient { auth.client }
}
