import SwiftUI
import Observation

/// Agents home.
///
/// One agent is featured — its credits, its threads, and a way to start a new
/// one — and the rest of the fleet is a list below it.
///
/// Tapping the featured agent opens its most recent conversation, which is the
/// thing you almost always want from here.
struct AgentsHomeView: View {
    @Environment(AppState.self) private var appState
    @State private var model: AgentsHomeViewModel
    private let server: URL

    init(server: URL) {
        self.server = server
        _model = State(initialValue: AgentsHomeViewModel(server: server))
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    header
                    if let error = model.loadError {
                        errorBanner(error)
                    }
                    if let agent = model.agent {
                        agentCard(agent)
                    } else if model.hasLoaded, model.loadError == nil {
                        emptyState
                    }
                    if !model.otherAgents.isEmpty {
                        otherAgentsSection
                    }
                }
                .padding(Metrics.screenPadding)
            }
            .background(Palette.canvas)
            .toolbar(.hidden, for: .navigationBar)
            .refreshable { await model.load(appState: appState) }
            // Re-runs when the Mine / Everyone filter changes.
            .task(id: model.scope) { await model.load(appState: appState) }
            // Coming back from a conversation: its thread may be new or
            // retitled, so the list is refreshed.
            .onChange(of: model.chatTarget) { _, target in
                if target == nil { Task { await model.load(appState: appState) } }
            }
            // Value-driven rather than a NavigationLink: opening an agent has
            // to fetch its threads first, which a link cannot await.
            //
            // The target carries its own agent. Reading the featured one here
            // would open every conversation under that identity, so tapping a
            // row in the fleet showed the wrong agent's name and model above
            // the right agent's messages.
            .navigationDestination(item: $model.chatTarget) { target in
                ChatView(server: server, agent: target.agent, thread: target.thread)
            }
        }
    }

    private var header: some View {
        HStack(spacing: 10) {
            Image("MurdrMark")
                .resizable()
                .scaledToFit()
                .frame(width: 30, height: 30)
                .clipShape(RoundedRectangle(cornerRadius: 7))
            VStack(alignment: .leading, spacing: 0) {
                Text("Agents")
                    .font(Typography.font(size: 28, weight: .bold))
                    .foregroundStyle(Palette.ink)
                // Which server this is, once there is more than one.
                if appState.auth.servers.count > 1, let saved = appState.auth.saved(server) {
                    Text(saved.title)
                        .font(Typography.meta)
                        .foregroundStyle(Palette.inkSecondary)
                        .lineLimit(1)
                }
            }
            Spacer()
            if appState.auth.user?.isAgentAdmin == true {
                ownerFilter
            }
        }
    }

    private func errorBanner(_ text: String) -> some View {
        Text(text)
            .font(Typography.meta)
            .foregroundStyle(Palette.danger)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(12)
            .background(Palette.dangerWash, in: RoundedRectangle(cornerRadius: Metrics.cardRadius))
            .overlay(
                RoundedRectangle(cornerRadius: Metrics.cardRadius)
                    .stroke(Palette.dangerBorder, lineWidth: 1)
            )
    }

    private var emptyState: some View {
        Card {
            VStack(alignment: .leading, spacing: 6) {
                Text("No agents yet")
                    .font(Typography.cardTitle)
                    .foregroundStyle(Palette.ink)
                Text("Create one in the web app and it will show up here.")
                    .font(Typography.meta)
                    .foregroundStyle(Palette.inkSecondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// Mine / Everyone. Only agent admins can see other people's agents, so
    /// only they are shown the choice.
    private var ownerFilter: some View {
        Menu {
            Picker("Owner", selection: $model.scope) {
                ForEach(AgentScope.allCases, id: \.self) { scope in
                    Text(scope.title).tag(scope)
                }
            }
        } label: {
            HStack(spacing: 6) {
                Text(model.scope.title)
                    .font(Typography.font(size: 15, weight: .semibold))
                Image(systemName: "chevron.down")
                    .font(.system(size: 11, weight: .semibold))
            }
            .foregroundStyle(Palette.ink)
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(Palette.surface, in: Capsule())
            .overlay(Capsule().stroke(Palette.hairlineStrong, lineWidth: 1))
            .contentShape(Capsule())
        }
    }

    /// Agent, credits, threads and "New thread" are one card divided
    /// internally — not three stacked cards.
    private func agentCard(_ agent: Agent) -> some View {
        VStack(spacing: 0) {
            Button {
                model.openMostRecentThread()
            } label: {
                VStack(alignment: .leading, spacing: 12) {
                    HStack(spacing: 12) {
                        AgentAvatar(initials: agent.initials, status: agent.status, colorSeed: agent.name)
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(agent.name)
                                    .font(Typography.font(size: 19, weight: .bold))
                                    .foregroundStyle(Palette.ink)
                                StatusPill(text: agent.statusLabel, tone: agent.pillTone)
                            }
                            Text(agent.subtitle)
                                .font(Typography.meta)
                                .foregroundStyle(Palette.inkSecondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 4)
                        Image(systemName: "chevron.right")
                            .font(.system(size: 13, weight: .semibold))
                            .foregroundStyle(Palette.hairlineStrong)
                    }
                    if let usage = agent.dailyUsage {
                        creditsBar(usage)
                    }
                }
                .padding(14)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            Divider().overlay(Palette.hairline)
            threadsSection
        }
        .background(Palette.surface, in: RoundedRectangle(cornerRadius: Metrics.cardRadius))
        .overlay(
            RoundedRectangle(cornerRadius: Metrics.cardRadius)
                .stroke(Palette.hairline, lineWidth: 1)
        )
    }

    private func creditsBar(_ usage: AgentDailyUsage) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("Credits used today")
                    .font(Typography.meta)
                    .foregroundStyle(Palette.inkSecondary)
                Spacer()
                Text(usage.label)
                    .font(Typography.font(size: 13, weight: .semibold))
                    .foregroundStyle(Palette.ink)
            }
            GeometryReader { geo in
                ZStack(alignment: .leading) {
                    Capsule().fill(Palette.hairline)
                    // A dot rather than an invisible sliver at 0%, so the bar
                    // still reads as a track with a position on it.
                    Capsule()
                        .fill(Palette.teal)
                        .frame(width: max(6, geo.size.width * usage.fraction))
                }
            }
            .frame(height: 6)
        }
    }

    private var threadsSection: some View {
        VStack(alignment: .leading, spacing: 0) {
            SectionLabel(text: "Threads")
                .padding(.horizontal, 14)
                .padding(.top, 12)
                .padding(.bottom, 4)

            ForEach(model.threads) { thread in
                Button { model.openThread(thread) } label: { threadRow(thread) }
                    .buttonStyle(.plain)
                Divider().overlay(Palette.hairline)
            }

            Button {
                model.startNewThread()
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "plus").font(.system(size: 14, weight: .semibold))
                    Text("New thread").font(Typography.font(size: 15, weight: .semibold))
                    Spacer()
                }
                .foregroundStyle(Palette.accent)
                .padding(.horizontal, 14)
                .padding(.vertical, 14)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
    }

    private func threadRow(_ thread: AgentThread) -> some View {
        HStack(spacing: 12) {
            Image(systemName: "clock")
                .font(.system(size: 15))
                .foregroundStyle(Palette.accent)
                .frame(width: 34, height: 34)
                .background(Palette.accentWash, in: RoundedRectangle(cornerRadius: 9))

            Text(thread.displayTitle)
                .font(Typography.font(size: 16, weight: .semibold))
                .foregroundStyle(Palette.ink)
                .lineLimit(1)
            Spacer(minLength: 8)
            Text(model.threadTime(thread))
                .font(Typography.meta)
                .foregroundStyle(Palette.inkTertiary)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .contentShape(Rectangle())
    }

    /// The rest of the fleet. The errored count sits in the header rather than
    /// in a tile of its own: it is only worth saying when it is not zero, and
    /// it belongs next to the rows it refers to.
    private var otherAgentsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                SectionLabel(text: "Other agents")
                Spacer()
                if model.erroredCount > 0 {
                    Text("\(model.erroredCount) errored")
                        .font(Typography.font(size: 15, weight: .semibold))
                        .foregroundStyle(Palette.danger)
                }
            }

            VStack(spacing: 0) {
                ForEach(Array(model.otherAgents.enumerated()), id: \.element.id) { index, agent in
                    Button {
                        Task { await model.openAgent(agent, appState: appState) }
                    } label: {
                        otherAgentRow(agent)
                    }
                    .buttonStyle(.plain)

                    if index < model.otherAgents.count - 1 {
                        Divider().overlay(Palette.hairline)
                    }
                }
            }
            .background(Palette.surface, in: RoundedRectangle(cornerRadius: Metrics.cardRadius))
            .overlay(
                RoundedRectangle(cornerRadius: Metrics.cardRadius)
                    .stroke(Palette.hairline, lineWidth: 1)
            )
        }
    }

    private func otherAgentRow(_ agent: Agent) -> some View {
        HStack(spacing: 12) {
            AgentAvatar(
                initials: agent.initials, size: 40,
                status: agent.status, colorSeed: agent.name
            )

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(agent.name)
                        .font(Typography.font(size: 17, weight: .bold))
                        .foregroundStyle(Palette.ink)
                        .lineLimit(1)
                    StatusPill(text: agent.statusLabel, tone: agent.pillTone)
                }
                Text(agent.summary)
                    .font(Typography.meta)
                    // An errored agent's line carries the colour that marks it
                    // as needing attention.
                    .foregroundStyle(agent.isErrored ? Palette.danger : Palette.inkSecondary)
                    .lineLimit(1)
            }

            Spacer(minLength: 8)

            // Opening fetches this agent's threads, so the row says it is
            // working rather than appearing to ignore the tap.
            if model.isOpening, model.openingAgentId == agent.id {
                ProgressView().controlSize(.small)
            } else {
                Text(agent.lastActiveLabel)
                    .font(Typography.meta)
                    .foregroundStyle(Palette.inkTertiary)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .contentShape(Rectangle())
    }
}

