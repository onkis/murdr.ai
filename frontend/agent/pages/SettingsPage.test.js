import { flushPromises, mount } from "@vue/test-utils"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import SettingsPage from "./SettingsPage.vue"

function makeHttp (usage = { spent: 1200, max_credit_budget: 5000, budget_reached: false }) {
	return {
		get: vi.fn().mockResolvedValue({ data: usage }),
		put: vi.fn().mockResolvedValue({ data: {} }),
		post: vi.fn().mockResolvedValue({ data: {} })
	}
}

async function mountPage (http) {
	const wrapper = mount(SettingsPage, { global: { mocks: { $http: http } } })
	await flushPromises()
	return wrapper
}

describe("SettingsPage", () => {
	beforeEach(() => {
		window.CurrentUser = { role: { org_id: "org-1", is_admin: true, permissions: {} } }
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})
	afterEach(() => { delete window.CurrentUser })

	it("shows spent vs budget from credit-usage", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(http.get).toHaveBeenCalledWith("/api/org/org-1/credit-usage")
		expect(wrapper.text()).toContain("1,200")
		expect(wrapper.text()).toContain("of 5,000 credits spent")
		expect(wrapper.get("#maxCreditBudget").element.value).toBe("5,000")
	})

	it("says when there is no cap and when the budget is reached", async () => {
		let wrapper = await mountPage(makeHttp({ spent: 10, max_credit_budget: 0, budget_reached: false }))
		expect(wrapper.text()).toContain("credits spent (no cap)")
		wrapper = await mountPage(makeHttp({ spent: 50, max_credit_budget: 50, budget_reached: true }))
		expect(wrapper.text()).toContain("Budget reached")
	})

	it("saves the budget with PUT /api/org/:id", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.get("#maxCreditBudget").setValue("12,500")
		await wrapper.vm.saveBudget()
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1", { max_credit_budget: 12500 })
		expect(window.AlertManager.success).toHaveBeenCalledWith("Budget saved")
		expect(http.get).toHaveBeenCalledTimes(2)
	})

	it("shows a rejected budget's error", async () => {
		const http = makeHttp()
		http.put.mockRejectedValue({ response: { status: 400, data: "max_credit_budget must be a whole number >= 0" } })
		const wrapper = await mountPage(http)
		await wrapper.get("#maxCreditBudget").setValue("7")
		await wrapper.vm.saveBudget()
		await flushPromises()

		expect(wrapper.text()).toContain("max_credit_budget must be a whole number >= 0")
	})

	it("queues a maintenance job after confirming", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.vm.runJob(wrapper.vm.maintenanceJobs[0])
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith("/api/admin/update-sandbox-software")
		expect(window.AlertManager.success).toHaveBeenCalledWith("Update sandbox software queued")
	})

	it("tells non-admins they cannot change settings", async () => {
		window.CurrentUser = { role: { org_id: "org-1", is_admin: false } }
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(wrapper.text()).toContain("Only team admins can change settings.")
		expect(http.get).not.toHaveBeenCalled()
	})
})
