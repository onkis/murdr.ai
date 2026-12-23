import { describe, it, expect, beforeEach, afterEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import { reactive } from "vue"
import AgentPage, {
	ACTIVITY_DELAY_MS,
	AGENT_NAME_SAVE_DEBOUNCE_MS,
	activityLabelForTurn,
	applyLiveDelta,
	buildConversationItems,
	completedActivityLabel,
	groupMessagesIntoTurns,
	messageTimeLabel,
	messageTimeTitle,
	normalizeAgentTab,
	SUGGESTED_PROMPTS,
	PROMPT_TYPE_INTERVAL_MS
} from "./AgentPage.vue"
import { FILE_PATH_RE, resolvePath, splitContentByPaths } from "./messageSegments.js"
import AgentThreadSidebar from "./AgentThreadSidebar.vue"
import AttachmentTextarea from "./AttachmentTextarea.vue"
import AgentMemoryTab from "./AgentMemoryTab.vue"
import AgentTerminalTab from "./AgentTerminalTab.vue"

// The real tab drives xterm and a WebSocket; it has its own tests.
vi.mock("./AgentTerminalTab.vue", () => ({
	default: {
		name: "AgentTerminalTab",
		props: { agentId: { type: String, required: true }, active: { type: Boolean, default: false } },
		template: "<div data-terminal-stub />"
	}
}))
import EditAgentModal from "./EditAgentModal.vue"
import NewAgentModal from "./NewAgentModal.vue"
import { STATUS, POLL_INTERVAL_MS, MESSAGE_POLL_INTERVAL_MS } from "./models.js"

function makeHttp () {
	return {
		get: vi.fn(),
		post: vi.fn().mockResolvedValue({ data: {} }),
		put: vi.fn().mockResolvedValue({ data: {} }),
		delete: vi.fn().mockResolvedValue({ data: {} })
	}
}

function makeThread (id, title, agentId = "agent-1") {
	return {
		id,
		agent_config_id: agentId,
		title,
		created_at: new Date().toISOString(),
		updated_at: new Date().toISOString()
	}
}

// Seed the typical mount sequence: GET agent, GET threads, then GET messages
// for whichever thread the page selects.
function seedLoad (http, agent, { threads = [], messagesByThread = {} } = {}) {
	http.get.mockImplementation((url) => {
		if (url === `/api/openhands/agents/${agent.id}`) {
			return Promise.resolve({ data: agent })
		}
		if (url === `/api/openhands/agents/${agent.id}/threads`) {
			return Promise.resolve({ data: threads })
		}
		if (url === `/api/openhands/agents/${agent.id}/memories`) {
			return Promise.resolve({ data: [] })
		}
		const m = url.match(/^\/api\/openhands\/thread\/([^/]+)\/messages$/)
		if (m) {
			return Promise.resolve({ data: messagesByThread[m[1]] || [] })
		}
		const h = url.match(/^\/api\/openhands\/thread\/([^/]+)\/messages\/history$/)
		if (h) {
			return Promise.resolve({ data: { messages: messagesByThread[h[1]] || [], has_more: false } })
		}
		return Promise.resolve({ data: {} })
	})
}

let activeWrappers = []

async function mountPage (http, agentId = "agent-1", query = {}, modalManager = null, routeOverride = null) {
	const wrapper = mount(AgentPage, {
		global: {
			mocks: {
				$http: http,
				$route: routeOverride || { params: { id: agentId }, query },
				$router: { push: vi.fn(), replace: vi.fn() }
			},
			provide: modalManager ? { modalManager } : {}
		}
	})
	activeWrappers.push(wrapper)
	await flushPromises()
	return wrapper
}

describe("AgentPage", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
		window.$confirm.mockClear()
		window.$confirm.mockResolvedValue(true)
	})

	afterEach(async () => {
		// Always unmount so beforeUnmount stops the pollers and stream;
		// otherwise intervals keep firing across tests.
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
		vi.useRealTimers()
	})

	it("fetches agent and threads on mount and selects the most recent thread", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		const msg = { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "hi", created_at: new Date().toISOString() }
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Make an agent"), makeThread("t-2", "Older thread")],
			messagesByThread: { "t-1": [msg] }
		})
		const wrapper = await mountPage(http)

		expect(http.get).toHaveBeenCalledWith("/api/openhands/agents/agent-1")
		expect(http.get).toHaveBeenCalledWith("/api/openhands/agents/agent-1/threads")
		expect(http.get).toHaveBeenCalledWith("/api/openhands/thread/t-1/messages/history")
		expect(wrapper.vm.agent).toEqual(agent)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")
		expect(wrapper.vm.messages).toContainEqual(msg)
		expect(wrapper.text()).toContain("Scout")
		expect(wrapper.text()).toContain("Make an agent")
		expect(wrapper.text()).toContain("Older thread")
	})

	it("renders an absolute URL in an assistant reply as a link that opens in a new tab", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		const url = "https://bot.example.com/agent#/agents/01d0ec24-694f-49a9-b25b-5bf94b80086a"
		const msg = {
			id: "m-1",
			agent_convo_thread_id: "t-1",
			role: "assistant",
			kind: "assistant_text",
			content: "Created your agent: " + url,
			created_at: new Date().toISOString()
		}
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Make an agent")],
			messagesByThread: { "t-1": [msg] }
		})
		const wrapper = await mountPage(http)

		const link = wrapper.find("a[target=_blank]")
		expect(link.exists()).toBe(true)
		expect(link.attributes("href")).toBe(url)
		expect(link.attributes("rel")).toBe("noopener noreferrer")
		expect(link.text()).toBe(url)
	})

	it("shows when each user and assistant message was added", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		const promptAt = "2026-09-21T12:00:00.000Z"
		const replyAt = "2026-09-21T12:01:00.000Z"
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Make an agent")],
			messagesByThread: {
				"t-1": [
					{ id: "prompt-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "Hi", status: "completed", created_at: promptAt },
					{ id: "answer-1", agent_convo_thread_id: "t-1", parent_user_message_id: "prompt-1", role: "assistant", kind: "assistant_text", content: "Hello", created_at: replyAt }
				]
			}
		})
		const wrapper = await mountPage(http)

		const times = wrapper.findAll("time.message-time")
		expect(times.map(t => t.attributes("datetime"))).toEqual([promptAt, replyAt])
		expect(times[0].text()).toBe(messageTimeLabel(promptAt))
		expect(times[0].attributes("title")).toBe(messageTimeTitle(promptAt))
	})

	it("renders an application-owned scheduled task outcome", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		const messages = [
			{
				id: "prompt-1",
				agent_convo_thread_id: "t-1",
				role: "user",
				kind: "user_prompt",
				content: "Research accounts",
				status: "completed",
				created_at: "2026-09-21T12:00:00.000Z"
			},
			{
				id: "outcome-1",
				agent_convo_thread_id: "t-1",
				parent_user_message_id: "prompt-1",
				role: "assistant",
				kind: "scheduled_task_outcome",
				content: "Scheduled task finished successfully.",
				status: "completed",
				payload: JSON.stringify({ status: "completed" }),
				created_at: "2026-09-21T12:01:00.000Z"
			}
		]
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Scheduled: Daily scan")],
			messagesByThread: { "t-1": messages }
		})
		const wrapper = await mountPage(http)

		const outcome = wrapper.get(".scheduled-task-outcome")
		expect(outcome.text()).toContain("Scheduled task finished successfully.")
		expect(outcome.classes()).toContain("text-murdr-teal-ink")
		expect(outcome.attributes("role")).toBe("status")
		expect(wrapper.vm.outcomeClass({ payload: { status: "needs_input" } })).toContain("text-murdr-amber-ink")
	})

	it("loads every agent and its threads into the disclosure sidebar", async () => {
		const http = makeHttp()
		const agents = [
			{ id: "agent-1", name: "Stanley", status: STATUS.RUNNING, settings: { model: "openai/gpt-5.6-terra" } },
			{ id: "agent-2", name: "Harper", status: STATUS.DEACTIVATED, settings: { model: "anthropic/claude-sonnet-5" } }
		]
		const threadsByAgent = {
			"agent-1": [makeThread("t-1", "Pipeline review", "agent-1")],
			"agent-2": [makeThread("t-2", "Renewal outreach", "agent-2")]
		}
		http.get.mockImplementation((url) => {
			if (url === "/api/openhands/agents") { return Promise.resolve({ data: agents }) }
			const detail = agents.find(agent => url === `/api/openhands/agents/${agent.id}`)
			if (detail) { return Promise.resolve({ data: detail }) }
			const threadAgent = agents.find(agent => url === `/api/openhands/agents/${agent.id}/threads`)
			if (threadAgent) { return Promise.resolve({ data: threadsByAgent[threadAgent.id] }) }
			if (url === "/api/openhands/thread/t-1/messages") { return Promise.resolve({ data: [] }) }
			return Promise.resolve({ data: [] })
		})

		const wrapper = await mountPage(http)
		const sidebar = wrapper.getComponent(AgentThreadSidebar)

		expect(sidebar.text()).toContain("2 agent(s)")
		expect(sidebar.text()).toContain("Stanley")
		expect(sidebar.text()).toContain("Harper")
		expect(wrapper.vm.threadsByAgentId["agent-1"]).toHaveLength(1)
		expect(wrapper.vm.threadsByAgentId["agent-2"]).toHaveLength(1)
		expect(wrapper.vm.expandedAgentIds["agent-1"]).toBe(true)
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBeFalsy()

		sidebar.vm.$emit("toggle-agent", agents[1])
		await flushPromises()
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBe(true)
		expect(wrapper.vm.$router.push).toHaveBeenCalledWith({
			name: "Agent",
			params: { id: "agent-2" },
			query: { tab: "messages" }
		})

		const closeAllButton = sidebar.get("button[aria-label=\"Close all agents\"]")
		expect(closeAllButton.attributes("disabled")).toBeUndefined()
		expect(closeAllButton.get("svg").classes()).not.toContain("rotate-180")
		await closeAllButton.trigger("click")

		expect(wrapper.vm.expandedAgentIds).toEqual({})
		expect(sidebar.get("button[aria-label=\"Close all agents\"]").attributes("disabled")).toBeDefined()
		expect(sidebar.get("button[aria-label=\"Close all agents\"] svg").classes()).toContain("rotate-180")
		expect(wrapper.vm.agent?.id).toBe("agent-1")
	})

	it("places a newly created agent at the top of the sidebar", async () => {
		const http = makeHttp()
		const existingAgent = { id: "agent-1", name: "Existing", status: STATUS.RUNNING, settings: {} }
		const createdAgent = { id: "agent-2", name: "Newest", status: STATUS.STARTING, settings: {} }
		seedLoad(http, existingAgent)
		const wrapper = await mountPage(http)

		wrapper.vm.agents = [existingAgent]
		await wrapper.vm.handleAgentCreated(createdAgent)

		expect(wrapper.vm.agents.map(agent => agent.id)).toEqual(["agent-2", "agent-1"])
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBe(true)
		expect(wrapper.vm.$router.push).toHaveBeenCalledWith({
			name: "Agent",
			params: { id: "agent-2" },
			query: { tab: "messages", thread: "new" }
		})
	})

	it("navigates to an inactive agent even when its disclosure is already expanded", async () => {
		const http = makeHttp()
		const agents = [
			{ id: "agent-1", name: "Stanley", status: STATUS.RUNNING, settings: {} },
			{ id: "agent-2", name: "Harper", status: STATUS.RUNNING, settings: {} }
		]
		http.get.mockImplementation((url) => {
			if (url === "/api/openhands/agents") { return Promise.resolve({ data: agents }) }
			const detail = agents.find(agent => url === `/api/openhands/agents/${agent.id}`)
			if (detail) { return Promise.resolve({ data: detail }) }
			if (url.endsWith("/threads")) { return Promise.resolve({ data: [] }) }
			return Promise.resolve({ data: {} })
		})
		const route = reactive({ params: { id: "agent-1" }, query: {} })
		const wrapper = await mountPage(http, "agent-1", {}, null, route)
		const sidebar = wrapper.getComponent(AgentThreadSidebar)
		wrapper.vm.$router.push.mockImplementation(({ params }) => {
			route.params.id = params.id
			return Promise.resolve()
		})

		sidebar.vm.$emit("toggle-agent", agents[1])
		await flushPromises()
		expect(wrapper.vm.agent?.id).toBe("agent-2")
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBe(true)

		sidebar.vm.$emit("toggle-agent", agents[0])
		await flushPromises()
		expect(wrapper.vm.agent?.id).toBe("agent-1")
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBe(true)

		sidebar.vm.$emit("toggle-agent", agents[1])
		await flushPromises()

		expect(wrapper.vm.$router.push).toHaveBeenLastCalledWith({
			name: "Agent",
			params: { id: "agent-2" },
			query: { tab: "messages" }
		})
		expect(wrapper.vm.agent?.id).toBe("agent-2")
		expect(wrapper.vm.expandedAgentIds["agent-2"]).toBe(true)
	})

	it("selects the first agent when entering through /agents", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Stanley", status: STATUS.RUNNING, settings: {} }
		http.get.mockImplementation((url) => {
			if (url === "/api/openhands/agents") { return Promise.resolve({ data: [agent] }) }
			if (url === "/api/openhands/agents/agent-1") { return Promise.resolve({ data: agent }) }
			if (url === "/api/openhands/agents/agent-1/threads") { return Promise.resolve({ data: [] }) }
			return Promise.resolve({ data: [] })
		})

		const wrapper = await mountPage(http, null)

		expect(wrapper.vm.$router.replace).toHaveBeenCalledWith({
			name: "Agent",
			params: { id: "agent-1" },
			query: {}
		})
		expect(wrapper.vm.agent?.id).toBe("agent-1")
	})

	it("canonicalizes /agents and selects the first agent when leaving an agent detail route", async () => {
		const http = makeHttp()
		const agents = [
			{ id: "agent-1", name: "Stanley", status: STATUS.RUNNING, settings: {} },
			{ id: "agent-2", name: "Harper", status: STATUS.RUNNING, settings: {} }
		]
		http.get.mockImplementation((url) => {
			if (url === "/api/openhands/agents") { return Promise.resolve({ data: agents }) }
			const detail = agents.find(agent => url === `/api/openhands/agents/${agent.id}`)
			if (detail) { return Promise.resolve({ data: detail }) }
			if (url.endsWith("/threads")) { return Promise.resolve({ data: [] }) }
			return Promise.resolve({ data: {} })
		})
		const route = reactive({ params: { id: "agent-2" }, query: {} })
		const wrapper = await mountPage(http, "agent-2", {}, null, route)
		expect(wrapper.vm.agent?.id).toBe("agent-2")
		wrapper.vm.$router.replace.mockClear()

		route.params.id = undefined
		await flushPromises()

		expect(wrapper.vm.$router.replace).toHaveBeenCalledWith({
			name: "Agent",
			params: { id: "agent-1" },
			query: {}
		})
		expect(wrapper.vm.agent?.id).toBe("agent-1")
		expect(wrapper.text()).toContain("Stanley")
	})

	it("opens agent create and edit actions from the unified page", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Stanley", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent)
		const modalManager = { showModal: vi.fn(), hideModal: vi.fn() }
		const wrapper = await mountPage(http, "agent-1", {}, modalManager)

		const newAgentButton = wrapper.findAll("button").find(button => button.text() === "New Agent")
		await newAgentButton.trigger("click")
		expect(modalManager.showModal.mock.calls[0][0]).toBe(NewAgentModal)

		const editAgentButton = wrapper.findAll("button").find(button => button.text() === "Edit Agent")
		await editAgentButton.trigger("click")
		expect(modalManager.showModal.mock.calls[1][0]).toBe(EditAgentModal)
	})

	it("lands in draft mode when the agent has no threads", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		expect(wrapper.vm.selectedThreadId).toBeNull()
		const threadMsgCalls = http.get.mock.calls.filter(
			c => /\/api\/openhands\/thread\/.+\/messages/.test(c[0])
		)
		expect(threadMsgCalls.length).toBe(0)
		expect(wrapper.text()).toContain("No threads yet")
	})

	it("uses the AgentCreate-style greeting and composer while retaining the thread sidebar", async () => {
		const previousCurrentUser = window.CurrentUser
		window.CurrentUser = { name: "Ada Lovelace" }
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Research Agent", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		window.CurrentUser = previousCurrentUser

		expect(wrapper.text()).toContain("Hi Ada!")
		expect(wrapper.text()).toContain("Agents")
		expect(wrapper.text()).toContain("New Thread")
		expect(wrapper.get("textarea").attributes("placeholder")).toBe("How can I help you today?")
		expect(wrapper.findAll(".suggested-prompt-card")).toHaveLength(3)
		for (const prompt of SUGGESTED_PROMPTS) {
			expect(wrapper.text()).toContain(prompt)
		}
		expect(wrapper.text()).not.toContain("Create List")
		expect(wrapper.text()).not.toContain("Generate Content")
	})

	it("types a suggested prompt into the composer one word at a time", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Research Agent", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		await wrapper.findAll(".suggested-prompt-card")[0].trigger("click")
		expect(wrapper.vm.input).toBe("")

		await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS)
		expect(wrapper.vm.input).toBe("Schedule ")

		await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * SUGGESTED_PROMPTS[0].split(" ").length)
		expect(wrapper.vm.input).toBe(SUGGESTED_PROMPTS[0])
		expect(wrapper.get("textarea").element.value).toBe(SUGGESTED_PROMPTS[0])
		expect(http.post).not.toHaveBeenCalled()
	})

	describe("suggested prompt animation", () => {
		async function startTyping (ticks = 1, seedOptions = {}) {
			vi.useFakeTimers()
			const http = makeHttp()
			const agent = { id: "agent-1", name: "Research Agent", status: STATUS.RUNNING, settings: {} }
			seedLoad(http, agent, seedOptions)
			const wrapper = await mountPage(http)
			await wrapper.findAll(".suggested-prompt-card")[0].trigger("click")
			await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * ticks)
			return { http, wrapper }
		}

		it("stops when the user edits the composer", async () => {
			const { wrapper } = await startTyping(2)
			expect(wrapper.vm.input).toBe("Schedule a ")

			await wrapper.get("textarea").setValue("my own text")
			await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * 10)

			expect(wrapper.vm.input).toBe("my own text")
			expect(vi.getTimerCount()).toBe(0)
		})

		it("submitting mid-animation sends the full suggestion and leaves nothing behind", async () => {
			const { http, wrapper } = await startTyping(2)
			wrapper.vm.$refs.inputBox = { focus: vi.fn(), clearAttachments: vi.fn(), getFiles: vi.fn(() => []) }
			http.post.mockResolvedValueOnce({ data: { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: SUGGESTED_PROMPTS[0], created_at: new Date().toISOString() } })

			await wrapper.vm.handleSubmit()
			await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * 10)

			expect(http.post).toHaveBeenCalledWith(
				"/api/openhands/agents/agent-1/messages",
				{ content: SUGGESTED_PROMPTS[0].trim(), thread_id: "" }
			)
			expect(wrapper.vm.input).toBe("")
			// Not getTimerCount(): a draft send starts message polling, which is a timer too
			expect(wrapper.vm.promptTypingTimer).toBeNull()
		})

		it("stops when the thread changes", async () => {
			const { wrapper } = await startTyping(1)
			expect(wrapper.vm.input).toBe("Schedule ")

			await wrapper.vm.selectThread("t-other")
			await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * 10)

			expect(wrapper.vm.input).toBe("Schedule ")
		})

		it("a newer click restarts the animation instead of mixing prompts", async () => {
			const { wrapper } = await startTyping(2)

			await wrapper.findAll(".suggested-prompt-card")[1].trigger("click")
			await vi.advanceTimersByTimeAsync(PROMPT_TYPE_INTERVAL_MS * SUGGESTED_PROMPTS[1].split(" ").length + PROMPT_TYPE_INTERVAL_MS)

			expect(wrapper.vm.input).toBe(SUGGESTED_PROMPTS[1])
		})

		it("clears the timer when the page unmounts", async () => {
			const { wrapper } = await startTyping(1)

			wrapper.unmount()

			expect(vi.getTimerCount()).toBe(0)
		})
	})

	it("debounces agent name changes from the Customize tab", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		wrapper.vm.activeTab = "customize"
		await flushPromises()

		const nameInput = wrapper.get("input[name=\"agent-name\"]")
		expect(nameInput.element.value).toBe("Scout")
		http.put.mockResolvedValueOnce({ data: { ...agent, name: "Outbound Scout" } })

		await nameInput.setValue("Outbound")
		await vi.advanceTimersByTimeAsync(AGENT_NAME_SAVE_DEBOUNCE_MS - 1)
		expect(http.put).not.toHaveBeenCalled()

		await nameInput.setValue("  Outbound Scout  ")
		await vi.advanceTimersByTimeAsync(AGENT_NAME_SAVE_DEBOUNCE_MS)
		await flushPromises()

		expect(http.put).toHaveBeenCalledTimes(1)
		expect(http.put).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1",
			{ name: "Outbound Scout" }
		)
		expect(wrapper.vm.agent.name).toBe("Outbound Scout")
		expect(wrapper.vm.agentName).toBe("Outbound Scout")
		expect(window.AlertManager.success).toHaveBeenCalledWith("Agent name updated")
		expect(wrapper.findAll("button").some((button) => button.text() === "Save Name")).toBe(false)
	})

	it("uses dark canvases and feather rounded cards across the secondary tabs", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		for (const tabId of ["CustomizeTab", "MemoryTab", "ScheduledTab", "UsageTab", "TerminalTab"]) {
			const tab = wrapper.get(`#${tabId}`)
			expect(tab.classes()).toContain("bg-murdr-canvas")
			const cards = tab.findAll(".agent-tab-card")
			expect(cards.length).toBeGreaterThan(0)
			for (const card of cards) {
				expect(card.classes()).toContain("bg-murdr-feather")
				expect(card.classes()).toContain("rounded-2xl")
			}
		}
	})

	it("shows the agent's working group read-only on the Customize tab", async () => {
		const http = makeHttp()
		const agent = {
			id: "agent-1",
			name: "Scout",
			status: STATUS.NOTFOUND,
			settings: {},
			role_name: "Researcher",
			working_group: { id: "g1", name: "Research Squad", member_role: "specialist", is_active: false }
		}
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		const card = wrapper.find("#WorkingGroupCard")
		expect(card.exists()).toBe(true)
		expect(card.text()).toContain("Research Squad")
		expect(card.text()).toContain("Specialist")
		expect(card.text()).toContain("Off")
		expect(card.text()).toContain("Researcher")
	})

	// PUT /agents/:id (and the agents list) serialize working_group as null —
	// only GET /agents/:id fills it — so merging them must not wipe the card.
	it("renders a delegation result as a card, not a user bubble", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Lead", status: STATUS.RUNNING, settings: {} }
		const thread = makeThread("thread-1", "Lead convo")
		seedLoad(http, agent, {
			threads: [thread],
			messagesByThread: {
				"thread-1": [{
					id: "r1",
					agent_convo_thread_id: "thread-1",
					kind: "user_prompt",
					role: "user",
					status: "completed",
					created_at: "2026-10-08T14:00:00Z",
					content: "[Delegation result] Scout Agent finished task abc. Result: 12 sources",
					source_metadata: {
						source: "delegation_result",
						status: "completed",
						specialist_agent_id: "spec-1",
						specialist_agent_name: "Scout Agent",
						specialist_thread_id: "thr-9"
					}
				}]
			}
		})
		const wrapper = await mountPage(http, "agent-1", { thread: "thread-1" })

		expect(wrapper.text()).toContain("Scout Agent finished a task")
		const bubbles = wrapper.findAll(".user-message-bubble").filter(b => b.text().includes("12 sources"))
		expect(bubbles).toHaveLength(0)
	})

	it("keeps the working group line after renaming the agent", async () => {
		const http = makeHttp()
		const agent = {
			id: "agent-1",
			name: "Scout",
			status: STATUS.NOTFOUND,
			settings: {},
			working_group: { id: "g1", name: "Research Squad", member_role: "lead", is_active: true }
		}
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		http.put.mockResolvedValue({ data: { ...agent, name: "Scout 2", working_group: null } })

		wrapper.vm.agentName = "Scout 2"
		await wrapper.vm.handleSaveAgentName()
		await flushPromises()

		expect(http.put).toHaveBeenCalled()
		expect(wrapper.find("#WorkingGroupCard").text()).toContain("Research Squad")
	})

	it("says when the agent is not in a working group", async () => {
		const http = makeHttp()
		seedLoad(http, { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {}, working_group: null })
		const wrapper = await mountPage(http)

		expect(wrapper.find("#WorkingGroupCard").text()).toContain("Not in a working group.")
	})

	it("styles the navigation tabs", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		const tabButtons = wrapper.findAll("button").filter(
			button => ["Messages", "Customize", "Memory", "Scheduled Tasks", "Usage", "Terminal"].includes(button.text())
		)

		expect(tabButtons).toHaveLength(6)
		expect(tabButtons[5].text()).toBe("Terminal")
		expect(wrapper.get(".agent-header-identity").text()).not.toContain("Back to Agents")
		expect(wrapper.get(".agent-header-identity").text()).toContain("Scout")
		expect(wrapper.get(".agent-header-tabs").findAll("button")).toHaveLength(6)
		for (const button of tabButtons) {
			expect(button.classes()).toContain("border-b-4")
			expect(button.classes()).toContain("text-base")
		}
		expect(tabButtons[0].classes()).toContain("text-murdr-lavender")
		expect(tabButtons[0].classes()).toContain("border-murdr-violet")
		expect(tabButtons[0].classes()).not.toContain("text-murdr-muted")
		expect(tabButtons[0].attributes("aria-selected")).toBe("true")
		expect(tabButtons[1].classes()).toContain("text-murdr-muted")
		expect(tabButtons[1].classes()).toContain("border-transparent")

		await tabButtons[1].trigger("click")
		expect(tabButtons[0].classes()).toContain("text-murdr-muted")
		expect(tabButtons[0].classes()).toContain("border-transparent")
		expect(tabButtons[0].attributes("aria-selected")).toBe("false")
		expect(tabButtons[1].classes()).toContain("text-murdr-lavender")
		expect(tabButtons[1].classes()).toContain("border-murdr-violet")
		expect(tabButtons[1].classes()).not.toContain("text-murdr-muted")
		expect(tabButtons[1].attributes("aria-selected")).toBe("true")
		expect(tabButtons.filter((button) => button.attributes("aria-selected") === "true")).toHaveLength(1)
	})

	it("restores the selected tab from the query and replaces it when tabs change", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "Scout", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http, "agent-1", { tab: "memory", source: "email" })

		expect(wrapper.vm.activeTab).toBe("memory")
		expect(wrapper.vm.memoryTabOpened).toBe(true)
		expect(wrapper.vm.$router.replace).not.toHaveBeenCalled()

		const usageTabButton = wrapper.findAll("button").find((button) => button.text() === "Usage")
		await usageTabButton.trigger("click")

		expect(wrapper.vm.$router.replace).toHaveBeenCalledWith({
			query: { tab: "usage", source: "email" }
		})
	})

	it("falls back to Messages for an unknown tab query", () => {
		expect(normalizeAgentTab("unknown")).toBe("messages")
		expect(normalizeAgentTab("demo")).toBe("messages")
	})

	it("switches threads: clears messages and fetches the new thread's rows", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const m1 = { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "one", created_at: new Date().toISOString() }
		const m2 = { id: "m-2", agent_convo_thread_id: "t-2", role: "user", kind: "user_prompt", content: "two", created_at: new Date().toISOString() }
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "First"), makeThread("t-2", "Second")],
			messagesByThread: { "t-1": [m1], "t-2": [m2] }
		})
		const wrapper = await mountPage(http)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")

		await wrapper.vm.selectThread("t-2")
		await flushPromises()
		expect(wrapper.vm.selectedThreadId).toBe("t-2")
		expect(wrapper.vm.messages).toEqual([m2])
	})

	it("handleNewThread enters draft mode and empties the pane", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const m1 = { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "one", created_at: new Date().toISOString() }
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "First")],
			messagesByThread: { "t-1": [m1] }
		})
		const wrapper = await mountPage(http)
		expect(wrapper.vm.messages.length).toBe(1)

		await wrapper.vm.handleNewThread()
		expect(wrapper.vm.selectedThreadId).toBeNull()
		expect(wrapper.vm.messages).toEqual([])
		// No server call creates the thread — draft is purely client-side.
		expect(http.post).not.toHaveBeenCalled()
	})

	it("starts messages polling against the thread endpoint and tears it down on unmount", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "First")] })
		const wrapper = await mountPage(http)

		expect(wrapper.vm.messagesPoll).not.toBeNull()
		await vi.advanceTimersByTimeAsync(MESSAGE_POLL_INTERVAL_MS)
		await flushPromises()
		const messagesCalls = http.get.mock.calls.filter(
			c => c[0] === "/api/openhands/thread/t-1/messages"
		)
		// The initial load goes to /messages/history; these are poll ticks.
		expect(messagesCalls.length).toBeGreaterThanOrEqual(1)

		wrapper.unmount()
		expect(wrapper.vm.messagesPoll).toBeNull()
	})

	it("keeps an active prompt in the polling window after more than 20 child rows", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const promptAt = new Date("2026-08-18T12:00:00.000Z")
		const prompt = {
			id: "prompt-1",
			agent_convo_thread_id: "t-1",
			role: "user",
			kind: "user_prompt",
			content: "Build a list",
			status: "running",
			created_at: promptAt.toISOString()
		}
		const children = Array.from({ length: 25 }, (_, i) => ({
			id: `child-${i}`,
			agent_convo_thread_id: "t-1",
			role: "assistant",
			kind: "tool_use",
			content: `step ${i}`,
			status: "completed",
			created_at: new Date(promptAt.getTime() + (i + 1) * 1000).toISOString()
		}))
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Build a list")],
			messagesByThread: { "t-1": [prompt, ...children] }
		})
		const wrapper = await mountPage(http)

		expect(wrapper.vm.isRunning).toBe(true)
		expect(wrapper.get("textarea[name=\"agent-prompt-textarea\"]").attributes("disabled")).toBeDefined()

		const completedPrompt = { ...prompt, status: "completed", completed_at: "2026-08-18T12:01:00.000Z" }
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Build a list")],
			messagesByThread: { "t-1": [completedPrompt] }
		})
		wrapper.vm.input = "Build another list"
		await wrapper.vm._fetchMessages(false)
		await flushPromises()

		const messageCall = http.get.mock.calls.filter(
			call => call[0] === "/api/openhands/thread/t-1/messages"
		).at(-1)
		expect(messageCall[1]).toEqual({
			params: { since: new Date(promptAt.getTime() - 1).toISOString() }
		})
		expect(wrapper.vm.messagesById["prompt-1"].status).toBe("completed")
		expect(wrapper.vm.isRunning).toBe(false)
		expect(wrapper.vm.canSubmit).toBe(true)
		expect(wrapper.get("textarea[name=\"agent-prompt-textarea\"]").attributes("disabled")).toBeUndefined()
	})

	it("does not poll messages while in draft mode", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		await mountPage(http)

		await vi.advanceTimersByTimeAsync(MESSAGE_POLL_INTERVAL_MS * 2)
		await flushPromises()
		const threadMsgCalls = http.get.mock.calls.filter(
			c => /\/api\/openhands\/thread\/.+\/messages/.test(c[0])
		)
		expect(threadMsgCalls.length).toBe(0)
	})

	it("starts status polling when agent is transitioning and stops when settled", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.STARTING, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		expect(wrapper.vm.statusPoll).not.toBeNull()

		seedLoad(http, { ...agent, status: STATUS.NOTFOUND })
		await vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS)
		await flushPromises()
		expect(wrapper.vm.statusPoll).toBeNull()
	})

	it("canSubmit is false unless agent is RUNNING and input has content", async () => {
		const http = makeHttp()
		seedLoad(http, { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} })
		const wrapper = await mountPage(http)

		wrapper.vm.input = "hi"
		expect(wrapper.vm.canSubmit).toBe(false)

		wrapper.vm.agent = { ...wrapper.vm.agent, status: STATUS.RUNNING }
		wrapper.vm.input = ""
		expect(wrapper.vm.canSubmit).toBe(false)

		wrapper.vm.input = "   "
		expect(wrapper.vm.canSubmit).toBe(false)

		wrapper.vm.input = "hello"
		expect(wrapper.vm.canSubmit).toBe(true)

		wrapper.vm.messages = [{ kind: "user_prompt", role: "user", status: "running" }]
		expect(wrapper.vm.canSubmit).toBe(false)
	})

	it("stops an active response from the composer", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const runningMessage = {
			id: "m-1",
			agent_convo_thread_id: "t-1",
			kind: "user_prompt",
			role: "user",
			status: "running",
			created_at: new Date().toISOString()
		}
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "First")],
			messagesByThread: { "t-1": [runningMessage] }
		})
		const wrapper = await mountPage(http)
		const composer = wrapper.findComponent(AttachmentTextarea)

		expect(composer.props("canDisplayStopButton")).toBe(true)
		composer.vm.$emit("stop")
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith("/api/openhands/thread/t-1/stop")
	})

	it("handleStop surfaces retry guidance when no process can be stopped", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "First")] })
		const wrapper = await mountPage(http)
		http.post.mockRejectedValueOnce({
			response: { status: 409, data: "Nothing to stop yet. Try again." }
		})

		await wrapper.vm.handleStop()

		expect(http.post).toHaveBeenCalledWith("/api/openhands/thread/t-1/stop")
		expect(window.AlertManager.error).toHaveBeenCalledWith("Nothing to stop yet. Try again.")
	})

	it("handleSubmit posts the trimmed input with the selected thread id", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "First")] })
		const wrapper = await mountPage(http)
		wrapper.vm.agent.status = STATUS.RUNNING
		wrapper.vm.$refs.inputBox = { focus: vi.fn(), clearAttachments: vi.fn() }

		const newMsg = { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "hello", created_at: new Date().toISOString() }
		http.post.mockResolvedValueOnce({ data: newMsg })

		wrapper.vm.input = "  hello  "
		await wrapper.vm.handleSubmit()
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/messages",
			{ content: "hello", thread_id: "t-1" }
		)
		expect(wrapper.vm.input).toBe("")
		expect(wrapper.vm.messages).toContainEqual(newMsg)
	})

	it("handleSubmit in draft mode adopts the server-created thread", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)
		wrapper.vm.agent.status = STATUS.RUNNING
		wrapper.vm.$refs.inputBox = { focus: vi.fn(), clearAttachments: vi.fn() }
		expect(wrapper.vm.selectedThreadId).toBeNull()

		const newMsg = { id: "m-1", agent_convo_thread_id: "t-9", role: "user", kind: "user_prompt", content: "research Acme", created_at: new Date().toISOString() }
		http.post.mockResolvedValueOnce({ data: newMsg })
		// After the send, the thread list includes the new thread.
		seedLoad(http, agent, {
			threads: [makeThread("t-9", "research Acme")],
			messagesByThread: { "t-9": [newMsg] }
		})

		wrapper.vm.input = "research Acme"
		await wrapper.vm.handleSubmit()
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/messages",
			{ content: "research Acme", thread_id: "" }
		)
		expect(wrapper.vm.selectedThreadId).toBe("t-9")
		expect(wrapper.vm.messages).toContainEqual(newMsg)
		expect(wrapper.vm.threads.map(t => t.id)).toContain("t-9")
	})

	it("handleSubmit surfaces the server error body on failure", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "First")] })
		const wrapper = await mountPage(http)
		wrapper.vm.agent.status = STATUS.RUNNING
		wrapper.vm.$refs.inputBox = { focus: vi.fn(), clearAttachments: vi.fn() }

		http.post.mockRejectedValueOnce({ response: { data: "Agent container is not running" } })
		wrapper.vm.input = "hello"
		await wrapper.vm.handleSubmit()
		await flushPromises()

		expect(window.AlertManager.error).toHaveBeenCalledWith("Agent container is not running")
	})

	it("handleSubmit is a no-op when canSubmit is false", async () => {
		const http = makeHttp()
		seedLoad(http, { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} })
		const wrapper = await mountPage(http)

		wrapper.vm.input = "blocked"
		const postCallsBefore = http.post.mock.calls.length
		await wrapper.vm.handleSubmit()
		expect(http.post.mock.calls.length).toBe(postCallsBefore)
	})

	it("handleClearHistory clears only the selected thread's messages", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const m1 = { id: "m-1", agent_convo_thread_id: "t-1", role: "user", kind: "user_prompt", content: "one", created_at: new Date().toISOString() }
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "First")],
			messagesByThread: { "t-1": [m1] }
		})
		const wrapper = await mountPage(http)

		await wrapper.vm.handleClearHistory()
		await flushPromises()

		expect(http.delete).toHaveBeenCalledWith("/api/openhands/thread/t-1/messages")
		expect(wrapper.vm.selectedThreadId).toBe("t-1")
	})

	it("handleDeleteThread removes the thread and selects the next most recent", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const t1 = makeThread("t-1", "First")
		const t2 = makeThread("t-2", "Second")
		seedLoad(http, agent, { threads: [t1, t2] })
		const wrapper = await mountPage(http)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")

		// After the delete, only t-2 remains server-side.
		seedLoad(http, agent, { threads: [t2] })
		await wrapper.vm.handleDeleteThread(t1)
		await flushPromises()

		expect(http.delete).toHaveBeenCalledWith("/api/openhands/thread/t-1")
		expect(wrapper.vm.selectedThreadId).toBe("t-2")
	})

	it("handleDeleteThread falls back to draft when the last thread is deleted", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const t1 = makeThread("t-1", "Only")
		seedLoad(http, agent, { threads: [t1] })
		const wrapper = await mountPage(http)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")

		seedLoad(http, agent, { threads: [] })
		await wrapper.vm.handleDeleteThread(t1)
		await flushPromises()

		expect(wrapper.vm.selectedThreadId).toBeNull()
		expect(wrapper.vm.messages).toEqual([])
	})

	it("handleDeleteThread leaves the selection alone when deleting another thread", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const t1 = makeThread("t-1", "First")
		const t2 = makeThread("t-2", "Second")
		seedLoad(http, agent, { threads: [t1, t2] })
		const wrapper = await mountPage(http)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")

		seedLoad(http, agent, { threads: [t1] })
		await wrapper.vm.handleDeleteThread(t2)
		await flushPromises()

		expect(http.delete).toHaveBeenCalledWith("/api/openhands/thread/t-2")
		expect(wrapper.vm.selectedThreadId).toBe("t-1")
	})

	it("_ingestMessageRow drops rows that belong to a different thread", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "First")] })
		const wrapper = await mountPage(http)
		expect(wrapper.vm.selectedThreadId).toBe("t-1")

		await wrapper.vm._ingestMessageRow({
			id: "m-x",
			agent_convo_thread_id: "t-2",
			role: "user",
			kind: "user_prompt",
			content: "stray",
			created_at: new Date().toISOString()
		})
		expect(wrapper.vm.messages).toEqual([])

		await wrapper.vm._ingestMessageRow({
			id: "m-y",
			agent_convo_thread_id: "t-1",
			role: "user",
			kind: "user_prompt",
			content: "mine",
			created_at: new Date().toISOString()
		})
		expect(wrapper.vm.messages.length).toBe(1)
	})

	it("renders blank thread titles as (untitled)", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent, { threads: [makeThread("t-1", "")] })
		const wrapper = await mountPage(http)
		expect(wrapper.text()).toContain("(untitled)")
	})

	it("mounts the memory tab lazily on first visit and keeps it mounted after", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		// Not mounted (and no memories fetch — the list GET syncs the sandbox
		// disk, which shouldn't happen as a page-load side effect).
		const memoryTabButton = wrapper.findAll("button").find((b) => b.text() === "Memory")
		expect(memoryTabButton).toBeTruthy()
		expect(wrapper.findComponent(AgentMemoryTab).exists()).toBe(false)
		expect(http.get).not.toHaveBeenCalledWith("/api/openhands/agents/agent-1/memories")

		await memoryTabButton.trigger("click")
		await flushPromises()
		expect(wrapper.vm.activeTab).toBe("memory")
		expect(wrapper.vm.memoryTabOpened).toBe(true)
		expect(wrapper.findComponent(AgentMemoryTab).exists()).toBe(true)
		expect(http.get).toHaveBeenCalledWith("/api/openhands/agents/agent-1/memories")

		// Switching away hides it but keeps it mounted so edits survive.
		wrapper.vm.activeTab = "messages"
		await flushPromises()
		expect(wrapper.vm.memoryTabOpened).toBe(true)
		expect(wrapper.findComponent(AgentMemoryTab).exists()).toBe(true)
	})

	it("mounts the terminal tab on first visit, keeps it mounted, and tells it when it is visible", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		// A shell must not start in the sandbox just because the page loaded.
		expect(wrapper.findComponent(AgentTerminalTab).exists()).toBe(false)
		expect(wrapper.get("#TerminalTab").classes()).toContain("hidden")

		const terminalTabButton = wrapper.findAll("button").find((b) => b.text() === "Terminal")
		await terminalTabButton.trigger("click")
		await flushPromises()
		expect(wrapper.vm.activeTab).toBe("terminal")
		expect(wrapper.get("#TerminalTab").classes()).not.toContain("hidden")
		const terminal = wrapper.findComponent(AgentTerminalTab)
		expect(terminal.exists()).toBe(true)
		expect(terminal.props()).toEqual({ agentId: "agent-1", active: true })

		// Switching away hides it but keeps it mounted, so the screen survives.
		wrapper.vm.activeTab = "messages"
		await flushPromises()
		expect(wrapper.get("#TerminalTab").classes()).toContain("hidden")
		expect(wrapper.findComponent(AgentTerminalTab).exists()).toBe(true)
		expect(wrapper.findComponent(AgentTerminalTab).props("active")).toBe(false)
	})

	it("opens the terminal tab from the query", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		seedLoad(http, agent)
		const wrapper = await mountPage(http, "agent-1", { tab: "terminal" })

		expect(wrapper.vm.activeTab).toBe("terminal")
		expect(wrapper.findComponent(AgentTerminalTab).exists()).toBe(true)
	})

	it("selects a scheduled task thread from the Scheduled Tasks tab", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.NOTFOUND, settings: {} }
		const scheduledMsg = { id: "m-9", agent_convo_thread_id: "t-9", role: "user", kind: "user_prompt", content: "scheduled prompt", created_at: new Date().toISOString() }
		seedLoad(http, agent)
		const wrapper = await mountPage(http)

		seedLoad(http, agent, {
			threads: [makeThread("t-9", "Scheduled: Monday scan")],
			messagesByThread: { "t-9": [scheduledMsg] }
		})
		wrapper.vm.activeTab = "scheduled"
		await wrapper.vm.handleScheduledTaskThread("t-9")
		await flushPromises()

		expect(wrapper.vm.activeTab).toBe("messages")
		expect(wrapper.vm.selectedThreadId).toBe("t-9")
		expect(wrapper.vm.messages).toContainEqual(scheduledMsg)
	})
})

