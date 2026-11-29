import SwiftUI

struct RootTabView: View {
    var body: some View {
        TabView {
            AgentsHomeView()
                .tabItem { Label("Agents", systemImage: "bubble.left") }

            AccountView()
                .tabItem { Label("Account", systemImage: "person.crop.circle") }
        }
    }
}
