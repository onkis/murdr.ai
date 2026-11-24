import { describe, it, expect, vi, afterEach } from "vitest"
import { mount } from "@vue/test-utils"
import AgentSetupBanner, { elapsedLabel } from "./AgentSetupBanner.vue"
import { STATUS } from "./models.js"

afterEach(() => { vi.useRealTimers() })

describe("AgentSetupBanner", () => {
	it("shows nothing for a running agent", () => {
		const wrapper = mount(AgentSetupBanner, { props: { agent: { status: STATUS.RUNNING, setup_error: "old" } } })
		expect(wrapper.find(".agent-setup-banner").exists()).toBe(false)
	})

	it("shows the server's setup step and the time so far while starting", async () => {
		vi.useFakeTimers()
		vi.setSystemTime(new Date("2026-11-24T14:00:10Z"))
		const wrapper = mount(AgentSetupBanner, {
			props: {
				agent: {
					status: STATUS.STARTING,
					setup_stage: "Downloading the container image",
					created_at: "2026-11-24T14:00:00Z"
				}
			}
		})
		expect(wrapper.find(".setup-stage").text()).toBe("Downloading the container image…")
		expect(wrapper.find(".setup-elapsed").text()).toContain("10s so far")

		await vi.advanceTimersByTimeAsync(65000)
		expect(wrapper.find(".setup-elapsed").text()).toContain("1m 15s so far")
		wrapper.unmount()
	})

	it("falls back to a generic step when the server reports none", () => {
		const wrapper = mount(AgentSetupBanner, { props: { agent: { status: STATUS.STARTING } } })
		expect(wrapper.find(".setup-stage").text()).toBe("Starting the container…")
		expect(wrapper.find(".setup-elapsed").exists()).toBe(false)
		wrapper.unmount()
	})

	it("shows why setup failed", () => {
		const wrapper = mount(AgentSetupBanner, {
			props: { agent: { status: STATUS.ERRORED, setup_error: "image is built for amd64" } }
		})
		expect(wrapper.find(".setup-error").text()).toBe("image is built for amd64")
		expect(wrapper.find(".setup-stage").exists()).toBe(false)
	})

	it("stops the timer once the agent leaves starting", async () => {
		vi.useFakeTimers()
		const wrapper = mount(AgentSetupBanner, { props: { agent: { status: STATUS.STARTING } } })
		expect(wrapper.vm.timer).not.toBeNull()
		await wrapper.setProps({ agent: { status: STATUS.RUNNING } })
		expect(wrapper.vm.timer).toBeNull()
		expect(wrapper.find(".agent-setup-banner").exists()).toBe(false)
	})
})

describe("elapsedLabel", () => {
	it("formats seconds and minutes", () => {
		expect(elapsedLabel(0)).toBe("0s")
		expect(elapsedLabel(59.9)).toBe("59s")
		expect(elapsedLabel(125)).toBe("2m 05s")
		expect(elapsedLabel(-1)).toBe("")
		expect(elapsedLabel(NaN)).toBe("")
	})
})