describe("splitContentByPaths", () => {
	const LIST_URL = "https://bot.example.com/agent#/agents/01d0ec24-694f-49a9-b25b-5bf94b80086a"

	it("linkifies a bare absolute URL with a hash-router fragment", () => {
		const segs = splitContentByPaths("Created your agent: " + LIST_URL)
		expect(segs).toEqual([
			{ type: "text", value: "Created your agent: " },
			{ type: "url", value: LIST_URL, href: LIST_URL }
		])
	})

	it("strips trailing sentence punctuation from a URL", () => {
		const segs = splitContentByPaths("See " + LIST_URL + ".")
		expect(segs).toEqual([
			{ type: "text", value: "See " },
			{ type: "url", value: LIST_URL, href: LIST_URL },
			{ type: "text", value: "." }
		])
	})

	it("keeps a URL inside backticks and leaves the backticks as text", () => {
		const segs = splitContentByPaths("`" + LIST_URL + "`")
		expect(segs).toEqual([
			{ type: "text", value: "`" },
			{ type: "url", value: LIST_URL, href: LIST_URL },
			{ type: "text", value: "`" }
		])
	})

	it("links a URL and a file path in the same message", () => {
		const segs = splitContentByPaths("Saved uploads/out.csv and created " + LIST_URL)
		expect(segs).toEqual([
			{ type: "text", value: "Saved " },
			{ type: "path", value: "uploads/out.csv", resolved: "/home/workspace/uploads/out.csv" },
			{ type: "text", value: " and created " },
			{ type: "url", value: LIST_URL, href: LIST_URL }
		])
	})

	it("excludes an unbalanced closing parenthesis but keeps balanced ones", () => {
		expect(splitContentByPaths("(" + LIST_URL + ")")).toEqual([
			{ type: "text", value: "(" },
			{ type: "url", value: LIST_URL, href: LIST_URL },
			{ type: "text", value: ")" }
		])
		const balanced = "https://example.test/wiki/Foo_(bar)"
		expect(splitContentByPaths(balanced)).toEqual([
			{ type: "url", value: balanced, href: balanced }
		])
	})

	it("keeps query strings and fragments intact", () => {
		const url = "https://bot.example.com/agent#/agents/6f0d1c2e-0000-4000-8000-000000000001/configure?tab=advanced"
		expect(splitContentByPaths(url)).toEqual([{ type: "url", value: url, href: url }])
	})

	it("does not linkify a bare domain without a scheme", () => {
		const segs = splitContentByPaths("bot.example.com/agent#/agents/01d0ec24-694f-49a9-b25b-5bf94b80086a")
		expect(segs.every(s => s.type === "text")).toBe(true)
	})

	it("splits a simple path mention into text + path segments", () => {
		const segs = splitContentByPaths("see /workspace/foo.csv for details")
		expect(segs).toEqual([
			{ type: "text", value: "see " },
			{ type: "path", value: "/workspace/foo.csv", resolved: "/workspace/foo.csv" },
			{ type: "text", value: " for details" }
		])
	})

	it("matches multiple paths in one message", () => {
		const segs = splitContentByPaths("a /workspace/x.txt and /tmp/y.json")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["/workspace/x.txt", "/tmp/y.json"])
	})

	it("does not match a bare filename with no directory", () => {
		const segs = splitContentByPaths("foo.csv has data")
		expect(segs.every(s => s.type === "text")).toBe(true)
	})

	it("matches bare relative paths that end in a downloadable extension", () => {
		const segs = splitContentByPaths("wrote workspace/x.txt too")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([
			{ type: "path", value: "workspace/x.txt", resolved: "/home/workspace/workspace/x.txt" }
		])
	})

	it("matches rendered video files", () => {
		const segs = splitContentByPaths("rendered video/out.mp4 and /tmp/clip.webm")
		const paths = segs.filter(s => s.type === "path").map(s => s.resolved)
		expect(paths).toEqual(["/home/workspace/video/out.mp4", "/tmp/clip.webm"])
	})

	it("matches bare relative paths containing spaces", () => {
		const segs = splitContentByPaths("see uploads/NY Trimmed - founders.csv for the list")
		expect(segs).toEqual([
			{ type: "text", value: "see " },
			{
				type: "path",
				value: "uploads/NY Trimmed - founders.csv",
				resolved: "/home/workspace/uploads/NY Trimmed - founders.csv"
			},
			{ type: "text", value: " for the list" }
		])
	})

	it("matches a spaced relative path at end of sentence", () => {
		const segs = splitContentByPaths("I saved uploads/NY Trimmed - founders.csv.")
		const paths = segs.filter(s => s.type === "path").map(s => s.resolved)
		expect(paths).toEqual(["/home/workspace/uploads/NY Trimmed - founders.csv"])
	})

	it("matches relative extensions case-insensitively", () => {
		const segs = splitContentByPaths("see uploads/REPORT.CSV now")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["uploads/REPORT.CSV"])
	})

	it("does not match a relative path with an unknown extension", () => {
		const segs = splitContentByPaths("see uploads/archive.tar.bz2 now")
		expect(segs.every(s => s.type === "text")).toBe(true)
	})

	it("stops a spaced relative path at the first known extension", () => {
		const segs = splitContentByPaths("see uploads/a b.csv and uploads/c d.json")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["uploads/a b.csv", "uploads/c d.json"])
	})

	it("does not let a bare relative match swallow a preceding absolute path", () => {
		const segs = splitContentByPaths("/tmp/a.txt and uploads/b.csv")
		const paths = segs.filter(s => s.type === "path").map(s => s.resolved)
		expect(paths).toEqual(["/tmp/a.txt", "/home/workspace/uploads/b.csv"])
	})

	it("matches extensionless absolute paths", () => {
		const segs = splitContentByPaths("see /workspace/Dockerfile and /etc/hosts")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["/workspace/Dockerfile", "/etc/hosts"])
	})

	it("matches single-level absolute paths", () => {
		const segs = splitContentByPaths("look at /foo.csv")
		const paths = segs.filter(s => s.type === "path").map(s => s.resolved)
		expect(paths).toEqual(["/foo.csv"])
	})

	it("excludes surrounding parens from the matched path", () => {
		const segs = splitContentByPaths("(/workspace/foo.csv)")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["/workspace/foo.csv"])
	})

	it("strips a trailing sentence period from bare matches", () => {
		const segs = splitContentByPaths("I wrote /workspace/foo.csv.")
		expect(segs).toEqual([
			{ type: "text", value: "I wrote " },
			{ type: "path", value: "/workspace/foo.csv", resolved: "/workspace/foo.csv" },
			{ type: "text", value: "." }
		])
	})

	it("handles paths with multiple dots in the basename", () => {
		const segs = splitContentByPaths("see /workspace/data.tar.gz")
		const paths = segs.filter(s => s.type === "path").map(s => s.value)
		expect(paths).toEqual(["/workspace/data.tar.gz"])
	})

	it("resolves tilde paths to /root", () => {
		const segs = splitContentByPaths("see ~/data.json now")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "~/data.json", resolved: "/root/data.json" }])
	})

	it("matches bare ~ as a home reference", () => {
		const segs = splitContentByPaths("home is ~ today")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "~", resolved: "/root" }])
	})

	it("resolves ./ relative paths against the agent CWD (/home/workspace)", () => {
		const segs = splitContentByPaths("wrote ./out.csv ok")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "./out.csv", resolved: "/home/workspace/out.csv" }])
	})

	it("resolves ../ paths against the agent CWD", () => {
		const segs = splitContentByPaths("see ../foo.txt")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "../foo.txt", resolved: "/home/foo.txt" }])
	})

	it("matches backtick-delimited paths even with spaces", () => {
		const segs = splitContentByPaths("file is `/tmp/my file.csv` here")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "`/tmp/my file.csv`", resolved: "/tmp/my file.csv" }])
	})

	it("matches double-quoted paths with spaces", () => {
		const segs = splitContentByPaths("see \"/tmp/foo bar.csv\" output")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "\"/tmp/foo bar.csv\"", resolved: "/tmp/foo bar.csv" }])
	})

	it("matches single-quoted paths with spaces", () => {
		const segs = splitContentByPaths("see '/tmp/foo bar.csv' output")
		const paths = segs.filter(s => s.type === "path")
		expect(paths).toEqual([{ type: "path", value: "'/tmp/foo bar.csv'", resolved: "/tmp/foo bar.csv" }])
	})

	it("matches unicode characters in the path body", () => {
		const segs = splitContentByPaths("see /home/user/résumé.pdf for details")
		const paths = segs.filter(s => s.type === "path").map(s => s.resolved)
		expect(paths).toEqual(["/home/user/résumé.pdf"])
	})

	it("does not match a slash mid-word (users/foo)", () => {
		const segs = splitContentByPaths("the users/foo directory")
		expect(segs.every(s => s.type === "text")).toBe(true)
	})

	it("does not match tildes embedded mid-word", () => {
		const segs = splitContentByPaths("text~with~tilde here")
		expect(segs.every(s => s.type === "text")).toBe(true)
	})

	it("returns empty array for empty content", () => {
		expect(splitContentByPaths("")).toEqual([])
		expect(splitContentByPaths(null)).toEqual([])
	})

	it("FILE_PATH_RE export is a global regex (callers may reuse via .source)", () => {
		expect(FILE_PATH_RE.flags).toContain("g")
	})
})

