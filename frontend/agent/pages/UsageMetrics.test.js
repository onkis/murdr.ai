import { describe, it, expect, beforeEach, afterEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import UsageMetrics from "./UsageMetrics.vue"

function makeHttp () {
	return {
		get: vi.fn()
	}
}

function makeMetrics (overrides = {}) {
	return {
		agent_daily_credits_used_percentage: 0.42,
		agent_weekly_credits_used_percentage: 0.17,
		agent_credits_by_feature_daily: [
			{ feature: "openhands_agent", credits: 1234 },
			{ feature: "web_search", credits: 50 }
		],
		agent_credits_by_feature_weekly: [
			{ feature: "openhands_agent", credits: 2500 },
			{ feature: "web_search", credits: 200 }
		],
		agent_credits_by_feature_absolute: [
			{ feature: "openhands_agent", credits: 9000 },
			{ feature: "web_search", credits: 500 }
		],
		...overrides
	}
}

let activeWrappers = []

async function mountPage (http, agentId = "agent-1", props = {}) {
	const wrapper = mount(UsageMetrics, {
		props: { agentId, ...props },
		global: { mocks: { $http: http } }
	})
	activeWrappers.push(wrapper)
	await flushPromises()
	return wrapper
}

describe("UsageMetrics", () => {
	beforeEach(() => {
		window.AlertManager.error.mockClear()
	})

	afterEach(async () => {
		for (const w of activeWrappers) {
			if (w.vm && !w.vm._isUnmounted) { w.unmount() }
		}
		activeWrappers = []
		await flushPromises()
		vi.useRealTimers()
	})

	it("fetches usage metrics on mount via the immediate agentId watcher", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: makeMetrics() })
		const wrapper = await mountPage(http, "agent-1")

		expect(http.get).toHaveBeenCalledWith("/api/openhands/agents/agent-1/usage-metrics")
		expect(wrapper.vm.metrics).toEqual(makeMetrics())
	})

	it("re-fetches when agentId prop changes", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: makeMetrics() })
		const wrapper = await mountPage(http, "agent-1")

		http.get.mockResolvedValueOnce({ data: makeMetrics({ agent_daily_credits_used_percentage: 0.9 }) })
		await wrapper.setProps({ agentId: "agent-2" })
		await flushPromises()

		expect(http.get).toHaveBeenLastCalledWith("/api/openhands/agents/agent-2/usage-metrics")
		expect(wrapper.vm.dailyPercentage).toBe(0.9)
	})

	it("does not fetch when agentId is falsy", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http, "")

		expect(http.get).not.toHaveBeenCalled()
		expect(wrapper.vm.metrics).toBeNull()
	})

	it("surfaces an alert and leaves metrics null on fetch failure", async () => {
		const http = makeHttp()
		http.get.mockRejectedValueOnce(new Error("boom"))
		const wrapper = await mountPage(http, "agent-1")

		expect(window.AlertManager.error).toHaveBeenCalledWith("Failed to load usage metrics")
		expect(wrapper.vm.metrics).toBeNull()
		expect(() => wrapper.text()).not.toThrow()
	})

	it("dailyPercentage and weeklyPercentage default to 0 when metrics is null", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: null })
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.vm.dailyPercentage).toBe(0)
		expect(wrapper.vm.weeklyPercentage).toBe(0)
		// metrics === null renders the loading skeleton, not the real content.
		expect(wrapper.text()).not.toContain("% used")
		expect(wrapper.find(".animate-pulse").exists()).toBe(true)
	})

	it("shows a skeleton placeholder while the first fetch is pending, then swaps to real content", async () => {
		const http = makeHttp()
		let resolveFetch
		http.get.mockReturnValueOnce(new Promise((resolve) => { resolveFetch = resolve }))
		const wrapper = mount(UsageMetrics, {
			props: { agentId: "agent-1" },
			global: { mocks: { $http: http } }
		})
		activeWrappers.push(wrapper)
		await flushPromises()

		expect(wrapper.find(".animate-pulse").exists()).toBe(true)
		expect(wrapper.text()).not.toContain("Daily Limit")

		resolveFetch({ data: makeMetrics() })
		await flushPromises()

		expect(wrapper.find(".animate-pulse").exists()).toBe(false)
		expect(wrapper.text()).toContain("Daily Limit")
	})

	it("lifetimeTotalCredits sums agent_credits_by_feature_absolute and renders dollars with credits", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_credits_by_feature_absolute: [
					{ feature: "a", credits: 100 },
					{ feature: "b", credits: 250 }
				]
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.vm.lifetimeTotalCredits).toBe(350)
		expect(wrapper.text()).toContain("Total: $0.35")
		expect(wrapper.text()).toContain("(350 credits)")
	})

	it("lifetimeTotalCredits is 0 when the absolute array is empty or missing", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: makeMetrics({ agent_credits_by_feature_absolute: [] }) })
		const wrapperEmpty = await mountPage(http, "agent-1")
		expect(wrapperEmpty.vm.lifetimeTotalCredits).toBe(0)
		expect(wrapperEmpty.text()).toContain("Total: $0.00")
		expect(wrapperEmpty.text()).toContain("(0 credits)")

		const metricsWithoutAbsolute = makeMetrics()
		delete metricsWithoutAbsolute.agent_credits_by_feature_absolute
		http.get.mockResolvedValueOnce({ data: metricsWithoutAbsolute })
		const wrapperMissing = await mountPage(http, "agent-2")
		expect(wrapperMissing.vm.lifetimeTotalCredits).toBe(0)
		expect(wrapperMissing.text()).toContain("Total: $0.00")
		expect(wrapperMissing.text()).toContain("(0 credits)")
	})

	it("renders the daily feature breakdown in dollars with exact credits and openhands_agent relabeled to lowercase agent_tokens", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_credits_by_feature_daily: [
					{ feature: "openhands_agent", credits: 1500 },
					{ feature: "web_search", credits: 42 }
				],
				agent_credits_by_feature_weekly: [],
				agent_credits_by_feature_absolute: []
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("agent_tokens")
		expect(wrapper.text()).not.toContain("Agent Tokens")
		expect(wrapper.text()).toContain("$1.50")
		expect(wrapper.text()).toContain("1,500 credits")
		expect(wrapper.text()).toContain("$0.04")
		expect(wrapper.text()).toContain("42 credits")
	})

	it("renders the weekly feature breakdown in dollars with exact credits and openhands_agent relabeled to Agent Tokens", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_credits_by_feature_daily: [],
				agent_credits_by_feature_weekly: [
					{ feature: "openhands_agent", credits: 3200 }
				],
				agent_credits_by_feature_absolute: []
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("Agent Tokens")
		expect(wrapper.text()).toContain("$3.20")
		expect(wrapper.text()).toContain("3,200 credits")
	})

	it("renders the lifetime feature breakdown in dollars with exact credits and openhands_agent relabeled to Agent Tokens", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_credits_by_feature_daily: [],
				agent_credits_by_feature_weekly: [],
				agent_credits_by_feature_absolute: [
					{ feature: "openhands_agent", credits: 999 }
				]
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("Agent Tokens")
		expect(wrapper.text()).toContain("$1.00")
		expect(wrapper.text()).toContain("999 credits")
	})

	it("renders spent vs limit in dollars and credits when daily/weekly spent and limits are present", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_daily_credits_spent: 1284,
				agent_daily_credits_limit: 35000,
				agent_daily_credits_used_percentage: 1284 / 35000,
				agent_weekly_credits_spent: 2700,
				agent_weekly_credits_limit: 100000,
				agent_weekly_credits_used_percentage: 0.027
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("$1.28 / $35")
		expect(wrapper.text()).toContain("1,284 / 35,000 credits")
		expect(wrapper.text()).toContain("$2.70 / $100")
		expect(wrapper.text()).toContain("2,700 / 100,000 credits")
	})

	it("renders openhands_agent with the section-specific label in all three grids simultaneously", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: makeMetrics() })
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("agent_tokens")
		expect(wrapper.text()).toContain("Agent Tokens")
		const agentTokensCount = (wrapper.text().match(/Agent Tokens/g) || []).length
		expect(agentTokensCount).toBeGreaterThanOrEqual(2)
	})

	it("passes dailyPercentage and weeklyPercentage through to the rendered used-percentage text", async () => {
		const http = makeHttp()
		http.get.mockResolvedValueOnce({
			data: makeMetrics({
				agent_daily_credits_used_percentage: 0.25,
				agent_weekly_credits_used_percentage: 0.6
			})
		})
		const wrapper = await mountPage(http, "agent-1")

		expect(wrapper.text()).toContain("25.00% used")
		expect(wrapper.text()).toContain("60.00% used")
	})

	it("ticks nowTick every 60s while mounted and clears the interval on unmount", async () => {
		vi.useFakeTimers()
		const http = makeHttp()
		http.get.mockResolvedValueOnce({ data: makeMetrics() })
		const wrapper = await mountPage(http, "agent-1")

		const initialTick = wrapper.vm.nowTick
		await vi.advanceTimersByTimeAsync(60 * 1000)
		await flushPromises()
		expect(wrapper.vm.nowTick).toBe(initialTick + 60 * 1000)

		const clearIntervalSpy = vi.spyOn(global, "clearInterval")
		wrapper.unmount()
		expect(clearIntervalSpy).toHaveBeenCalled()
	})
})
