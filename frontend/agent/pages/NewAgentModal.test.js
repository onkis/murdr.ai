import { describe, it, expect, beforeEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import NewAgentModal from "./NewAgentModal.vue"
import AgentForm from "./AgentForm.vue"
import { DEFAULT_MODEL_BY_RUNNER } from "./models.js"

const OPENCODE_DEFAULT = DEFAULT_MODEL_BY_RUNNER.opencode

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

	it("defaults to the opencode default model (agents are opencode-only)", () => {
		const wrapper = mountModal(makeHttp())
		const formVm = getForm(wrapper)
		expect(formVm.form.model).toBe(OPENCODE_DEFAULT)
	})

	it("offers the opencode model list (anthropic + openai + xai)", () => {
		const wrapper = mountModal(makeHttp())
		const formVm = getForm(wrapper)
		// 10 anthropic + 10 openai + 2 xai, each listed once.
		expect(formVm.availableModels).toHaveLength(22)
		expect(new Set(formVm.availableModels.map(m => m.value)).size).toBe(22)
		const providers = new Set(formVm.availableModels.map(m => m.value.split("/")[0]))
		expect(providers.has("anthropic")).toBe(true)
		expect(providers.has("openai")).toBe(true)
		expect(providers.has("xai")).toBe(true)
	})

	it("posts to /api/openhands/agents with name/model and runner=opencode", async () => {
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
			settings: { model: OPENCODE_DEFAULT, runner: "opencode" }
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