describe("resolvePath", () => {
	it("passes absolute paths through unchanged", () => {
		expect(resolvePath("/tmp/foo.csv")).toBe("/tmp/foo.csv")
	})

	it("expands bare ~ to /root", () => {
		expect(resolvePath("~")).toBe("/root")
	})

	it("expands ~/path to /root/path", () => {
		expect(resolvePath("~/notes.txt")).toBe("/root/notes.txt")
	})

	it("resolves ./path against the /home/workspace CWD", () => {
		expect(resolvePath("./foo")).toBe("/home/workspace/foo")
	})

	it("resolves ../path against the /home/workspace CWD (collapses ..)", () => {
		expect(resolvePath("../foo")).toBe("/home/foo")
	})

	it("resolves a bare relative path against the CWD", () => {
		expect(resolvePath("uploads/NY Trimmed - founders.csv"))
			.toBe("/home/workspace/uploads/NY Trimmed - founders.csv")
	})

	it("normalizes embedded .. segments", () => {
		expect(resolvePath("/a/b/../c")).toBe("/a/c")
	})

	it("normalizes embedded . segments and double slashes", () => {
		expect(resolvePath("/a//./b")).toBe("/a/b")
	})

	it("collapses .. that would escape root", () => {
		expect(resolvePath("/../../foo")).toBe("/foo")
	})
})

