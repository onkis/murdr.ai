import SwiftUI
import Observation

@main
struct MurdrApp: App {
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
            // Iridescent dark identity.
            .preferredColorScheme(.dark)
            .task { await appState.auth.restore() }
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

    var client: APIClient { auth.client }
}
