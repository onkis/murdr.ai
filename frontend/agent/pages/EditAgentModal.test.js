import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import EditAgentModal from "./EditAgentModal.vue"
import { DEFAULT_MODEL } from "./models.js"

function makeAgent (creditLimits = {}) {
	return {
		id: "agent-1",
		name: "Scout",
		settings: { model: DEFAULT_MODEL },
		agent_credit_limits: {
			session_limit: 500,
			daily_limit: 10000,
			daily_limit_enabled: true,
			weekly_limit: 50000,
			weekly_limit_enabled: false,
			absolute_limit: 0,
			absolute_limit_enabled: false,
			is_credit_limit_locked_by_admin: false,
			...creditLimits
		}
	}
}

function mountModal (agent, http) {
	return mount(EditAgentModal, {
		props: { agent },
		global: {
			mocks: { $http: http },
			stubs: { ModalWrapper: { template: "<div><slot /></div>" } }
		}
	})
}

describe("EditAgentModal", () => {
	beforeEach(() => {
		window.CurrentUser = { role: { permissions: { is_agent_admin: false } } }
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})
	afterEach(() => { delete window.CurrentUser })

	it("displays active spending limits in dollars with exact credits and converts edits back to credits", async () => {
		const http = { put: vi.fn().mockResolvedValue({ data: { id: "agent-1" } }) }
		const wrapper = mountModal(makeAgent(), http)

		const inputs = wrapper.findAll("input[inputmode='decimal']")
		expect(inputs).toHaveLength(3)
		// Daily is enabled (10,000 -> $10); weekly is disabled so it shows 0.
		expect(inputs[0].element.value).toBe("10")
		expect(inputs[1].element.value).toBe("0")
		expect(inputs[2].element.value).toBe("0")
		expect(wrapper.text()).toContain("10,000 credits")

		await inputs[0].setValue("15.50")
		await inputs[1].setValue("40")
		expect(wrapper.text()).toContain("15,500 credits")
		expect(wrapper.text()).toContain("40,000 credits")

		await wrapper.vm.handleSave()
		await flushPromises()

		expect(http.put).toHaveBeenCalledTimes(1)
		const [, body] = http.put.mock.calls[0]
		expect(body.agent_credit_limits).toEqual({
			session_limit: 500,
			daily_limit: 15500,
			daily_limit_enabled: true,
			weekly_limit: 40000,
			weekly_limit_enabled: true,
			absolute_limit: 0,
			absolute_limit_enabled: false,
			is_credit_limit_locked_by_admin: false
		})
	})

	it("preserves disabled remembered limits untouched when only the agent name is saved", async () => {
		const http = { put: vi.fn().mockResolvedValue({ data: { id: "agent-1" } }) }
		const wrapper = mountModal(makeAgent(), http)

		await wrapper.vm.handleSave()
		await flushPromises()

		const [, body] = http.put.mock.calls[0]
		expect(body.agent_credit_limits).toEqual({
			session_limit: 500,
			daily_limit: 10000,
			daily_limit_enabled: true,
			weekly_limit: 50000,
			weekly_limit_enabled: false,
			absolute_limit: 0,
			absolute_limit_enabled: false,
			is_credit_limit_locked_by_admin: false
		})
	})
})