describe("turn activity presentation", () => {
	function turnRows (status = "completed") {
		const base = {
			agent_convo_thread_id: "t-1",
			created_at: "2026-09-08T12:00:00.000Z"
		}
		return [
			{ ...base, id: "prompt-1", role: "user", kind: "user_prompt", content: "Do I have lists?", status },
			{ ...base, id: "step-1", role: "assistant", kind: "step_start", parent_user_message_id: "prompt-1" },
			{
				...base,
				id: "tool-1",
				role: "assistant",
				kind: "tool_use",
				parent_user_message_id: "prompt-1",
				content: "memory — /secret/path",
				payload: { tool: "memory", title: "/secret/path", input: { command: "print-secret" } }
			},
			{ ...base, id: "answer-1", role: "assistant", kind: "assistant_text", parent_user_message_id: "prompt-1", content: "You have 6 lists." },
			{ ...base, id: "result-1", role: "assistant", kind: "result", parent_user_message_id: "prompt-1" }
		]
	}

	it("groups child rows under their prompt without changing the source rows", () => {
		const rows = turnRows()
		const turns = groupMessagesIntoTurns(rows)

		expect(turns).toHaveLength(1)
		expect(turns[0].rows.map(row => row.id)).toEqual(rows.map(row => row.id))
		expect(turns[0].activityRows.map(row => row.id)).toEqual(["tool-1"])
		expect(rows[1]).not.toHaveProperty("_turn")
	})

	it("removes internal rows from the transcript and inserts one stable activity item", () => {
		const items = buildConversationItems(turnRows())

		expect(items.map(item => item.id)).toEqual([
			"prompt-1",
			"answer-1",
			"turn-activity-prompt-1"
		])
		expect(items.at(-1)._turn.activityRows).toHaveLength(1)
	})

	it("shows streaming text as a live bubble at the end of a running turn", () => {
		const rows = [
			{ id: "prompt-1", role: "user", kind: "user_prompt", status: "running", content: "hi" },
			{ id: "step-1", role: "assistant", kind: "step_start", parent_user_message_id: "prompt-1" }
		]

		const items = buildConversationItems(rows, { "prompt-1": "Hello, wor" })

		expect(items.map(item => item.id)).toEqual([
			"prompt-1",
			"live-text-prompt-1",
			"turn-activity-prompt-1"
		])
		expect(items[1]).toMatchObject({ kind: "assistant_text", content: "Hello, wor", _live: true })
	})

	it("shows no live bubble for a turn that finished or has no text yet", () => {
		const done = [{ id: "prompt-1", role: "user", kind: "user_prompt", status: "completed", content: "hi" }]
		expect(buildConversationItems(done, { "prompt-1": "stale" }).map(item => item.id)).toEqual(["prompt-1"])

		const running = [{ id: "prompt-2", role: "user", kind: "user_prompt", status: "running", content: "hi" }]
		expect(buildConversationItems(running, { "prompt-2": "" }).map(item => item.id)).toEqual([
			"prompt-2",
			"turn-activity-prompt-2"
		])
		expect(buildConversationItems(running).map(item => item.id)).toEqual([
			"prompt-2",
			"turn-activity-prompt-2"
		])
	})

	it("hides subagent completion prose while keeping its activity in the turn", () => {
		const rows = turnRows()
		rows.splice(3, 0, {
			id: "subagent-answer-1",
			role: "assistant",
			kind: "assistant_text",
			parent_user_message_id: "prompt-1",
			content: "Created Contactable People with 11 members.",
			payload: { subagent: true }
		})
		rows[2].payload.subagent = true

		const items = buildConversationItems(rows)

		expect(items.map(item => item.id)).toEqual([
			"prompt-1",
			"answer-1",
			"turn-activity-prompt-1"
		])
		expect(items.at(-1)._turn.activityRows.map(row => row.id)).toEqual(["tool-1"])
	})

	it("places the guaranteed scheduled outcome after collapsed activity", () => {
		const rows = turnRows()
		rows.push({
			...rows[0],
			id: "outcome-1",
			role: "assistant",
			kind: "scheduled_task_outcome",
			parent_user_message_id: "prompt-1",
			content: "Scheduled task finished successfully.",
			payload: { status: "completed" }
		})

		const items = buildConversationItems(rows)

		expect(items.map(item => item.id)).toEqual([
			"prompt-1",
			"answer-1",
			"turn-activity-prompt-1",
			"outcome-1"
		])
	})

	it("recognizes serialized subagent payloads from fetched history", () => {
		const rows = turnRows()
		rows[3] = {
			...rows[3],
			id: "subagent-answer-1",
			payload: JSON.stringify({ subagent: true })
		}
		rows.push({
			...rows[3],
			id: "answer-2",
			content: "Created Contactable People.",
			payload: JSON.stringify({ subagent: false })
		})

		expect(buildConversationItems(rows).map(item => item.id)).toEqual([
			"prompt-1",
			"answer-2",
			"turn-activity-prompt-1"
		])
	})

	it("keeps legacy text rows while dropping orphaned internal events", () => {
		const rows = [
			{ id: "legacy-user", role: "user", content: "Hello", status: "completed" },
			{ id: "legacy-answer", role: "assistant", content: "Hi" },
			{ id: "orphan-step", role: "assistant", kind: "step_start" }
		]

		expect(buildConversationItems(rows).map(item => item.id)).toEqual([
			"legacy-user",
			"legacy-answer"
		])
	})

	it("uses sanitized labels that never expose tool content or input", () => {
		const turn = groupMessagesIntoTurns(turnRows().slice(0, 3))[0]

		expect(activityLabelForTurn(turn)).toBe("Checking memory…")
		expect(completedActivityLabel(turn.activityRows[0])).toBe("Checked memory")
		expect(activityLabelForTurn(turn)).not.toContain("secret")
		expect(completedActivityLabel(turn.activityRows[0])).not.toContain("secret")
		expect(activityLabelForTurn(groupMessagesIntoTurns(turnRows())[0])).toBe("Checking memory…")
	})

	it("keeps errors in the visible transcript", () => {
		const rows = turnRows("errored")
		rows.push({
			id: "error-1",
			role: "error",
			kind: "error",
			parent_user_message_id: "prompt-1",
			content: "Something went wrong",
			payload: { subagent: true }
		})

		expect(buildConversationItems(rows).map(item => item.id)).toContain("error-1")
	})

	it("does not flash activity for a turn that finishes before the delay", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const rows = [turnRows("running")[0]]
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Lists")],
			messagesByThread: { "t-1": rows }
		})
		const wrapper = await mountPage(http)

		expect(wrapper.find("[role=status]").exists()).toBe(false)
		await wrapper.vm._ingestMessageRow({ ...rows[0], status: "completed" })
		await vi.advanceTimersByTimeAsync(ACTIVITY_DELAY_MS)
		await flushPromises()

		expect(wrapper.find("[role=status]").exists()).toBe(false)
	})

	it("shows a delayed generic fallback when no activity event has arrived", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const rows = [turnRows("running")[0]]
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Lists")],
			messagesByThread: { "t-1": rows }
		})
		const wrapper = await mountPage(http)

		await vi.advanceTimersByTimeAsync(ACTIVITY_DELAY_MS - 1)
		expect(wrapper.find("[role=status]").exists()).toBe(false)
		await vi.advanceTimersByTimeAsync(1)
		await flushPromises()
		expect(wrapper.findAll("[role=status]")).toHaveLength(1)
		expect(wrapper.get("[role=status]").text()).toContain("Working…")
	})

	it("shows one live action at a time and replaces it with the next action", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const rows = turnRows("running").slice(0, 3)
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Lists")],
			messagesByThread: { "t-1": rows }
		})
		const wrapper = await mountPage(http)

		expect(wrapper.findAll("[role=status]")).toHaveLength(1)
		expect(wrapper.get("[role=status]").text()).toContain("Checking memory…")
		await wrapper.vm._ingestMessageRow({
			id: "result-between-tools",
			agent_convo_thread_id: "t-1",
			role: "assistant",
			kind: "result",
			parent_user_message_id: "prompt-1",
			created_at: "2026-09-08T12:00:00.500Z"
		})
		await flushPromises()
		expect(wrapper.get("[role=status]").text()).toContain("Checking memory…")
		wrapper.vm.stopping = true
		await wrapper.vm.$nextTick()
		expect(wrapper.get("[role=status]").text()).toContain("Stopping…")
		wrapper.vm.stopping = false

		await wrapper.vm._ingestMessageRow({
			id: "tool-2",
			agent_convo_thread_id: "t-1",
			role: "assistant",
			kind: "tool_use",
			parent_user_message_id: "prompt-1",
			payload: JSON.stringify({ tool: "read", input: { filePath: "/private/file" } }),
			created_at: "2026-09-08T12:00:01.000Z"
		})
		await flushPromises()

		expect(wrapper.findAll("[role=status]")).toHaveLength(1)
		expect(wrapper.get("[role=status]").text()).toContain("Reading context…")
		expect(wrapper.text()).not.toContain("Checked memory")
		expect(wrapper.text()).not.toContain("/private/file")

		await wrapper.vm._ingestMessageRow({ ...rows[0], status: "completed" })
		await flushPromises()
		expect(wrapper.find("[role=status]").exists()).toBe(false)
		expect(wrapper.text()).toContain("View activity · 2 actions")
	})

	it("hides completed activity behind an accessible sanitized disclosure", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const rows = turnRows()
		rows.splice(3, 0, {
			id: "tool-2",
			agent_convo_thread_id: "t-1",
			role: "assistant",
			kind: "tool_use",
			parent_user_message_id: "prompt-1",
			payload: { tool: "read", input: { filePath: "/private/file" } },
			created_at: "2026-09-08T12:00:01.000Z"
		})
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Lists")],
			messagesByThread: { "t-1": rows }
		})
		const wrapper = await mountPage(http)
		const disclosure = wrapper.findAll("button").find(button => button.text().includes("View activity"))

		expect(wrapper.text()).toContain("You have 6 lists.")
		expect(disclosure.text()).toBe("View activity · 2 actions")
		expect(disclosure.attributes("aria-expanded")).toBe("false")
		expect(wrapper.text()).not.toContain("Checked memory")
		expect(wrapper.text()).not.toContain("/secret/path")
		expect(wrapper.text()).not.toContain("/private/file")

		await disclosure.trigger("click")

		expect(disclosure.attributes("aria-expanded")).toBe("true")
		expect(disclosure.text()).toBe("Hide activity · 2 actions")
		expect(wrapper.text()).toContain("Checked memory")
		expect(wrapper.text()).toContain("Read context")
		expect(wrapper.text()).not.toContain("/secret/path")
		expect(wrapper.text()).not.toContain("/private/file")
	})

	it("keeps a stopped outcome visible on a cancelled prompt", async () => {
		const http = makeHttp()
		const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
		const rows = [turnRows("cancelled")[0]]
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "Lists")],
			messagesByThread: { "t-1": rows }
		})
		const wrapper = await mountPage(http)

		expect(wrapper.text()).toContain("Stopped")
	})
})

