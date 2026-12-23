import SwiftUI
import Observation

/// A conversation with one agent.
///
/// The transcript is the thread's message log grouped into turns by
/// `parent_user_message_id` (see `Transcript`). History is loaded a page of
/// turns at a time; new rows and the text of a reply in progress arrive on the
/// stream (`AgentMessageStream`).
struct ChatView: View {
    let agent: Agent
    /// Nil means a conversation that has not started yet.
    ///
    /// Nothing is persisted until the first message is sent — the server
    /// creates the thread from that message and titles it after it.
    var thread: AgentThread?

    @Environment(AppState.self) private var appState
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.dismiss) private var dismiss
    @State private var model: ChatViewModel
    @State private var draft = ""
    @State private var isVisible = false

    init(server: URL, agent: Agent, thread: AgentThread?) {
        self.agent = agent
        self.thread = thread
        _model = State(initialValue: ChatViewModel(server: server))
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            transcript
            composer
        }
        .background(Palette.canvas)
        .toolbar(.hidden, for: .navigationBar)
        .task { await model.load(appState: appState, thread: thread) }
        .onAppear { isVisible = true }
        .onDisappear {
            isVisible = false
            model.suspendStream()
        }
        .onChange(of: scenePhase) { _, phase in
            // iOS drops the connection in the background; Last-Event-ID makes
            // the restart seamless.
            switch phase {
            case .active:
                // Behind another tab it stays quiet; `task` picks it up again
                // when it is next shown.
                if isVisible { model.resume(appState: appState) }
            case .background: model.suspendStream()
            default: break
            }
        }
    }

    private var header: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Button { dismiss() } label: {
                    Image(systemName: "chevron.left")
                        .font(.system(size: 18, weight: .semibold))
                        .foregroundStyle(Palette.accent)
                        .frame(minWidth: 44, minHeight: 44, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Back")

                AgentAvatar(initials: agent.initials, size: 38, status: agent.status, colorSeed: agent.name)

                VStack(alignment: .leading, spacing: 1) {
                    Text(agent.name)
                        .font(Typography.font(size: 18, weight: .bold))
                        .foregroundStyle(Palette.ink)
                    Text([agent.statusLabel, agent.settings?.model].compactMap { $0 }.joined(separator: " · "))
                        .font(Typography.meta)
                        .foregroundStyle(Palette.inkSecondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
            }
            .padding(.horizontal, Metrics.screenPadding)
            .padding(.vertical, 10)

            Divider().overlay(Palette.hairline)

            HStack(spacing: 6) {
                Image(systemName: "clock").font(.system(size: 12, weight: .semibold))
                Text(model.threadTitle ?? thread?.displayTitle ?? "New thread")
                    .font(Typography.font(size: 14, weight: .semibold))
                    .lineLimit(1)
            }
            .foregroundStyle(Palette.accent)
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .background(Palette.accentWash, in: Capsule())
            .overlay(Capsule().stroke(Palette.accentWashStrong, lineWidth: 1))
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Metrics.screenPadding)
            .padding(.vertical, 10)

            Divider().overlay(Palette.hairline)
        }
        .background(Palette.surface)
    }

    /// Opens on the newest message, and follows the conversation as it grows.
    ///
    /// `defaultScrollAnchor(.bottom)` handles both halves: it positions at the
    /// end on first layout, and keeps the end in view as streamed text extends
    /// the content.
    private var transcript: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if model.hasEarlier {
                    Button {
                        Task { await model.loadEarlier(appState: appState) }
                    } label: {
                        Text(model.isLoadingEarlier ? "Loading…" : "Load earlier messages")
                            .font(Typography.font(size: 14, weight: .semibold))
                            .foregroundStyle(Palette.accent)
                            .frame(maxWidth: .infinity, minHeight: 36)
                    }
                    .buttonStyle(.plain)
                    .disabled(model.isLoadingEarlier)
                }
                if model.isLoading, model.turns.isEmpty {
                    ProgressView().frame(maxWidth: .infinity).padding(.top, 24)
                }
                ForEach(model.turns) { turn in
                    TurnView(
                        turn: turn,
                        liveText: model.liveText(for: turn),
                        isStopping: model.isStopping
                    )
                }
            }
            .padding(Metrics.screenPadding)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .defaultScrollAnchor(.bottom)
        // Dismiss the keyboard on a drag, so reading back through a long
        // conversation does not fight the composer for space.
        .scrollDismissesKeyboard(.interactively)
    }

    private var canSend: Bool {
        agent.unavailableReason == nil && !model.isSending && !model.hasRunningTurn
            && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var placeholder: String {
        if model.hasRunningTurn { return "Finishing the current response…" }
        return "How can murdr.ai help you?"
    }

    private var composer: some View {
        VStack(spacing: 6) {
            Divider().overlay(Palette.hairline)

            if let problem = model.errorMessage ?? agent.unavailableReason {
                Text(problem)
                    .font(Typography.font(size: 13))
                    .foregroundStyle(Palette.danger)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, Metrics.screenPadding)
                    .padding(.top, 4)
            }

            HStack(spacing: 10) {
                TextField(
                    "",
                    text: $draft,
                    prompt: Text(placeholder).foregroundStyle(Palette.inkTertiary),
                    axis: .vertical
                )
                .font(Typography.font(size: 17))
                .foregroundStyle(Palette.ink)
                .lineLimit(1...4)
                .disabled(agent.unavailableReason != nil)
                .accessibilityLabel("Message")
                .padding(.horizontal, 16)
                .padding(.vertical, 11)
                .background(Palette.canvasAlt, in: Capsule())
                .overlay(Capsule().stroke(Palette.hairlineStrong, lineWidth: 1))

                if model.hasRunningTurn {
                    stopButton
                } else {
                    sendButton
                }
            }
            .padding(.horizontal, Metrics.screenPadding)
            .padding(.top, 6)
            .padding(.bottom, 8)
        }
        .background(Palette.surface)
    }

    private var sendButton: some View {
        Button {
            let text = draft
            draft = ""
            Task {
                // A message the server refused goes back in the box.
                let sent = await model.send(text, appState: appState, agent: agent)
                if !sent, draft.isEmpty { draft = text }
            }
        } label: {
            Image(systemName: "arrow.up")
                .font(.system(size: 16, weight: .bold))
                .foregroundStyle(Palette.night)
                .frame(width: 42, height: 42)
                .background(canSend ? Palette.accent : Palette.hairlineStrong, in: Circle())
        }
        .buttonStyle(.plain)
        .disabled(!canSend)
        .accessibilityLabel("Send")
    }

    private var stopButton: some View {
        Button {
            Task { await model.stop(appState: appState) }
        } label: {
            Image(systemName: "stop.fill")
                .font(.system(size: 14, weight: .bold))
                .foregroundStyle(Palette.night)
                .frame(width: 42, height: 42)
                .background(model.isStopping ? Palette.hairlineStrong : Palette.inverseSurface, in: Circle())
        }
        .buttonStyle(.plain)
        .disabled(model.isStopping)
        .accessibilityLabel("Stop")
    }
}

