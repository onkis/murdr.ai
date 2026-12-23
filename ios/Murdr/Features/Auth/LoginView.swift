import SwiftUI

/// Sign-in: server and email, then the emailed code.
///
/// The whole screen when nobody is signed in, or a sheet (`onClose` is set)
/// for connecting to one more server.
///
/// The same two requests the web login page makes (`POST /auth/login`, then
/// `POST /auth/enter-code`); see `LoginService`. In a dev server the code is
/// printed in the server log instead of emailed.
struct LoginView: View {
    @Environment(AppState.self) private var appState

    private enum Step: Equatable {
        case email
        case code(server: URL)
    }

    private enum Field: Hashable { case server, email, code }

    @State private var step: Step = .email
    @State private var server: String
    @State private var email: String
    @State private var code = ""
    @State private var isWorking = false
    @State private var errorMessage: String?
    @State private var infoMessage: String?
    @FocusState private var focus: Field?

    /// Closes the sheet: cancelled, or signed in.
    private let onClose: (() -> Void)?

    /// Without a `server`, the field starts with the last one typed.
    init(server: String? = nil, email: String? = nil, onClose: (() -> Void)? = nil) {
        _server = State(initialValue: server ?? ServerURL.stored?.absoluteString ?? "")
        _email = State(initialValue: email ?? "")
        self.onClose = onClose
    }

    /// A code being checked may already have signed in, so it is too late to
    /// cancel.
    private var isSubmittingCode: Bool { isWorking && step != .email }

    var body: some View {
        ZStack(alignment: .top) {
            Palette.night.ignoresSafeArea()

            VStack(alignment: .leading, spacing: 0) {
                hero
                sheet
            }
            // The container's bottom edge only: the keyboard must still push
            // the form up, or it covers the button.
            .ignoresSafeArea(.container, edges: .bottom)
            .animation(.easeInOut(duration: 0.2), value: focus)
        }
        .interactiveDismissDisabled(isSubmittingCode)
    }