describe("messageTimeLabel", () => {
	const now = new Date(2026, 9, 2, 15, 0)

	it("shows only the time for a message from today", () => {
		const label = messageTimeLabel(new Date(2026, 9, 2, 9, 5).toISOString(), now)
		expect(label).toBe(new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" }).format(new Date(2026, 9, 2, 9, 5)))
	})

	it("adds the date for a message from an earlier day", () => {
		const earlier = new Date(2026, 8, 28, 9, 5)
		const label = messageTimeLabel(earlier.toISOString(), now)
		expect(label).toBe(new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }).format(earlier))
	})

	it("returns an empty label for a missing or invalid timestamp", () => {
		expect(messageTimeLabel(null, now)).toBe("")
		expect(messageTimeLabel("not a date", now)).toBe("")
		expect(messageTimeTitle(undefined)).toBe("")
	})
})

describe("message history paging", () => {
	const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }

	function row (id, i, extra = {}) {
		return {
			id,
			agent_convo_thread_id: "t-1",
			role: "user",
			kind: "user_prompt",
			status: "completed",
			content: id,
			created_at: new Date(Date.UTC(2026, 9, 1, 12, 0, i)).toISOString(),
			...extra
		}
	}

	// jsdom has no layout: give the scroll container a height that grows
	// with the transcript and a writable scrollTop.
	function fakeLayout (wrapper, { scrollTop = 0, clientHeight = 500 } = {}) {
		const el = wrapper.vm.$refs.messagesScroll
		Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => wrapper.vm.messages.length * 100 })
		Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight })
		Object.defineProperty(el, "scrollTop", { configurable: true, writable: true, value: scrollTop })
		return el
	}

	afterEach(async () => {
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
		vi.unstubAllGlobals()
	})

	it("opens the stream after the newest loaded row", async () => {
		const urls = []
		vi.stubGlobal("EventSource", class {
			constructor (url) { urls.push(url) }
			addEventListener () {}
			close () {}
		})
		const http = makeHttp()
		const newest = row("p-2", 5)
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "T")],
			messagesByThread: { "t-1": [row("p-1", 1), newest] }
		})
		await mountPage(http)

		const since = new Date(new Date(newest.created_at).getTime() - 1).toISOString()
		expect(urls).toEqual([`/api/openhands/thread/t-1/stream?since=${encodeURIComponent(since)}`])
	})

	it("shows streamed text while a turn runs and replaces it with the stored row", async () => {
		let source
		vi.stubGlobal("EventSource", class {
			constructor () { this.listeners = {}; source = this }
			addEventListener (name, fn) { this.listeners[name] = fn }
			close () {}
		})
		const http = makeHttp()
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "T")],
			messagesByThread: { "t-1": [row("p-1", 1, { status: "running" })] }
		})
		const wrapper = await mountPage(http)
		const delta = (seq, text, parent = "p-1") => source.listeners.delta({
			data: JSON.stringify({ parent_user_message_id: parent, seq, text })
		})
		const live = () => wrapper.vm.conversationItems.filter(item => item._live).map(item => item.content)

		delta(1, "Hel")
		delta(2, "lo")
		await flushPromises()
		expect(live()).toEqual(["Hello"])
		expect(wrapper.text()).toContain("Hello")

		// Text for a turn this page has not loaded is dropped, not shown elsewhere.
		delta(1, "stray", "p-unknown")
		await flushPromises()
		expect(live()).toEqual(["Hello"])

		// The stored row carries the whole text and takes the live bubble's place.
		source.onmessage({
			data: JSON.stringify({
				id: "a-1",
				agent_convo_thread_id: "t-1",
				role: "assistant",
				kind: "assistant_text",
				parent_user_message_id: "p-1",
				content: "Hello",
				created_at: new Date(Date.UTC(2026, 9, 1, 12, 0, 2)).toISOString()
			})
		})
		await flushPromises()
		expect(live()).toEqual([])
		expect(wrapper.vm.conversationItems.map(item => item.id)).toContain("a-1")

		// A second text block of the same run streams from a clean start.
		delta(3, "Next")
		await flushPromises()
		expect(live()).toEqual(["Next"])

		// The turn ends: nothing live is left behind.
		source.onmessage({ data: JSON.stringify(row("p-1", 1, { status: "completed" })) })
		await flushPromises()
		expect(live()).toEqual([])
		expect(wrapper.vm.liveTurnText).toEqual({})
	})

	it("prepends an older page and keeps the reader's place", async () => {
		const http = makeHttp()
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "T")],
			messagesByThread: { "t-1": [row("p-3", 30), row("p-4", 40)] }
		})
		const base = http.get.getMockImplementation()
		http.get.mockImplementation((url, opts) => {
			if (url === "/api/openhands/thread/t-1/messages/history" && !opts) {
				return Promise.resolve({ data: { messages: [row("p-3", 30), row("p-4", 40)], has_more: true } })
			}
			if (url === "/api/openhands/thread/t-1/messages/history") {
				return Promise.resolve({ data: { messages: [row("p-1", 10), row("p-2", 20)], has_more: false } })
			}
			return base(url, opts)
		})
		const wrapper = await mountPage(http)
		expect(wrapper.vm.hasOlderMessages).toBe(true)

		const el = fakeLayout(wrapper, { scrollTop: 50 })
		await wrapper.vm._loadOlderMessages()
		await flushPromises()

		expect(http.get).toHaveBeenCalledWith(
			"/api/openhands/thread/t-1/messages/history",
			{ params: { before: "p-3" } }
		)
		expect(wrapper.vm.messages.map(m => m.id)).toEqual(["p-1", "p-2", "p-3", "p-4"])
		// Two rows were added above at 100px each.
		expect(el.scrollTop).toBe(250)
		expect(wrapper.vm.hasOlderMessages).toBe(false)
		expect(wrapper.vm.loadingOlderMessages).toBe(false)
	})

	it("only follows live rows when the reader is at the bottom", async () => {
		const http = makeHttp()
		seedLoad(http, agent, {
			threads: [makeThread("t-1", "T")],
			messagesByThread: { "t-1": Array.from({ length: 20 }, (_, i) => row(`p-${i}`, i)) }
		})
		const wrapper = await mountPage(http)

		const el = fakeLayout(wrapper, { scrollTop: 100 })
		await wrapper.vm._ingestMessageRow(row("live-1", 50))
		expect(el.scrollTop).toBe(100)

		el.scrollTop = el.scrollHeight - el.clientHeight
		await wrapper.vm._ingestMessageRow(row("live-2", 51))
		expect(el.scrollTop).toBe(el.scrollHeight)
	})

	it("resets paging state when switching threads", async () => {
		const http = makeHttp()
		seedLoad(http, agent, { threads: [makeThread("t-1", "T"), makeThread("t-2", "U")] })
		const wrapper = await mountPage(http)
		wrapper.vm.hasOlderMessages = true
		wrapper.vm.loadingOlderMessages = true

		await wrapper.vm.selectThread("t-2")

		expect(wrapper.vm.hasOlderMessages).toBe(false)
		expect(wrapper.vm.loadingOlderMessages).toBe(false)
	})
})