// MARK: - Turns

private struct TurnView: View {
    let turn: Turn
    /// Text of a reply still being written, if any.
    let liveText: String?
    let isStopping: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let when = turn.prompt?.createdAt {
                Text(when.transcriptTimeLabel)
                    .font(Typography.meta)
                    .foregroundStyle(Palette.inkTertiary)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.bottom, 2)
            }
            if let prompt = turn.prompt {
                UserBubble(text: prompt.content)
            }
            ForEach(turn.visibleRows.filter { $0.resolvedKind != .scheduledTaskOutcome }) { message in
                MessageRow(message: message)
            }
            if let liveText, !liveText.isEmpty {
                AssistantBubble(text: liveText, isLive: true)
            }
            if turn.isRunning {
                RunningIndicator(label: isStopping ? "Stopping…" : turn.runningLabel)
            } else if !turn.activityRows.isEmpty {
                ActivityDisclosure(rows: turn.activityRows)
            }
            if turn.prompt?.status == "cancelled" {
                Text("Stopped")
                    .font(Typography.font(size: 12))
                    .foregroundStyle(Palette.inkTertiary)
            }
            ForEach(turn.visibleRows.filter { $0.resolvedKind == .scheduledTaskOutcome }) { message in
                MessageRow(message: message)
            }
        }
    }
}

