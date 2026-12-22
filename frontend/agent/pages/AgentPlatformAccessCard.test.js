import { beforeEach, describe, it, expect, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import AgentPlatformAccessCard from "./AgentPlatformAccessCard.vue"
import ToggleSwitch from "../components/ToggleSwitch.vue"

const URL = "/api/openhands/agents/agent-1/platform-access"

function mountCard (props, put) {
	const http = { put: put || vi.fn(async (url, body) => ({ data: { platform_access: body.enabled } })) }
	const wrapper = mount(AgentPlatformAccessCard, {
		props: { agentId: "agent-1", ...props },
		global: { mocks: { $http: http } }
	})
	return { http, wrapper }
}

describe("AgentPlatformAccessCard", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})

	it("lets an agent admin turn platform access on and off", async () => {
		const { http, wrapper } = mountCard({ canEdit: true, enabled: false })
		expect(wrapper.find(".platform-access-hint").exists()).toBe(false)

		wrapper.findComponent(ToggleSwitch).vm.$emit("toggle-changed", true)
		await flushPromises()
		expect(http.put).toHaveBeenCalledWith(URL, { enabled: true })
		expect(wrapper.emitted("changed")).toEqual([[true]])

		await wrapper.setProps({ enabled: true })
		wrapper.findComponent(ToggleSwitch).vm.$emit("toggle-changed", false)
		await flushPromises()
		expect(http.put).toHaveBeenLastCalledWith(URL, { enabled: false })
		expect(wrapper.emitted("changed")).toEqual([[true], [false]])
	})

	it("does not save when the switch reports the stored value", async () => {
		const { http, wrapper } = mountCard({ canEdit: true, enabled: true })
		wrapper.findComponent(ToggleSwitch).vm.$emit("toggle-changed", true)
		await flushPromises()
		expect(http.put).not.toHaveBeenCalled()
	})

	it("shows the state without a switch to someone who is not an agent admin", () => {
		const { http, wrapper } = mountCard({ canEdit: false, enabled: true })
		expect(wrapper.findComponent(ToggleSwitch).exists()).toBe(false)
		expect(wrapper.find(".platform-access-state").text()).toBe("On")
		expect(wrapper.find(".platform-access-hint").text()).toContain("Only an agent admin")
		expect(http.put).not.toHaveBeenCalled()
	})

	it("reports a failed save and keeps the stored value", async () => {
		const put = vi.fn(async () => { throw Object.assign(new Error("404"), { response: { data: "Agent not found" } }) })
		const { wrapper } = mountCard({ canEdit: true, enabled: false }, put)
		wrapper.findComponent(ToggleSwitch).vm.$emit("toggle-changed", true)
		await flushPromises()
		expect(window.AlertManager.error).toHaveBeenCalledWith("Agent not found")
		expect(wrapper.emitted("changed")).toBeUndefined()
	})

	it("says which agent created this one", () => {
		const { wrapper } = mountCard({ createdByAgentName: "Builder" })
		expect(wrapper.find(".platform-access-created-by").text()).toContain("Builder")
		expect(mountCard({}).wrapper.find(".platform-access-created-by").exists()).toBe(false)
	})
})
