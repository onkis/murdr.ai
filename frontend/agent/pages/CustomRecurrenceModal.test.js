import { describe, it, expect, vi } from "vitest"
import { mount } from "@vue/test-utils"
import CustomRecurrenceModal from "./CustomRecurrenceModal.vue"
import SelectDropdown from "../components/SelectDropdown.vue"
import TgButton from "../components/tg_base/TgButton.vue"

function mountModal (recurrence = {}) {
	return mount(CustomRecurrenceModal, {
		props: {
			startDate: "2026-07-27",
			recurrence: {
				custom_frequency: "weekly",
				interval: 1,
				days_of_week: [1],
				end_type: "never",
				...recurrence
			}
		},
		global: {
			stubs: { ModalWrapper: { template: "<div><slot /></div>" } },
			mocks: { $wait: vi.fn().mockResolvedValue() }
		}
	})
}

describe("CustomRecurrenceModal", () => {
	it("initializes the Google-style weekly controls", () => {
		const wrapper = mountModal()
		expect(wrapper.text()).toContain("Custom recurrence")
		expect(wrapper.text()).toContain("Repeat every")
		expect(wrapper.text()).toContain("Repeat on")
		expect(wrapper.text()).toContain("Never")
		expect(wrapper.text()).toContain("After")
		expect(wrapper.vm.form.days_of_week).toEqual([1])
		expect(wrapper.findAllComponents(SelectDropdown)).toHaveLength(1)
		expect(wrapper.findAllComponents(TgButton).length).toBeGreaterThanOrEqual(9)
	})

	it("toggles weekdays and applies an isolated recurrence value", async () => {
		const wrapper = mountModal()
		wrapper.vm.toggleDay(3)
		wrapper.vm.form.interval = 2
		wrapper.vm.form.end_type = "after_count"
		wrapper.vm.form.occurrence_limit = 6
		wrapper.vm.apply()

		const applied = wrapper.emitted("applied")[0][0]
		expect(applied).toEqual(expect.objectContaining({
			custom_frequency: "weekly",
			interval: 2,
			days_of_week: [1, 3],
			end_type: "after_count",
			occurrence_limit: 6
		}))
	})

	it("requires at least one weekday and valid end values", () => {
		const wrapper = mountModal({ days_of_week: [] })
		expect(wrapper.vm.isValid).toBe(false)
		wrapper.vm.form.days_of_week = [1]
		wrapper.vm.form.end_type = "on_date"
		expect(wrapper.vm.isValid).toBe(false)
		wrapper.vm.form.end_date = "2026-10-26"
		expect(wrapper.vm.isValid).toBe(true)
	})

	it("closes without applying", async () => {
		const wrapper = mountModal()
		await wrapper.vm.close()
		expect(wrapper.emitted("closed")).toBeTruthy()
		expect(wrapper.emitted("applied")).toBeFalsy()
	})
})