private struct UserBubble: View {
    let text: String

    var body: some View {
        HStack {
            Spacer(minLength: 40)
            Text(text)
                .font(Typography.font(size: 17))
                .foregroundStyle(Palette.ink)
                .textSelection(.enabled)
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .background(Palette.accentWash, in: RoundedRectangle(cornerRadius: 18))
                .overlay(
                    RoundedRectangle(cornerRadius: 18)
                        .stroke(Palette.accent.opacity(0.4), lineWidth: 1)
                )
        }
    }
}

/// Assistant prose. A bubble rather than bare text, so a reply is visually
/// distinct from the activity and status lines around it.
private struct AssistantBubble: View {
    let text: String
    /// Still being written, so its text changes with every delta.
    var isLive = false

    var body: some View {
        HStack {
            MarkdownView(document: isLive ? MarkdownDocument(text) : MarkdownCache.document(for: text))
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .background(Palette.surface, in: RoundedRectangle(cornerRadius: 14))
                .overlay(
                    RoundedRectangle(cornerRadius: 14)
                        .stroke(Palette.hairline, lineWidth: 1)
                )
            Spacer(minLength: 40)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// "Working…" while a turn is in progress.
private struct RunningIndicator: View {
    let label: String

    var body: some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.small)
            Text(label)
                .font(Typography.font(size: 13))
                .foregroundStyle(Palette.inkSecondary)
        }
        .frame(minHeight: 28, alignment: .leading)
    }
}