describe("applyLiveDelta", () => {
	it("appends deltas that arrive in order from the start", () => {
		let state = applyLiveDelta(undefined, { seq: 1, text: "Hel" })
		state = applyLiveDelta(state, { seq: 2, text: "lo " })
		state = applyLiveDelta(state, { seq: 3, text: "there" })
		expect(state).toEqual({ text: "Hello there", seq: 3 })
	})

	it("marks text it joined part-way through with an ellipsis", () => {
		const state = applyLiveDelta(undefined, { seq: 40, text: " the end" })
		expect(state).toEqual({ text: "… the end", seq: 40 })
	})

	it("starts the next text block cleanly after the previous one settled", () => {
		// _settleLiveText empties the text and keeps the sequence number.
		const settled = { text: "", seq: 12 }
		expect(applyLiveDelta(settled, { seq: 13, text: "Next" })).toEqual({ text: "Next", seq: 13 })
	})
})

describe("conversation search", () => {
	const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
	const SEARCH_URL = "/api/openhands/agents/agent-1/threads/search"
	const found = {
		results: [{
			thread_id: "t-2",
			title: "Launch plan",
			updated_at: new Date().toISOString(),
			match_count: 1,
			matches: [{ message_id: "m-1", role: "user", created_at: new Date().toISOString(), snippet: "the pelican plan" }]
		}],
		truncated: false
	}

	afterEach(async () => {
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
	})

	// Mounts the page on thread t-1, with the search endpoint answering
	// through answer(query).
	async function mountWithSearch (answer = () => Promise.resolve({ data: found })) {
		const http = makeHttp()
		seedLoad(http, agent, { threads: [makeThread("t-1", "First"), makeThread("t-2", "Launch plan")] })
		const load = http.get.getMockImplementation()
		http.get.mockImplementation((url, config) => (url === SEARCH_URL ? answer(config.params.q) : load(url, config)))
		const wrapper = await mountPage(http, "agent-1", { thread: "t-1" })
		return { http, wrapper }
	}

	const searchCalls = http => http.get.mock.calls.filter(([url]) => url === SEARCH_URL)
	const conversationShown = wrapper => wrapper.find(".messages-scroll").element.parentElement.style.display !== "none"

	it("swaps the conversation for the results of the search", async () => {
		const { http, wrapper } = await mountWithSearch()
		expect(wrapper.find("#agent-thread-search").exists()).toBe(true)
		expect(wrapper.find("#AgentThreadSearchResults").exists()).toBe(false)

		wrapper.vm.activeTab = "usage"
		wrapper.vm.threadSearch = "  pelican "
		await flushPromises()

		expect(searchCalls(http)).toEqual([[SEARCH_URL, { params: { q: "pelican" } }]])
		expect(wrapper.vm.activeTab).toBe("messages")
		expect(conversationShown(wrapper)).toBe(false)
		const results = wrapper.find("#AgentThreadSearchResults")
		expect(results.find(".thread-search-title").text()).toBe("Launch plan")
		expect(results.find("mark").text()).toBe("pelican")
		expect(wrapper.vm.selectedThreadId).toBe("t-1")
	})

	it("opens the chosen thread and leaves the search", async () => {
		const { wrapper } = await mountWithSearch()
		wrapper.vm.threadSearch = "pelican"
		await flushPromises()

		await wrapper.find(".thread-search-result").trigger("click")
		await flushPromises()

		expect(wrapper.vm.selectedThreadId).toBe("t-2")
		expect(wrapper.vm.$router.replace).toHaveBeenCalledWith({ query: { thread: "t-2", tab: "messages" } })
		expect(wrapper.vm.threadSearch).toBe("")
		expect(wrapper.find("#AgentThreadSearchResults").exists()).toBe(false)
		expect(conversationShown(wrapper)).toBe(true)
	})

	it("returns to the conversation when the search is closed or cleared with Escape", async () => {
		const { wrapper } = await mountWithSearch()
		wrapper.vm.threadSearch = "pelican"
		await flushPromises()
		await wrapper.find(".thread-search-close").trigger("click")
		expect(wrapper.vm.threadSearch).toBe("")
		expect(conversationShown(wrapper)).toBe(true)
		expect(wrapper.vm.threadSearchResults).toBe(null)

		wrapper.vm.threadSearch = "pelican"
		await flushPromises()
		await wrapper.find(".agent-thread-search").trigger("keydown", { key: "Escape" })
		expect(wrapper.vm.threadSearch).toBe("")
		expect(wrapper.vm.selectedThreadId).toBe("t-1")
	})

	it("ignores the answer to a query that has since changed", async () => {
		const pending = {}
		const { http, wrapper } = await mountWithSearch(query => new Promise(resolve => { pending[query] = resolve }))

		wrapper.vm.threadSearch = "pel"
		await flushPromises()
		wrapper.vm.threadSearch = "pelican"
		await flushPromises()
		expect(searchCalls(http)).toHaveLength(2)

		pending.pelican({ data: found })
		await flushPromises()
		pending.pel({ data: { results: [], truncated: false } })
		await flushPromises()

		expect(wrapper.vm.threadSearchQuery).toBe("pelican")
		expect(wrapper.vm.threadSearchResults).toEqual(found)
		expect(wrapper.vm.threadSearchLoading).toBe(false)
	})

	it("reports a failed search", async () => {
		const { wrapper } = await mountWithSearch(() => Promise.reject(new Error("boom")))
		wrapper.vm.threadSearch = "pelican"
		await flushPromises()
		expect(wrapper.find(".thread-search-error").text()).toBe("Search failed. Try again.")
		expect(wrapper.find(".thread-search-result").exists()).toBe(false)
	})
})

