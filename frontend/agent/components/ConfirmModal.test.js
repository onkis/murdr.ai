import { describe, it, expect } from "vitest"
import { mount } from "@vue/test-utils"
import { nextTick } from "vue"
import ConfirmModal from "./ConfirmModal.vue"
import AppButton from "./base/AppButton.vue"

function mountModal () {
	return mount(ConfirmModal, {
		global: {
			components: { AppButton },
			stubs: { AppButton: false, Dialog: { template: "<div><slot /></div>" } }
		}
	})
}

describe("ConfirmModal", () => {
	it("renders Cancel and Confirm as AppButtons", async () => {
		const wrapper = mountModal()
		wrapper.vm.openDialog("Deleting stops the container.")
		await nextTick()

		const buttons = wrapper.findAllComponents(AppButton)
		expect(buttons).toHaveLength(2)
		expect(buttons.map(b => b.props("type"))).toEqual(["standard", "danger"])
		expect(buttons[0].text()).toBe("Cancel")
		expect(buttons[1].text()).toBe("Confirm")
	})

	it("resolves true when confirmed", async () => {
		const wrapper = mountModal()
		const result = wrapper.vm.openDialog("Sure?")
		await nextTick()

		await wrapper.findAllComponents(AppButton)[1].trigger("click")
		await expect(result).resolves.toBe(true)
	})

	it("resolves false when cancelled", async () => {
		const wrapper = mountModal()
		const result = wrapper.vm.openDialog("Sure?")
		await nextTick()

		await wrapper.findAllComponents(AppButton)[0].trigger("click")
		await expect(result).resolves.toBe(false)
	})
})