@MainActor
@Observable
final class AgentsHomeViewModel {
    /// The server these agents live on, whichever one is active.
    let server: URL

    var agent: Agent?
    var threads: [AgentThread] = []
    var erroredCount = 0
    var loadError: String?
    /// False until the first load finishes, so "No agents yet" is not shown
    /// while the list is still on its way.
    var hasLoaded = false

    /// Non-nil drives navigation into `ChatView`.
    var chatTarget: ChatTarget?
    /// Guards against a second tap while an agent's threads are being fetched,
    /// and tells the row which one to show as busy.
    var isOpening = false
    var openingAgentId: String?

    /// `ListOpenHandsThreads` already orders by `updated_at DESC`; sorting
    /// here makes the intent explicit at the call site.
    var mostRecentThread: AgentThread? {
        Self.mostRecent(of: threads)
    }

    /// The whole fleet, in the order the server returned it.
    var agents: [Agent] = []

    /// Which agents to ask for. Only agent admins get a different answer; the
    /// server forces everyone else to their own.
    var scope: AgentScope = .mine

    /// Everything except the featured agent.
    var otherAgents: [Agent] {
        Array(agents.dropFirst())
    }

    init(server: URL) {
        self.server = server
    }

    func load(appState: AppState) async {
        defer { hasLoaded = true }
        do {
            // Narrowing to one owner only means something for an agent admin;
            // the server gives everyone else their own agents regardless.
            var ownerId: String?
            if scope == .mine, let user = appState.auth.saved(server)?.user, user.isAgentAdmin {
                ownerId = user.id
            }
            let fetched = try await appState.auth.client(for: server).agents(ownedBy: ownerId)
            agents = fetched
            agent = fetched.first
            erroredCount = fetched.dropFirst().filter(\.isErrored).count
            if let id = agent?.id {
                threads = try await appState.auth.client(for: server).threads(agentId: id)
            } else {
                threads = []
            }
            loadError = nil
        } catch is CancellationError {
            // The screen went away or the filter changed mid-load.
        } catch APIError.transport(let underlying) where (underlying as? URLError)?.code == .cancelled {
            // Same, reported by URLSession.
        } catch {
            loadError = error.localizedDescription
        }
    }