    private var hero: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Image("MurdrMark")
                    .resizable()
                    .scaledToFit()
                    .frame(width: 34, height: 34)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
                HStack(spacing: 0) {
                    Text("murdr").foregroundStyle(Palette.accentLink)
                    Text(".ai").foregroundStyle(Palette.teal)
                }
                .font(Typography.font(size: 24, weight: .bold))
                if let onClose {
                    Spacer()
                    Button("Cancel", action: onClose)
                        .font(Typography.font(size: 16, weight: .semibold))
                        .foregroundStyle(Palette.accent)
                        .disabled(isSubmittingCode)
                }
            }
            .padding(.bottom, focus == nil ? 36 : 0)

            if focus == nil {
                Text("Clever, watchful,\nnever alone.")
                    .font(Typography.font(size: 32, weight: .bold))
                    .foregroundStyle(Palette.ink)
                Text("Password-free sign in.")
                    .font(Typography.font(size: 16))
                    .foregroundStyle(Palette.inkSecondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 24)
        .padding(.top, focus == nil ? 36 : 16)
        .padding(.bottom, focus == nil ? 32 : 20)
    }

    private var sheet: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                switch step {
                case .email: emailStep
                case .code(let server): codeStep(server: server)
                }
            }
            .padding(.horizontal, 24)
            .padding(.top, 28)
            .padding(.bottom, 40)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(
            UnevenRoundedRectangle(
                topLeadingRadius: 28,
                bottomLeadingRadius: 0,
                bottomTrailingRadius: 0,
                topTrailingRadius: 28
            )
            .fill(Palette.surface)
            .ignoresSafeArea(.container, edges: .bottom)
        )
    }

    // MARK: - Step 1

    @ViewBuilder
    private var emailStep: some View {
        heading("Log in", "Enter your team's server and your email. We'll send you a code.")

        // On the sheet, the screen behind it already says so.
        if onClose == nil, let notice = appState.auth.notice {
            message(notice, color: Palette.warningInk)
        }

        field("Server", text: $server, prompt: "murdr.example.com", field: .server)
            .keyboardType(.URL)
            .textContentType(.URL)
            .submitLabel(.next)
            .onSubmit { focus = .email }

        field("Email", text: $email, prompt: "you@example.com", field: .email)
            .keyboardType(.emailAddress)
            .textContentType(.emailAddress)
            .submitLabel(.continue)
            .onSubmit { Task { await requestCode() } }

        if let errorMessage { message(errorMessage, color: Palette.danger) }

        PrimaryButton(title: isWorking ? "Sending…" : "Email me a code") {
            Task { await requestCode() }
        }
        .disabled(isWorking || server.trimmed.isEmpty || email.trimmed.isEmpty)
        .opacity(isWorking || server.trimmed.isEmpty || email.trimmed.isEmpty ? 0.5 : 1)
    }

    // MARK: - Step 2

    @ViewBuilder
    private func codeStep(server: URL) -> some View {
        heading("Enter your code", "We sent a 6-character code to \(email.trimmed). It works for 10 minutes.")

        field("Code", text: $code, prompt: "ABC123", field: .code)
            .textInputAutocapitalization(.characters)
            .textContentType(.oneTimeCode)
            .font(.system(size: 22, weight: .semibold, design: .monospaced))
            .submitLabel(.go)
            .onSubmit { Task { await submitCode(server: server) } }

        if let errorMessage { message(errorMessage, color: Palette.danger) }
        if let infoMessage { message(infoMessage, color: Palette.successInk) }

        PrimaryButton(title: isWorking ? "Signing in…" : "Sign in") {
            Task { await submitCode(server: server) }
        }
        .disabled(isWorking || code.trimmed.isEmpty)
        .opacity(isWorking || code.trimmed.isEmpty ? 0.5 : 1)

        HStack {
            Button("Send a new code") { Task { await requestCode(isResend: true) } }
            Spacer()
            Button("Use a different email") {
                step = .email
                code = ""
                errorMessage = nil
                infoMessage = nil
            }
        }
        .font(Typography.font(size: 14, weight: .semibold))
        .foregroundStyle(Palette.accent)
        .disabled(isWorking)
    }

    // MARK: - Actions

    private func requestCode(isResend: Bool = false) async {
        guard !isWorking else { return }
        isWorking = true
        errorMessage = nil
        infoMessage = nil
        defer { isWorking = false }

        do {
            let resolved = try await appState.auth.requestCode(email: email, server: server)
            server = resolved.absoluteString
            code = ""
            step = .code(server: resolved)
            focus = .code
            if isResend { infoMessage = "A new code is on its way." }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func submitCode(server: URL) async {
        guard !isWorking, !code.trimmed.isEmpty else { return }
        isWorking = true
        errorMessage = nil
        infoMessage = nil
        defer { isWorking = false }

        do {
            // Success makes this the active server. If nobody was signed in,
            // that also replaces this screen.
            try await appState.auth.submitCode(code, email: email, server: server)
            onClose?()
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    // MARK: - Pieces

    @ViewBuilder
    private func heading(_ title: String, _ subtitle: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(Typography.font(size: 28, weight: .bold))
                .foregroundStyle(Palette.ink)
            Text(subtitle)
                .font(Typography.font(size: 16))
                .foregroundStyle(Palette.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func field(_ label: String, text: Binding<String>, prompt: String, field: Field) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(label)
                .font(Typography.font(size: 13, weight: .semibold))
                .foregroundStyle(Palette.inkSecondary)
            TextField("", text: text, prompt: Text(prompt).foregroundStyle(Palette.inkTertiary))
                .focused($focus, equals: field)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .font(Typography.font(size: 17))
                .foregroundStyle(Palette.ink)
                .padding(.horizontal, 14)
                .padding(.vertical, 12)
                .background(Palette.canvasAlt, in: RoundedRectangle(cornerRadius: Metrics.controlRadius))
                .overlay(
                    RoundedRectangle(cornerRadius: Metrics.controlRadius)
                        .stroke(Palette.hairlineStrong, lineWidth: 1)
                )
                .accessibilityLabel(label)
        }
    }

    private func message(_ text: String, color: Color) -> some View {
        Text(text)
            .font(Typography.font(size: 14))
            .foregroundStyle(color)
            .fixedSize(horizontal: false, vertical: true)
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
