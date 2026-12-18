import { describe, it, expect, beforeEach, afterEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import AgentMemoryTab, { memoryNameError } from "./AgentMemoryTab.vue"

function makeHttp () {
	return {
		get: vi.fn(),
		post: vi.fn(),
		put: vi.fn()
	}
}

function makeMemory (id, name, overrides = {}) {
	return {
		id,
		agent_id: "agent-1",
		is_enabled: true,
		name,
		data: `content of ${name}`,
		created_at: "2026-07-22T00:00:00Z",
		...overrides
	}
}

const MEMORIES_URL = "/api/openhands/agents/agent-1/memories"

function seedList (http, memories) {
	http.get.mockResolvedValueOnce({ data: memories })
}

let activeWrappers = []

async function mountTab (http, agentId = "agent-1") {
	const wrapper = mount(AgentMemoryTab, {
		props: { agentId },
		global: { mocks: { $http: http } }
	})
	activeWrappers.push(wrapper)
	await flushPromises()
	return wrapper
}

describe("AgentMemoryTab", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
		window.$confirm.mockClear()
		window.$confirm.mockImplementation(async () => true)
	})

	afterEach(async () => {
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
	})

	it("fetches memories on mount via the immediate agentId watcher and auto-selects the first by name", async () => {
		const http = makeHttp()
		// Server orders name ASC, but the component re-sorts defensively.
		seedList(http, [
			makeMemory("m2", "b.md"),
			makeMemory("m1", "a.md")
		])
		const wrapper = await mountTab(http)

		expect(http.get).toHaveBeenCalledWith(MEMORIES_URL)
		expect(wrapper.vm.memories.map((m) => m.name)).toEqual(["a.md", "b.md"])
		expect(wrapper.vm.selectedMemoryId).toBe("m1")
		expect(wrapper.vm.form).toEqual({ name: "a.md", data: "content of a.md" })
		expect(wrapper.vm.isDirty).toBe(false)
		expect(wrapper.text()).toContain("a.md")
		expect(wrapper.text()).toContain("b.md")
		expect(wrapper.find(".border-l-2.border-murdr-violet").exists()).toBe(true)
	})

	it("surfaces an alert on list fetch failure", async () => {
		const http = makeHttp()
		http.get.mockRejectedValueOnce(new Error("boom"))
		const wrapper = await mountTab(http)

		expect(window.AlertManager.error).toHaveBeenCalledWith("Failed to load memories")
		expect(wrapper.vm.memories).toEqual([])
	})

	it("renders a disabled badge and gray styling for disabled memories", async () => {
		const http = makeHttp()
		seedList(http, [
			makeMemory("m1", "a.md"),
			makeMemory("m2", "b.md", { is_enabled: false })
		])
		const wrapper = await mountTab(http)

		expect(wrapper.text()).toContain("disabled")
		const mutedName = wrapper.findAll(".text-murdr-subtle").filter((n) => n.text() === "b.md")
		expect(mutedName.length).toBe(1)
	})

	it("shows an empty state when there are no memories", async () => {
		const http = makeHttp()
		seedList(http, [])
		const wrapper = await mountTab(http)

		expect(wrapper.text()).toContain("No memories yet")
		expect(wrapper.vm.selectedMemoryId).toBeNull()
	})

	it("selectMemory swaps the form to the clicked memory", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m2", "b.md")])
		const wrapper = await mountTab(http)

		await wrapper.vm.selectMemory("m2")
		expect(wrapper.vm.selectedMemoryId).toBe("m2")
		expect(wrapper.vm.form).toEqual({ name: "b.md", data: "content of b.md" })
		// Clean switch never prompts.
		expect(window.$confirm).not.toHaveBeenCalled()
	})

	it("prompts before discarding unsaved edits and aborts the switch when declined", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m2", "b.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.data = "edited"
		window.$confirm.mockImplementationOnce(async () => false)
		await wrapper.vm.selectMemory("m2")

		expect(window.$confirm).toHaveBeenCalled()
		expect(wrapper.vm.selectedMemoryId).toBe("m1")
		expect(wrapper.vm.form.data).toBe("edited")

		// Accepting the prompt discards and switches.
		await wrapper.vm.selectMemory("m2")
		expect(wrapper.vm.selectedMemoryId).toBe("m2")
		expect(wrapper.vm.form.name).toBe("b.md")
	})

	it("canSave requires a dirty form and a valid name", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		expect(wrapper.vm.canSave).toBe(false)
		wrapper.vm.form.data = "edited"
		expect(wrapper.vm.isDirty).toBe(true)
		expect(wrapper.vm.canSave).toBe(true)
		wrapper.vm.form.name = "not-markdown.txt"
		expect(wrapper.vm.canSave).toBe(false)
		wrapper.vm.form.name = "a.md"
		wrapper.vm.saving = true
		expect(wrapper.vm.canSave).toBe(false)
	})

	it("handleNewMemory enters create mode with a blank form", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		await wrapper.vm.handleNewMemory()
		expect(wrapper.vm.isCreating).toBe(true)
		expect(wrapper.vm.selectedMemoryId).toBeNull()
		expect(wrapper.vm.form).toEqual({ name: "", data: "" })
		expect(wrapper.text()).toContain("New memory")
	})

	it("saving in create mode POSTs and selects the new memory in sorted position", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m3", "c.md")])
		const wrapper = await mountTab(http)

		await wrapper.vm.handleNewMemory()
		wrapper.vm.form.name = "b.md"
		wrapper.vm.form.data = "fresh"
		http.post.mockResolvedValueOnce({ data: makeMemory("m2", "b.md", { data: "fresh" }) })
		await wrapper.vm.handleSave()

		expect(http.post).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/memory",
			{ name: "b.md", data: "fresh" }
		)
		expect(wrapper.vm.isCreating).toBe(false)
		expect(wrapper.vm.selectedMemoryId).toBe("m2")
		expect(wrapper.vm.memories.map((m) => m.name)).toEqual(["a.md", "b.md", "c.md"])
		expect(wrapper.vm.isDirty).toBe(false)
		expect(window.AlertManager.success).toHaveBeenCalledWith("Memory created")
	})

	it("surfaces the server 409 body on create and keeps the draft form intact", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		await wrapper.vm.handleNewMemory()
		wrapper.vm.form.name = "a.md"
		wrapper.vm.form.data = "dupe"
		http.post.mockRejectedValueOnce({ response: { data: "A memory with that name already exists" } })
		await wrapper.vm.handleSave()

		expect(window.AlertManager.error).toHaveBeenCalledWith("A memory with that name already exists")
		expect(wrapper.vm.isCreating).toBe(true)
		expect(wrapper.vm.form).toEqual({ name: "a.md", data: "dupe" })
	})

	it("saving an edit PUTs only the dirty fields", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.data = "updated content"
		http.put.mockResolvedValueOnce({ data: makeMemory("m1", "a.md", { data: "updated content" }) })
		await wrapper.vm.handleSave()

		expect(http.put).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/memory/m1",
			{ data: "updated content" }
		)
		expect(wrapper.vm.isDirty).toBe(false)
		expect(window.AlertManager.success).toHaveBeenCalledWith("Memory saved")
	})

	it("renaming PUTs the name and re-sorts the list", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m2", "b.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.name = "z.md"
		http.put.mockResolvedValueOnce({ data: makeMemory("m1", "z.md", { data: "content of a.md" }) })
		await wrapper.vm.handleSave()

		expect(http.put).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/memory/m1",
			{ name: "z.md" }
		)
		expect(wrapper.vm.memories.map((m) => m.name)).toEqual(["b.md", "z.md"])
		expect(wrapper.vm.selectedMemory.name).toBe("z.md")
		expect(wrapper.vm.isDirty).toBe(false)
	})

	it("surfaces the server 409 body on rename and keeps the form dirty", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m2", "b.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.name = "b.md"
		http.put.mockRejectedValueOnce({ response: { data: "A memory with that name already exists" } })
		await wrapper.vm.handleSave()

		expect(window.AlertManager.error).toHaveBeenCalledWith("A memory with that name already exists")
		expect(wrapper.vm.isDirty).toBe(true)
		expect(wrapper.vm.form.name).toBe("b.md")
	})

	it("handleToggleEnabled PUTs is_enabled immediately without touching the form", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.data = "unsaved edit"
		http.put.mockResolvedValueOnce({ data: makeMemory("m1", "a.md", { is_enabled: false }) })
		await wrapper.vm.handleToggleEnabled(wrapper.vm.memories[0], false)

		expect(http.put).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/memory/m1",
			{ is_enabled: false }
		)
		expect(wrapper.vm.memories[0].is_enabled).toBe(false)
		expect(wrapper.vm.form.data).toBe("unsaved edit")
		expect(window.$confirm).not.toHaveBeenCalled()
		expect(window.AlertManager.success).toHaveBeenCalledWith("a.md disabled")
	})

	it("re-fetches the list when a toggle fails so the switch snaps back to server truth", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		http.put.mockRejectedValueOnce({ response: { data: "sandbox unavailable" } })
		seedList(http, [makeMemory("m1", "a.md")])
		await wrapper.vm.handleToggleEnabled(wrapper.vm.memories[0], false)

		expect(window.AlertManager.error).toHaveBeenCalledWith("sandbox unavailable")
		expect(http.get).toHaveBeenCalledTimes(2)
		expect(wrapper.vm.memories[0].is_enabled).toBe(true)
	})

	it("ignores a toggle while another toggle is in flight", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md"), makeMemory("m2", "b.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.togglingId = "m2"
		await wrapper.vm.handleToggleEnabled(wrapper.vm.memories[0], false)
		expect(http.put).not.toHaveBeenCalled()
	})

	it("handleRefresh re-fetches and re-seeds the form from the synced row", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		seedList(http, [makeMemory("m1", "a.md", { data: "synced from disk" })])
		await wrapper.vm.handleRefresh()

		expect(http.get).toHaveBeenCalledTimes(2)
		expect(wrapper.vm.selectedMemoryId).toBe("m1")
		expect(wrapper.vm.form.data).toBe("synced from disk")
		expect(wrapper.vm.isDirty).toBe(false)
	})

	it("handleRefresh is dirty-guarded and aborts when declined", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		wrapper.vm.form.data = "edited"
		window.$confirm.mockImplementationOnce(async () => false)
		await wrapper.vm.handleRefresh()

		expect(http.get).toHaveBeenCalledTimes(1)
		expect(wrapper.vm.form.data).toBe("edited")
	})

	it("clears the selection when the selected memory disappears after a refresh", async () => {
		const http = makeHttp()
		seedList(http, [makeMemory("m1", "a.md")])
		const wrapper = await mountTab(http)

		seedList(http, [makeMemory("m2", "b.md")])
		await wrapper.vm.handleRefresh()

		expect(wrapper.vm.selectedMemoryId).toBeNull()
	})
})

describe("memoryNameError", () => {
	it("returns null for valid names", () => {
		expect(memoryNameError("notes.md")).toBeNull()
		expect(memoryNameError("projects/acme/context.md")).toBeNull()
	})

	it("rejects invalid names with a human-readable reason", () => {
		expect(memoryNameError("")).toBeTruthy()
		expect(memoryNameError("   ")).toBeTruthy()
		expect(memoryNameError(" padded.md")).toBeTruthy()
		expect(memoryNameError("padded.md ")).toBeTruthy()
		expect(memoryNameError("notes")).toBeTruthy()
		expect(memoryNameError("/abs.md")).toBeTruthy()
		expect(memoryNameError("../up.md")).toBeTruthy()
		expect(memoryNameError("a/../b.md")).toBeTruthy()
		expect(memoryNameError("a/.hidden/x.md")).toBeTruthy()
		expect(memoryNameError("a\\b.md")).toBeTruthy()
		expect(memoryNameError(`${"x".repeat(513)}.md`)).toBeTruthy()
	})
})
