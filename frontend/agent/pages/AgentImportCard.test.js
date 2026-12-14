import { describe, it, expect, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import { strToU8, zipSync } from "fflate"
import AgentImportCard from "./AgentImportCard.vue"

const ROOT = "00000000-0000-4000-8000-000000000000"
const IMPORT_URL = "/api/openhands/agents/agent-1/threads/import"

// exportZip is a conversations zip with `count` two-message conversations,
// dated from March 2026 on.
function exportZip (count, name = "conversations-000.zip") {
	const conversations = Array.from({ length: count }, (_, i) => {
		const at = `2026-03-${String(i % 28 + 1).padStart(2, "0")}T10:00:00Z`
		return {
			uuid: `c-${i}`,
			name: `Conversation ${i}`,
			created_at: at,
			updated_at: at,
			chat_messages: [
				{ uuid: `q-${i}`, sender: "human", text: "question", content: [{ type: "text", text: "question" }], created_at: at, parent_message_uuid: ROOT, attachments: [], files: [] },
				{ uuid: `a-${i}`, sender: "assistant", text: "answer", content: [{ type: "text", text: "answer" }], created_at: at, parent_message_uuid: `q-${i}`, attachments: [], files: [] }
			]
		}
	})
	return new File([zipSync({ "conversations.json": strToU8(JSON.stringify(conversations)) })], name)
}

function mountCard (post) {
	const http = { post: post || vi.fn(async (url, body) => ({ data: { imported: body.conversations.length, skipped: 0 } })) }
	const wrapper = mount(AgentImportCard, {
		props: { agentId: "agent-1" },
		global: { mocks: { $http: http } }
	})
	return { http, wrapper }
}

// choose stands in for picking files in the browser's dialog.
async function choose (wrapper, ...files) {
	const input = wrapper.find("input[type=file]")
	Object.defineProperty(input.element, "files", { configurable: true, value: files })
	await input.trigger("change")
	await flushPromises()
}

const importButton = wrapper => wrapper.findAll("button").find(b => b.text().startsWith("Import"))

describe("AgentImportCard", () => {
	it("describes the chosen export before anything is sent", async () => {
		const { http, wrapper } = mountCard()
		expect(wrapper.find(".import-summary").exists()).toBe(false)

		await choose(wrapper, exportZip(3))
		expect(wrapper.find(".import-summary").text()).toBe("3 conversations, 6 messages, Mar 2026")
		expect(importButton(wrapper).exists()).toBe(true)
		expect(http.post).not.toHaveBeenCalled()
	})

	it("sends the conversations in batches and reports what was imported", async () => {
		const answers = [{ imported: 20, skipped: 0 }, { imported: 3, skipped: 2 }]
		const post = vi.fn(async () => ({ data: answers.shift() }))
		const { wrapper } = mountCard(post)
		await choose(wrapper, exportZip(25))

		await importButton(wrapper).trigger("click")
		await flushPromises()

		expect(post).toHaveBeenCalledTimes(2)
		const [url, first] = post.mock.calls[0]
		expect(url).toBe(IMPORT_URL)
		expect(first.source).toBe("claude")
		expect(first.conversations).toHaveLength(20)
		expect(first.conversations[0]).toEqual({
			external_id: "c-0",
			title: "Conversation 0",
			created_at: "2026-03-01T10:00:00Z",
			updated_at: "2026-03-01T10:00:00Z",
			messages: [
				{ role: "user", content: "question", created_at: "2026-03-01T10:00:00Z" },
				{ role: "assistant", content: "answer", created_at: "2026-03-01T10:00:00Z" }
			]
		})
		expect(post.mock.calls[1][1].conversations.map(c => c.external_id)).toEqual(["c-20", "c-21", "c-22", "c-23", "c-24"])

		expect(wrapper.find(".import-result").text()).toBe("Imported 23 threads. 2 conversations were already imported or empty.")
		expect(wrapper.find(".import-error").exists()).toBe(false)
		expect(wrapper.emitted("imported")).toHaveLength(1)
		expect(importButton(wrapper)).toBeUndefined()
	})

	it("shows how far it has got while batches are still going", async () => {
		const release = []
		const post = vi.fn((url, body) => new Promise(resolve => {
			release.push(() => resolve({ data: { imported: body.conversations.length, skipped: 0 } }))
		}))
		const { wrapper } = mountCard(post)
		await choose(wrapper, exportZip(25))
		await importButton(wrapper).trigger("click")
		await flushPromises()

		expect(wrapper.find(".import-progress").text()).toContain("0 of 25 conversations")
		expect(importButton(wrapper).attributes("disabled")).toBeDefined()
		release[0]()
		await flushPromises()
		expect(wrapper.find(".import-progress").text()).toContain("20 of 25 conversations")
		expect(post).toHaveBeenCalledTimes(2)
		release[1]()
		await flushPromises()
		expect(wrapper.find(".import-progress").exists()).toBe(false)
		expect(wrapper.find(".import-result").text()).toBe("Imported 25 threads.")
	})

	it("stops at a failed batch, says how to continue, and still reports what got in", async () => {
		const post = vi.fn()
			.mockResolvedValueOnce({ data: { imported: 20, skipped: 0 } })
			.mockRejectedValueOnce({ response: { status: 400, data: "invalid import: conversation 3 has no date" } })
		const { wrapper } = mountCard(post)
		await choose(wrapper, exportZip(45))
		await importButton(wrapper).trigger("click")
		await flushPromises()

		expect(post).toHaveBeenCalledTimes(2)
		const error = wrapper.find(".import-error").text()
		expect(error).toContain("stopped after 20 threads")
		expect(error).toContain("conversation 3 has no date")
		expect(error).toContain("Import the file again to continue")
		expect(wrapper.find(".import-result").exists()).toBe(false)
		expect(wrapper.emitted("imported")).toHaveLength(1)
	})

	it("says nothing was added when every conversation was already there", async () => {
		const { wrapper } = mountCard(vi.fn(async (url, body) => ({ data: { imported: 0, skipped: body.conversations.length } })))
		await choose(wrapper, exportZip(1))
		await importButton(wrapper).trigger("click")
		await flushPromises()
		expect(wrapper.find(".import-result").text()).toBe("Imported 0 threads. 1 conversation was already imported or empty.")
		expect(wrapper.emitted("imported")).toBeUndefined()
	})

	it("explains a file that is not an export", async () => {
		const { http, wrapper } = mountCard()
		await choose(wrapper, new File([zipSync({ "users.json": strToU8("[]") })], "light_metadata-000.zip"))
		expect(wrapper.find(".import-error").text()).toContain("light_metadata-000.zip has no conversations.json")
		expect(wrapper.find(".import-summary").exists()).toBe(false)
		expect(http.post).not.toHaveBeenCalled()

		// Choosing a good file afterwards clears the complaint.
		await choose(wrapper, exportZip(1))
		expect(wrapper.find(".import-error").exists()).toBe(false)
		expect(wrapper.find(".import-summary").text()).toBe("1 conversation, 2 messages, Mar 2026")
	})

	it("forgets the chosen file when the page moves to another agent", async () => {
		const { wrapper } = mountCard()
		await choose(wrapper, exportZip(2))
		await wrapper.setProps({ agentId: "agent-2" })
		expect(wrapper.find(".import-summary").exists()).toBe(false)
		expect(importButton(wrapper)).toBeUndefined()
	})
})