    /// Opens the featured agent's latest conversation, or an unstarted one if
    /// it has never been talked to — otherwise tapping a fresh agent would do
    /// nothing and look broken.
    func openMostRecentThread() {
        guard let agent else { return }
        chatTarget = ChatTarget(agent: agent, thread: mostRecentThread)
    }

    /// Opens one of the featured agent's threads.
    func openThread(_ thread: AgentThread) {
        guard let agent else { return }
        chatTarget = ChatTarget(agent: agent, thread: thread)
    }

    /// Opens another agent's latest conversation.
    ///
    /// Its threads are not on screen, so they are fetched first — the home
    /// screen only ever loads threads for the featured agent, and opening the
    /// wrong conversation is worse than a moment's wait. An agent that has
    /// never been talked to opens an unstarted one, which persists nothing
    /// until a message is sent.
    func openAgent(_ selected: Agent, appState: AppState) async {
        guard !isOpening else { return }
        isOpening = true
        openingAgentId = selected.id
        defer {
            isOpening = false
            openingAgentId = nil
        }

        do {
            let fetched = try await appState.auth.client(for: server).threads(agentId: selected.id)
            chatTarget = ChatTarget(agent: selected, thread: Self.mostRecent(of: fetched))
        } catch {
            loadError = error.localizedDescription
        }
    }