describe("imported threads", () => {
	const agent = { id: "agent-1", name: "A", status: STATUS.RUNNING, settings: {} }
	const imported = (id, kind, extra = {}) => ({
		id,
		agent_convo_thread_id: "t-1",
		role: kind === "user_prompt" ? "user" : "assistant",
		kind,
		status: "completed",
		content: id,
		created_at: new Date(Date.UTC(2026, 2, 1, 12, 0, Number(id.slice(2)))).toISOString(),
		source_metadata: { source: "thread_import" },
		...extra
	})
	const history = [imported("m-1", "user_prompt"), imported("m-2", "assistant_text", { parent_user_message_id: "m-1" })]

	afterEach(async () => {
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
	})

	async function mountThread (threadFields, messages = history) {
		const http = makeHttp()
		seedLoad(http, agent, {
			threads: [{ ...makeThread("t-1", "Imported"), ...threadFields }],
			messagesByThread: { "t-1": messages }
		})
		const wrapper = await mountPage(http, "agent-1", { thread: "t-1" })
		return { http, wrapper }
	}

	it("says where an imported thread came from and what the next message does", async () => {
		const { wrapper } = await mountThread({ import_source: "claude", import_context_pending: true })
		expect(wrapper.find(".imported-thread-note").text())
			.toBe("Imported from Claude. Your next message sends this conversation to the agent as context.")
	})

	it("drops the promise once a message has been sent here or the agent has the context", async () => {
		const sent = { ...imported("m-3", "user_prompt"), source_metadata: {} }
		let page = await mountThread({ import_source: "claude", import_context_pending: true }, [...history, sent])
		expect(page.wrapper.find(".imported-thread-note").text()).toBe("Imported from Claude.")

		page = await mountThread({ import_source: "claude", import_context_pending: false })
		expect(page.wrapper.find(".imported-thread-note").text()).toBe("Imported from Claude.")
	})

	it("shows no note on a thread that was not imported", async () => {
		const { wrapper } = await mountThread({ import_source: "", import_context_pending: false })
		expect(wrapper.find(".imported-thread-note").exists()).toBe(false)
	})

	it("offers the import in the Customize tab and reloads the threads after one", async () => {
		const { http, wrapper } = await mountThread({})
		const card = wrapper.findComponent({ name: "AgentImportCard" })
		expect(wrapper.find("#CustomizeTab #ImportConversationsCard").exists()).toBe(true)
		expect(card.props("agentId")).toBe("agent-1")

		const threadCalls = () => http.get.mock.calls.filter(([url]) => url === "/api/openhands/agents/agent-1/threads").length
		const before = threadCalls()
		card.vm.$emit("imported")
		await flushPromises()
		expect(threadCalls()).toBe(before + 1)
	})
})
