import { describe, it, expect, beforeEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import NewAgentModal from "./NewAgentModal.vue"
import AgentForm from "./AgentForm.vue"
import { AGENT_MODELS, DEFAULT_MODEL } from "./models.js"

function makeHttp () {
	return {
		post: vi.fn().mockResolvedValue({ data: { id: "new-id" } })
	}
}

function mountModal (http) {
	return mount(NewAgentModal, {
		global: {
			mocks: { $http: http },
			stubs: {
				ModalWrapper: { template: "<div><slot /></div>" }
			}
		}
	})
}

// Form state lives on the AgentForm child since the BYOK refactor; reach
// for it through findComponent rather than wrapper.vm.
function getForm (wrapper) {
	return wrapper.findComponent(AgentForm).vm
}

describe("NewAgentModal", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})

	it("defaults to the default model", () => {
		const wrapper = mountModal(makeHttp())
		const formVm = getForm(wrapper)
		expect(formVm.form.model).toBe(DEFAULT_MODEL)
	})

	it("lists the models under their provider: OpenAI, AWS Bedrock, OpenRouter", () => {
		const wrapper = mountModal(makeHttp())
		const groups = wrapper.findAll("select#model optgroup")
		expect(groups.map(g => g.attributes("label"))).toEqual(["OpenAI", "AWS Bedrock", "OpenRouter"])

		const values = group => group.findAll("option").map(o => o.attributes("value"))
		expect(values(groups[0]).every(v => v.startsWith("openai/"))).toBe(true)
		expect(values(groups[1])).toContain("anthropic/claude-opus-5-5")
		expect(values(groups[1])).toContain("xai/grok-4.7")
		expect(values(groups[2]).every(v => v.startsWith("openrouter/"))).toBe(true)

		// Every model is offered exactly once.
		const all = wrapper.findAll("select#model option").map(o => o.attributes("value"))
		expect(all).toHaveLength(AGENT_MODELS.length)
		expect(new Set(all).size).toBe(AGENT_MODELS.length)
	})

	it("keeps an OpenRouter model selected when chosen", async () => {
		const wrapper = mountModal(makeHttp())
		await wrapper.get("select#model").setValue("openrouter/google/gemini-4-neon")
		expect(getForm(wrapper).form.model).toBe("openrouter/google/gemini-4-neon")
	})

	it("posts to /api/openhands/agents with name and model", async () => {
		const http = makeHttp()
		http.post.mockResolvedValueOnce({ data: { id: "created-id", name: "My Agent" } })
		const wrapper = mountModal(http)

		const formVm = getForm(wrapper)
		formVm.form.name = "My Agent"
		await wrapper.vm.handleCreate()
		await flushPromises()

		expect(http.post).toHaveBeenCalledTimes(1)
		const [url, body] = http.post.mock.calls[0]
		expect(url).toBe("/api/openhands/agents")
		expect(body).toEqual({
			name: "My Agent",
			settings: { model: DEFAULT_MODEL }
		})
	})

	it("emits 'created' with the response payload on success", async () => {
		const http = makeHttp()
		const created = { id: "created-id", name: "My Agent" }
		http.post.mockResolvedValueOnce({ data: created })
		const wrapper = mountModal(http)

		const formVm = getForm(wrapper)
		formVm.form.name = "My Agent"
		await wrapper.vm.handleCreate()
		await flushPromises()

		expect(wrapper.emitted("created")).toBeTruthy()
		expect(wrapper.emitted("created")[0]).toEqual([created])
	})

	it("does not post when name is empty", async () => {
		const http = makeHttp()
		const wrapper = mountModal(http)
		const formVm = getForm(wrapper)
		formVm.form.name = ""
		await wrapper.vm.handleCreate()
		expect(http.post).not.toHaveBeenCalled()
		expect(wrapper.emitted("created")).toBeFalsy()
	})

	it("emits 'closed' when close() is called", async () => {
		const wrapper = mountModal(makeHttp())
		await wrapper.vm.close()
		await flushPromises()
		expect(wrapper.emitted("closed")).toBeTruthy()
	})

	it("shows an error alert and does not emit 'created' when the POST fails", async () => {
		const http = makeHttp()
		http.post.mockRejectedValueOnce(new Error("boom"))
		const wrapper = mountModal(http)

		const formVm = getForm(wrapper)
		formVm.form.name = "X"
		await wrapper.vm.handleCreate()
		await flushPromises()

		expect(window.AlertManager.error).toHaveBeenCalledWith("Failed to create agent")
		expect(wrapper.emitted("created")).toBeFalsy()
	})
})
