import { flushPromises, mount } from "@vue/test-utils"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import SettingsPage from "./SettingsPage.vue"

const NO_KEYS = {
	aws: { configured: false, access_key_id_last4: "", secret_last4: "", updated_at: null },
	openai: { configured: false, last4: "", updated_at: null },
	openrouter: { configured: false, last4: "", updated_at: null },
	scrapingbee: { configured: false, last4: "", updated_at: null }
}
const BOTH_KEYS = {
	aws: { configured: true, access_key_id_last4: "MPLE", secret_last4: "EKEY", updated_at: "2026-11-28T00:00:00Z" },
	openai: { configured: true, last4: "1234", updated_at: "2026-11-28T00:00:00Z" },
	openrouter: { configured: true, last4: "9876", updated_at: "2026-11-28T00:00:00Z" },
	scrapingbee: { configured: true, last4: "5678", updated_at: "2026-11-28T00:00:00Z" }
}

// makeHttp answers the page's two GETs by URL: credit usage and provider keys.
function makeHttp (usage = { spent: 1200, max_credit_budget: 5000, budget_reached: false }, providers = NO_KEYS) {
	return {
		get: vi.fn((url) => Promise.resolve({ data: url.endsWith("/provider-credentials") ? providers : usage })),
		put: vi.fn().mockResolvedValue({ data: BOTH_KEYS }),
		delete: vi.fn().mockResolvedValue({ data: NO_KEYS }),
		post: vi.fn().mockResolvedValue({ data: {} })
	}
}