    static func mostRecent(of threads: [AgentThread]) -> AgentThread? {
        threads.max {
            ($0.updatedAt ?? $0.createdAt ?? .distantPast)
                < ($1.updatedAt ?? $1.createdAt ?? .distantPast)
        }
    }

    /// Opens an unstarted conversation.
    ///
    /// Nothing is created here. A thread with no messages is not worth
    /// persisting, and creating one on tap is what left untitled threads in
    /// the list whenever someone opened the agent and said nothing.
    func startNewThread() {
        guard let agent else { return }
        chatTarget = ChatTarget(agent: agent, thread: nil)
    }

    /// Right-aligned relative time.
    func threadTime(_ thread: AgentThread) -> String {
        (thread.updatedAt ?? thread.createdAt)?.relativeDescription ?? ""
    }
}

/// Which conversation to open, and whose.
///
/// The agent travels with the thread because the home screen can open a
/// conversation belonging to any agent in the fleet, not only the featured one.
struct ChatTarget: Identifiable, Hashable, Sendable {
    let agent: Agent
    let thread: AgentThread?

    /// An unstarted conversation has no thread id yet, so the agent identifies
    /// it — and re-tapping the same agent reuses the same destination rather
    /// than stacking another copy.
    var id: String { thread?.id ?? "new-\(agent.id)" }
}

enum AgentScope: String, CaseIterable, Hashable, Sendable {
    case mine, everyone

    var title: String {
        switch self {
        case .mine: "Mine"
        case .everyone: "Everyone"
        }
    }
}

extension Agent {
    /// The one line under an agent's name in the fleet list.
    ///
    /// Derived from the record the list response already carries rather than
    /// from each agent's threads — a subtitle is not worth one request per row.
    var summary: String {
        if isErrored { return "Failed to start" }
        if isStarting { return "Setting up" }
        for candidate in [roleDescription, roleName, settings?.model] {
            if let value = candidate?.trimmingCharacters(in: .whitespaces), !value.isEmpty {
                return value
            }
        }
        return statusLabel
    }

    /// Right-aligned relative time. "Now" rather than "in 0 seconds", which is
    /// what a formatter says about a timestamp a second old.
    var lastActiveLabel: String {
        guard let when = updatedAt ?? createdAt else { return "" }
        if Date.now.timeIntervalSince(when) < 60 { return "Now" }
        return when.relativeDescription
    }

    /// Mirrors `badgeClass` in `models.js`: running green, starting and
    /// deleting amber, errored and terminated red, everything else neutral.
    var pillTone: StatusPill.Tone {
        switch state {
        case .running: .success
        case .starting, .deleting: .warning
        case .errored, .terminated: .danger
        default: .neutral
        }
    }
}

extension Agent {
    /// "gpt-5.6-terra · Owner: Christian Bolus"
    var subtitle: String {
        [settings?.model, ownerName.map { "Owner: \($0)" }]
            .compactMap { $0 }
            .joined(separator: " · ")
    }
}