/// "View activity · 4 actions", expanding to safe per-tool labels.
private struct ActivityDisclosure: View {
    let rows: [AgentMessage]
    @State private var isExpanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeInOut(duration: 0.15)) { isExpanded.toggle() }
            } label: {
                Text("\(isExpanded ? "Hide" : "View") activity · \(rows.count) \(rows.count == 1 ? "action" : "actions")")
                    .font(Typography.font(size: 12))
                    .foregroundStyle(Palette.inkTertiary)
                    .frame(minHeight: 32, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if isExpanded {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(rows) { row in
                        HStack(spacing: 6) {
                            Image(systemName: "checkmark.circle")
                                .font(.system(size: 11))
                                .foregroundStyle(Palette.inkTertiary)
                            Text(row.activityLabel)
                                .font(Typography.font(size: 12))
                                .foregroundStyle(Palette.inkSecondary)
                        }
                    }
                }
                .padding(.leading, 2)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The `kind` switch.
private struct MessageRow: View {
    let message: AgentMessage

    var body: some View {
        switch message.resolvedKind {
        case .assistantText:
            AssistantBubble(text: message.content)

        case .scheduledTaskOutcome:
            HStack(spacing: 6) {
                Image(systemName: "checkmark")
                    .font(.system(size: 12, weight: .bold))
                Text(message.content)
                    .font(Typography.font(size: 15, weight: .semibold))
            }
            .foregroundStyle(Palette.successInk)
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(Palette.successWash, in: Capsule())
            .overlay(Capsule().stroke(Palette.successInk.opacity(0.2), lineWidth: 1))

        case .toolUse, .stepStart, .result:
            // Internal machinery. Shown through ActivityDisclosure instead, so
            // nothing is rendered per row — and tool content, which can carry
            // commands and credentials, never reaches the screen.
            EmptyView()

        case .fileUpload:
            // Shown, not downloadable: fetching files is not in this version.
            HStack {
                Spacer(minLength: 40)
                Chip(text: message.fileLabel, systemImage: "doc")
            }

        case .error:
            Text(message.errorDetail ?? message.content)
                .font(Typography.meta)
                .foregroundStyle(Palette.danger)
                .fixedSize(horizontal: false, vertical: true)

        case .userPrompt:
            UserBubble(text: message.content)

        case .unknown:
            // The stream gains event types independently of this client; an
            // unrecognised one is dropped rather than printed as noise.
            EmptyView()
        }
    }
}

// MARK: - View model

@MainActor
@Observable
final class ChatViewModel {
    /// The server this thread lives on. Every request goes there, even one from
    /// a task still running after the app switched to another server.
    private let server: URL
    private var transcript = Transcript()
    /// Text of replies in progress, updated with every delta. The screen shows
    /// `shownLive`, a copy that follows at most ten times a second: each change
    /// parses the whole reply as Markdown again, and deltas come faster than
    /// that is worth doing.
    @ObservationIgnored private var live: [String: LiveText] = [:]
    @ObservationIgnored private var showLiveTask: Task<Void, Never>?
    private var shownLive: [String: String] = [:]

    private(set) var hasEarlier = false
    private(set) var isLoading = false
    private(set) var isLoadingEarlier = false
    private(set) var isSending = false
    private(set) var isStopping = false
    var errorMessage: String?

    /// The thread this conversation belongs to, once it has one.
    ///
    /// Nil for a conversation nobody has spoken in yet. The server assigns an
    /// id when the first message is posted, and `send` adopts it — which is
    /// also the moment streaming can begin.
    private(set) var threadId: String?
    private(set) var threadTitle: String?

    private var streamTask: Task<Void, Never>?
    private var pollTask: Task<Void, Never>?
    private var lastEventId: String?

    init(server: URL) {
        self.server = server
    }

    var turns: [Turn] { transcript.turns }
    var hasRunningTurn: Bool { transcript.hasRunningTurn }

    func liveText(for turn: Turn) -> String? {
        turn.isRunning ? shownLive[turn.id] : nil
    }

    // MARK: - Loading

    func load(appState: AppState, thread: AgentThread?) async {
        guard threadId == nil else {
            // Returning to a screen that already loaded.
            await catchUp(appState: appState)
            return
        }
        threadId = thread?.id
        threadTitle = thread.map(\.displayTitle)

        // A conversation that has not started has no history and no stream.
        guard let id = threadId else { return }
        isLoading = true
        defer { isLoading = false }
        do {
            let page = try await appState.auth.client(for: server).history(threadId: id)
            transcript.merge(page.messages)
            hasEarlier = page.hasMore
            resumeStream(appState: appState)
            pollWhileRunning(appState: appState)
        } catch {
            report(error)
        }
    }

    /// Fetches the page of turns before the oldest one on screen.
    func loadEarlier(appState: AppState) async {
        guard let id = threadId, let oldest = turns.first(where: { $0.prompt != nil }), !isLoadingEarlier else { return }
        isLoadingEarlier = true
        defer { isLoadingEarlier = false }
        do {
            let page = try await appState.auth.client(for: server).history(threadId: id, before: oldest.id)
            transcript.merge(page.messages)
            hasEarlier = page.hasMore
        } catch {
            report(error)
        }
    }

    // MARK: - Sending

    /// Sends a message, creating the thread if this is the first one.
    /// Returns false when nothing was sent.
    func send(_ text: String, appState: AppState, agent: Agent) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isSending else { return false }
        isSending = true
        errorMessage = nil
        defer { isSending = false }
        do {
            let stored = try await appState.auth.client(for: server).submit(
                message: trimmed, agentId: agent.id, threadId: threadId
            )
            transcript.merge([stored])
            // First message: adopt the thread the server just made, and start
            // streaming now that there is something to stream.
            if threadId == nil, let created = stored.threadId {
                threadId = created
                threadTitle = trimmed
            }
            resumeStream(appState: appState)
            pollWhileRunning(appState: appState)
            return true
        } catch {
            report(error)
            return false
        }
    }

    /// Stops the run in progress. The turn's rows report the outcome.
    func stop(appState: AppState) async {
        guard let id = threadId, !isStopping else { return }
        isStopping = true
        errorMessage = nil
        do {
            try await appState.auth.client(for: server).stopRun(threadId: id)
            await refreshRecent(appState: appState)
        } catch {
            report(error)
        }
        isStopping = false
    }

    // MARK: - Streaming

    /// Connects the stream, and keeps it connected: a dropped connection is
    /// retried with a growing pause, resuming from the last row seen.
    func resumeStream(appState: AppState) {
        guard let id = threadId, streamTask == nil else { return }
        streamTask = Task { [weak self] in
            var pause = Duration.seconds(1)
            while !Task.isCancelled {
                guard let self else { return }
                let stream = AgentMessageStream(
                    client: appState.auth.client(for: self.server),
                    threadId: id,
                    lastEventId: self.lastEventId,
                    since: self.transcript.resumeDate
                )
                var isDone = false
                do {
                    for try await event in stream.events() {
                        self.handle(event)
                        pause = .seconds(1)
                    }
                } catch APIError.unauthorized, APIError.notAuthenticated, APIError.forbidden {
                    // Not something a retry fixes; `AuthStore` handles 401.
                    isDone = true
                } catch {
                    // A dropped connection. Fall through to the retry.
                }
                // Carry the cursor forward so the next connection picks up
                // where this one stopped.
                self.lastEventId = stream.lastEventId ?? self.lastEventId
                if isDone { return }

                try? await Task.sleep(for: pause)
                pause = min(pause * 2, .seconds(15))
                if !Task.isCancelled {
                    // Rows are only streamed once; catch up on any status
                    // changes that happened while disconnected.
                    await self.refreshRecent(appState: appState)
                }
            }
        }
    }

    /// Picks up again after the app was in the background. `suspendStream`
    /// also stopped the poll, and the stream alone never reports a prompt's
    /// move to `completed`; without a fresh read a turn that finished while
    /// away keeps its running indicator, with its answer already on screen.
    func resume(appState: AppState) {
        Task { await catchUp(appState: appState) }
    }

    /// Reconnects the stream and re-reads the newest turns, which restarts
    /// the poll if one is still running.
    private func catchUp(appState: AppState) async {
        resumeStream(appState: appState)
        await refreshRecent(appState: appState)
    }

    func suspendStream() {
        streamTask?.cancel()
        streamTask = nil
        pollTask?.cancel()
        pollTask = nil
    }

    private func handle(_ event: StreamEvent) {
        switch event {
        case .row(let message):
            if let rowThread = message.threadId, rowThread != threadId { return }
            transcript.merge([message])
            settleLiveText(for: message)
        case .delta(let delta):
            // Text for a turn that is not loaded is dropped: its row will come.
            guard transcript.hasTurn(delta.parentUserMessageId) else { return }
            live[delta.parentUserMessageId] = (live[delta.parentUserMessageId] ?? LiveText()).applying(delta)
            showLiveSoon()
        }
    }

    private func showLiveSoon() {
        guard showLiveTask == nil else { return }
        showLiveTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(100))
            guard !Task.isCancelled else { return }
            self?.showLiveNow()
        }
    }

    private func showLiveNow() {
        showLiveTask?.cancel()
        showLiveTask = nil
        let text = live.mapValues(\.text)
        if text != shownLive { shownLive = text }
    }

    /// Drops a turn's live text once the stored row carrying the same text
    /// arrives, or the turn ends.
    private func settleLiveText(for message: AgentMessage) {
        let kind = message.resolvedKind
        if let parent = message.parentUserMessageId, kind == .assistantText || kind == .error {
            live[parent] = live[parent]?.settled()
        } else if message.parentUserMessageId == nil, !message.isInProgress {
            live[message.id] = nil
        } else {
            return
        }
        // At once, so the stored text and its live copy never show together.
        showLiveNow()
    }

    // MARK: - Keeping a running turn current

    /// The stream sends each row once, when it is created. A prompt row's move
    /// from `running` to `completed` is an update, so while a turn is running
    /// the newest turns are re-read every few seconds — the same reason the
    /// web client polls alongside its stream.
    private func pollWhileRunning(appState: AppState) {
        guard pollTask == nil, hasRunningTurn else { return }
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(3))
                guard let self, !Task.isCancelled else { return }
                await self.refreshRecent(appState: appState)
                if !self.hasRunningTurn {
                    self.pollTask = nil
                    return
                }
            }
        }
    }

    private func refreshRecent(appState: AppState) async {
        guard let id = threadId else { return }
        guard let page = try? await appState.auth.client(for: server).history(threadId: id, turns: 3) else { return }
        transcript.merge(page.messages)
        for message in page.messages { settleLiveText(for: message) }
        pollWhileRunning(appState: appState)
    }

    private func report(_ error: Error) {
        if error is CancellationError { return }
        if case APIError.transport(let underlying) = error, (underlying as? URLError)?.code == .cancelled { return }
        errorMessage = error.localizedDescription
    }
}
