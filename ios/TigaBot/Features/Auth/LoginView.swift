import SwiftUI

/// Sign-in: server and email, then the emailed code.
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
    @State private var server = ServerURL.stored?.absoluteString ?? ""
    @State private var email = ""
    @State private var code = ""
    @State private var isWorking = false
    @State private var errorMessage: String?
    @State private var infoMessage: String?
    @FocusState private var focus: Field?

    var body: some View {
        ZStack(alignment: .top) {
            Palette.accent.ignoresSafeArea()

            VStack(alignment: .leading, spacing: 0) {
                hero
                sheet
            }
            // The container's bottom edge only: the keyboard must still push
            // the form up, or it covers the button.
            .ignoresSafeArea(.container, edges: .bottom)
            .animation(.easeInOut(duration: 0.2), value: focus)
        }
    }

    /// A blue field carrying the wordmark and greeting, with the form on a
    /// white sheet that rises over it. The greeting steps aside while typing,
    /// so the fields and the button fit above the keyboard.
    private var hero: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 0) {
                Text("Tiga").foregroundStyle(.white)
                Text(" Bot").foregroundStyle(.white.opacity(0.65))
            }
            .font(Typography.font(size: 24, weight: .bold))
            .padding(.bottom, focus == nil ? 44 : 0)

            if focus == nil {
                Text("Welcome back")
                    .font(Typography.font(size: 40, weight: .bold))
                    .foregroundStyle(.white)
                Text("Password-free sign in.")
                    .font(Typography.font(size: 17))
                    .foregroundStyle(.white.opacity(0.85))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 24)
        .padding(.top, focus == nil ? 40 : 16)
        .padding(.bottom, focus == nil ? 36 : 20)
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

        if let notice = appState.auth.notice {
            message(notice, color: Palette.warningInk)
        }

        field("Server", text: $server, prompt: "bot.example.com", field: .server)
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
            appState.auth.notice = nil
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
            // Success flips `auth.phase`, which replaces this screen.
            try await appState.auth.submitCode(code, server: server)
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
                .background(Palette.surface, in: RoundedRectangle(cornerRadius: Metrics.controlRadius))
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
