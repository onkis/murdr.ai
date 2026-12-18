import { beforeEach, describe, expect, it, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import UserCreditLimitsModal from "./UserCreditLimitsModal.vue"

const STUBS = {
	ModalWrapper: { template: "<div><slot /></div>" },
	BaseToggle: {
		props: ["modelValue"],
		emits: ["changed"],
		template: "<button type=\"button\" role=\"switch\" :aria-checked=\"modelValue\" @click=\"$emit('changed', !modelValue)\" />"
	}
}

describe("UserCreditLimitsModal", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})

	it("seeds dollar inputs from credit limits, displays usage in dollars + credits, and saves integer credits", async () => {
		const http = {
			put: vi.fn().mockResolvedValue({
				data: { daily_limit: 4250, daily_limit_enabled: true, weekly_limit: 10000, weekly_limit_enabled: false }
			})
		}
		const wrapper = mount(UserCreditLimitsModal, {
			props: {
				user: {
					role_id: "r1",
					user_name: "Ada",
					credits_spent_daily: 750,
					credits_spent_weekly: 2500,
					credit_limits: {
						daily_limit: 2000,
						daily_limit_enabled: true,
						weekly_limit: 10000,
						weekly_limit_enabled: false
					}
				}
			},
			global: { mocks: { $http: http }, stubs: STUBS }
		})

		const inputs = wrapper.findAll("input.credit-limit-input")
		expect(inputs[0].element.value).toBe("2")
		expect(inputs[1].element.value).toBe("10")
		expect(wrapper.text()).toContain("2,000 credits")
		expect(wrapper.text()).toContain("$0.75 (750 credits) used")

		await inputs[0].setValue("4.25")
		expect(wrapper.text()).toContain("4,250 credits")

		await wrapper.vm.handleSave()
		await flushPromises()

		expect(http.put).toHaveBeenCalledWith("/api/role/r1/credit-limits", {
			daily_limit: 4250,
			daily_limit_enabled: true,
			weekly_limit: 10000,
			weekly_limit_enabled: false
		})
		expect(window.AlertManager.success).toHaveBeenCalledWith("Ada spending limits updated")
		expect(wrapper.emitted("saved")).toBeTruthy()
	})
})