function usageCalls (http) {
	return http.get.mock.calls.filter(([url]) => url === "/api/org/org-1/credit-usage")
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

	it("shows spent vs budget in dollars with exact credits alongside", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(http.get).toHaveBeenCalledWith("/api/org/org-1/credit-usage")
		expect(wrapper.text()).toContain("$1.20")
		expect(wrapper.text()).toContain("of $5.00 spent")
		expect(wrapper.text()).toContain("(1,200 of 5,000 credits)")
		expect(wrapper.get("#maxCreditBudget").element.value).toBe("5")
	})

	it("says when there is no cap and when the budget is reached", async () => {
		let wrapper = await mountPage(makeHttp({ spent: 10, max_credit_budget: 0, budget_reached: false }))
		expect(wrapper.text()).toContain("$0.01")
		expect(wrapper.text()).toContain("spent (no cap)")
		expect(wrapper.text()).toContain("(10 credits)")
		wrapper = await mountPage(makeHttp({ spent: 50, max_credit_budget: 50, budget_reached: true }))
		expect(wrapper.text()).toContain("Budget reached")
	})

	it("converts a dollar budget input into credits on PUT /api/org/:id", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.get("#maxCreditBudget").setValue("12.50")
		expect(wrapper.text()).toContain("12,500 credits")
		await wrapper.vm.saveBudget()
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1", { max_credit_budget: 12500 })
		expect(window.AlertManager.success).toHaveBeenCalledWith("Budget saved")
		expect(usageCalls(http)).toHaveLength(2)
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

	it("does not cap the page width", async () => {
		const wrapper = await mountPage(makeHttp())
		expect(wrapper.get("#SettingsPage").classes().some(c => c.startsWith("max-w-"))).toBe(false)
	})

	it("shows which model provider keys are not set, with their inputs", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(http.get).toHaveBeenCalledWith("/api/org/org-1/provider-credentials")
		expect(wrapper.get("#AwsProvider").text()).toContain("Not set")
		expect(wrapper.get("#OpenaiProvider").text()).toContain("Not set")
		expect(wrapper.find("#awsAccessKeyId").exists()).toBe(true)
		expect(wrapper.get("#awsSecretAccessKey").attributes("type")).toBe("password")
		expect(wrapper.get("#openaiApiKey").attributes("type")).toBe("password")
	})

	it("shows a masked hint for keys that are set, and no inputs", async () => {
		const wrapper = await mountPage(makeHttp(undefined, BOTH_KEYS))
		expect(wrapper.get("#AwsProvider").text()).toContain("••••MPLE")
		expect(wrapper.get("#AwsProvider").text()).toContain("••••EKEY")
		expect(wrapper.get("#OpenaiProvider").text()).toContain("••••1234")
		expect(wrapper.find("#awsSecretAccessKey").exists()).toBe(false)
		expect(wrapper.find("#openaiApiKey").exists()).toBe(false)
	})

	it("saves the AWS keys and clears them from the form", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.get("#awsAccessKeyId").setValue(" AKIAIOSFODNN7EXAMPLE ")
		await wrapper.get("#awsSecretAccessKey").setValue("wJalrSECRETKEY")
		await wrapper.get("#saveAwsKeys").trigger("click")
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/aws", {
			access_key_id: "AKIAIOSFODNN7EXAMPLE",
			secret_access_key: "wJalrSECRETKEY"
		})
		expect(window.AlertManager.success).toHaveBeenCalledWith("AWS keys saved")
		expect(wrapper.get("#AwsProvider").text()).toContain("••••EKEY")
		expect(wrapper.find("#awsSecretAccessKey").exists()).toBe(false)
		expect(wrapper.vm.awsForm).toEqual({ accessKeyId: "", secretAccessKey: "" })
	})

	it("saves the OpenAI key", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.get("#openaiApiKey").setValue("sk-proj-abc1234")
		await wrapper.get("#saveOpenaiKey").trigger("click")
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/openai", { api_key: "sk-proj-abc1234" })
		expect(window.AlertManager.success).toHaveBeenCalledWith("OpenAI key saved")
		expect(wrapper.get("#OpenaiProvider").text()).toContain("••••1234")
	})

	it("lists the model providers in the order the model pickers use, then web search", async () => {
		const wrapper = await mountPage(makeHttp())
		const ids = wrapper.findAll("#ProviderSettings [id$='Provider']").map(el => el.attributes("id"))
		expect(ids).toEqual(["OpenaiProvider", "AwsProvider", "OpenrouterProvider", "ScrapingbeeProvider"])
		expect(wrapper.get("#AwsProvider").text()).toContain("AWS Bedrock")
	})

	it("saves the OpenRouter key", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(wrapper.get("#OpenrouterProvider").text()).toContain("Not set")
		expect(wrapper.get("#openrouterApiKey").attributes("type")).toBe("password")
		await wrapper.get("#openrouterApiKey").setValue(" sk-or-v1-abc9876 ")
		await wrapper.get("#saveOpenrouterKey").trigger("click")
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/openrouter", { api_key: "sk-or-v1-abc9876" })
		expect(window.AlertManager.success).toHaveBeenCalledWith("OpenRouter key saved")
		expect(wrapper.get("#OpenrouterProvider").text()).toContain("••••9876")
		expect(wrapper.find("#openrouterApiKey").exists()).toBe(false)
	})

	it("saves the ScrapingBee key for web search", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(wrapper.get("#ScrapingbeeProvider").text()).toContain("Not set")
		expect(wrapper.get("#ScrapingbeeProvider").text()).toContain("web search")
		expect(wrapper.get("#scrapingbeeApiKey").attributes("type")).toBe("password")
		await wrapper.get("#scrapingbeeApiKey").setValue(" SBKEYABC5678 ")
		await wrapper.get("#saveScrapingbeeKey").trigger("click")
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/scrapingbee", { api_key: "SBKEYABC5678" })
		expect(window.AlertManager.success).toHaveBeenCalledWith("ScrapingBee key saved")
		expect(wrapper.get("#ScrapingbeeProvider").text()).toContain("••••5678")
		expect(wrapper.find("#scrapingbeeApiKey").exists()).toBe(false)
	})

	it("removes the ScrapingBee key after a confirm that names web search, not models", async () => {
		const http = makeHttp(undefined, BOTH_KEYS)
		const wrapper = await mountPage(http)
		const confirm = vi.spyOn(window, "$confirm").mockResolvedValue(true)
		await wrapper.get("#removeScrapingbeeKey").trigger("click")
		await flushPromises()

		expect(confirm).toHaveBeenCalledWith(expect.objectContaining({
			title: "Remove ScrapingBee key",
			message: "Your team's agents will not be able to search the web until a new key is saved."
		}))
		confirm.mockRestore()
		expect(http.delete).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/scrapingbee")
		expect(window.AlertManager.success).toHaveBeenCalledWith("ScrapingBee key removed")
		expect(wrapper.get("#ScrapingbeeProvider").text()).toContain("Not set")
	})

	it("typing one provider's key does not fill another's", async () => {
		const wrapper = await mountPage(makeHttp())
		await wrapper.get("#openrouterApiKey").setValue("sk-or-v1-abc9876")
		expect(wrapper.get("#openaiApiKey").element.value).toBe("")
	})

	it("removes the OpenRouter key after confirming", async () => {
		const http = makeHttp(undefined, BOTH_KEYS)
		const wrapper = await mountPage(http)
		await wrapper.get("#removeOpenrouterKey").trigger("click")
		await flushPromises()

		expect(http.delete).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/openrouter")
		expect(window.AlertManager.success).toHaveBeenCalledWith("OpenRouter key removed")
	})

	it("does not save an incomplete AWS key pair", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.get("#awsAccessKeyId").setValue("AKIAIOSFODNN7EXAMPLE")
		await wrapper.vm.saveAwsKeys()
		expect(http.put).not.toHaveBeenCalled()
	})

	it("shows the server's reason when a key is rejected and keeps the form", async () => {
		const http = makeHttp()
		http.put.mockRejectedValue({ response: { status: 400, data: "OpenAI API key must not contain spaces or line breaks" } })
		const wrapper = await mountPage(http)
		await wrapper.get("#openaiApiKey").setValue("sk bad")
		await wrapper.get("#saveOpenaiKey").trigger("click")
		await flushPromises()

		expect(wrapper.get("#OpenaiProvider").text()).toContain("must not contain spaces")
		expect(wrapper.get("#openaiApiKey").element.value).toBe("sk bad")
	})

	it("Replace opens the inputs for a key that is set, and Cancel closes them", async () => {
		const wrapper = await mountPage(makeHttp(undefined, BOTH_KEYS))
		await wrapper.get("#replaceOpenaiKey").trigger("click")
		expect(wrapper.find("#openaiApiKey").exists()).toBe(true)
		await wrapper.get("#cancelOpenaiKey").trigger("click")
		expect(wrapper.find("#openaiApiKey").exists()).toBe(false)
	})

	it("removes a key after confirming", async () => {
		const http = makeHttp(undefined, BOTH_KEYS)
		const wrapper = await mountPage(http)
		await wrapper.get("#removeAwsKeys").trigger("click")
		await flushPromises()

		expect(http.delete).toHaveBeenCalledWith("/api/org/org-1/provider-credentials/aws")
		expect(window.AlertManager.success).toHaveBeenCalledWith("AWS keys removed")
		expect(wrapper.get("#AwsProvider").text()).toContain("Not set")
	})

	it("says when the provider keys could not be loaded", async () => {
		const http = makeHttp()
		http.get = vi.fn((url) => url.endsWith("/provider-credentials")
			? Promise.reject(Object.assign(new Error("server error"), { response: { status: 500, data: "" } }))
			: Promise.resolve({ data: { spent: 0, max_credit_budget: 0, budget_reached: false } }))
		const wrapper = await mountPage(http)
		expect(wrapper.get("#ProviderSettings").text()).toContain("Could not load provider keys.")
		expect(wrapper.find("#openaiApiKey").exists()).toBe(false)
	})

	it("tells non-admins they cannot change settings", async () => {
		window.CurrentUser = { role: { org_id: "org-1", is_admin: false } }
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(wrapper.text()).toContain("Only team admins can change settings.")
		expect(http.get).not.toHaveBeenCalled()
	})
})
