import SwiftUI

struct RootTabView: View {
    private enum Tab: Hashable { case agents, account }

    @Environment(AppState.self) private var appState
    @State private var tab: Tab = .agents

    var body: some View {
        TabView(selection: $tab) {
            // The id starts the agents screen over for another server, closing
            // any open chat. It sits inside the tab so the tab itself, and the
            // selection, stay put.
            ZStack {
                if let server = appState.auth.serverURL {
                    AgentsHomeView(server: server).id(server)
                }
            }
            .tabItem { Label("Agents", systemImage: "bubble.left") }
            .tag(Tab.agents)

            AccountView()
                .tabItem { Label("Account", systemImage: "person.crop.circle") }
                .tag(Tab.account)
        }
    }
}
