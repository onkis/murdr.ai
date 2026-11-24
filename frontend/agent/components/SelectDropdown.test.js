import { describe, expect, it, vi } from "vitest"
import { mount } from "@vue/test-utils"
import SelectDropdown, { shouldOpenUpward } from "./SelectDropdown.vue"

const options = Array.from({ length: 10 }, (_, index) => ({
	name: `Option ${index + 1}`,
	value: index + 1
}))

describe("SelectDropdown positioning", () => {
	it("opens upward when the menu does not fit below and there is more room above", () => {
		expect(shouldOpenUpward({ top: 700, bottom: 740 }, 800, 248)).toBe(true)
	})

	it("continues opening downward when there is enough room below", () => {
		expect(shouldOpenUpward({ top: 100, bottom: 140 }, 800, 248)).toBe(false)
	})

	it("anchors a fixed dropdown above its trigger near the bottom of the viewport", () => {
		vi.stubGlobal("innerHeight", 800)
		const wrapper = mount(SelectDropdown, {
			props: {
				modelValue: 1,
				options,
				useFixed: true
			}
		})
		wrapper.vm.$refs.triggerButton.$el.getBoundingClientRect = () => ({
			top: 700,
			bottom: 740,
			left: 20,
			width: 200
		})

		wrapper.vm.computeDropdownPosition()

		expect(wrapper.vm.openUpward).toBe(true)
		expect(wrapper.vm.dropdownStyle).toEqual({
			bottom: "104px",
			left: "20px",
			width: "200px"
		})
		vi.unstubAllGlobals()
	})
})
