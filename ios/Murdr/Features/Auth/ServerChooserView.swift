import SwiftUI

/// Shown when the active session ended while other servers are still saved.
struct ServerChooserView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Image("MurdrMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 34, height: 34)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                Text("Choose a server")
                    .font(Typography.font(size: 28, weight: .bold))
                    .foregroundStyle(Palette.ink)
                if let notice = appState.auth.notice {
                    Text(notice)
                        .font(Typography.font(size: 14))
                        .foregroundStyle(Palette.warningInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
                ServerListSection()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(Metrics.screenPadding)
            .padding(.top, 24)
        }
        .background(Palette.canvas)
    }
}
