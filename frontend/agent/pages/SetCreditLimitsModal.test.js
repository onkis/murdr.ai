import { describe, expect, it, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import SetCreditLimitsModal from "./SetCreditLimitsModal.vue"

const STUBS = {
	ModalWrapper: { template: "<div><slot /></div>" },
	BaseToggle: {
		props: ["modelValue"],
		emits: ["changed"],
		template: "<button type=\"button\" role=\"switch\" :aria-checked=\"modelValue\" @click=\"$emit('changed', !modelValue)\" />"
	}
}

function makeHttp (metrics = {}) {
	return {
		get: vi.fn().mockResolvedValue({
			data: {
				agent_daily_credits_spent: 1234,
				agent_weekly_credits_spent: 4500,
				agent_credits_by_feature_absolute: [{ feature: "openhands_agent", credits: 9876 }],
				...metrics
			}
		})
	}
}

describe("SetCreditLimitsModal", () => {
	it("seeds inputs in dollars, shows credits alongside usage, and emits integer credits", async () => {
		const http = makeHttp()
		const wrapper = mount(SetCreditLimitsModal, {
			props: {
				agent: {
					id: "a1",
					name: "Scout",
					agent_credit_limits: {
						daily_limit: 12500,
						daily_limit_enabled: true,
						weekly_limit: 50000,
						weekly_limit_enabled: false,
						absolute_limit: 0,
						absolute_limit_enabled: false,
						is_credit_limit_locked_by_admin: false
					}
				}
			},
			global: { mocks: { $http: http }, stubs: STUBS }
		})
		await flushPromises()

		const inputs = wrapper.findAll("input.credit-limit-input")
		expect(inputs[0].element.value).toBe("12.50")
		expect(inputs[1].element.value).toBe("50")
		expect(inputs[2].element.value).toBe("0")

		expect(wrapper.text()).toContain("12,500 credits")
		expect(wrapper.text()).toContain("$1.23 (1,234 credits) used")

		await inputs[0].setValue("1.00")
		expect(wrapper.text()).toContain("Already $1.23 (1,234 credits) used against a $1 cap")

		await inputs[0].setValue("25.75")
		await wrapper.vm.handleSave()
		await flushPromises()

		expect(wrapper.emitted("confirmed")).toEqual([[{
			daily_limit: 25750,
			daily_limit_enabled: true,
			weekly_limit: 50000,
			weekly_limit_enabled: false,
			absolute_limit: 0,
			absolute_limit_enabled: false,
			is_credit_limit_locked_by_admin: false
		}]])
	})

	it("in bulk mode only emits toggled fields converted from dollars to credits", async () => {
		const http = makeHttp()
		const wrapper = mount(SetCreditLimitsModal, {
			props: { count: 3 },
			global: { mocks: { $http: http }, stubs: STUBS }
		})
		await flushPromises()

		expect(http.get).not.toHaveBeenCalled()
		expect(wrapper.vm.canSave).toBe(false)

		// Toggle Daily Limit on (switches[0] is Locked by Admin, switches[1] is Daily Limit).
		const switches = wrapper.findAll("button[role='switch']")
		await switches[1].trigger("click")
		const inputs = wrapper.findAll("input.credit-limit-input")
		await inputs[0].setValue("10.5")

		await wrapper.vm.handleSave()
		await flushPromises()

		expect(wrapper.emitted("confirmed")).toEqual([[{
			daily_limit: 10500,
			daily_limit_enabled: true
		}]])
	})
})
