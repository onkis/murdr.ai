import { flushPromises, mount } from "@vue/test-utils"
import { afterEach, describe, expect, it, vi } from "vitest"
import GridTable from "./GridTable.vue"

const columns = [
	{ key: "name", label: "Name", width: "10rem", fixed: true, sortable: true },
	{ key: "type", label: "Type", width: "8rem" }
]
const rows = [
	{ id: "a", name: "Alpha", type: "skill" },
	{ id: "b", name: "Beta", type: "note" }
]

function mountTable (props = {}) {
	return mount(GridTable, {
		props: { columns, rows, rowKey: "id", selectable: true, crossPageSelection: true, ...props },
		attachTo: document.body
	})
}

describe("GridTable", () => {
	afterEach(() => { document.body.innerHTML = "" })

	it("mounts with rows using only the app's globals and starts with nothing selected", async () => {
		const errors = vi.spyOn(console, "error").mockImplementation(() => {})
		const wrapper = mountTable()
		await flushPromises()

		expect(wrapper.text()).toContain("Alpha")
		expect(wrapper.text()).toContain("Beta")
		expect(wrapper.findAll("input[type=checkbox]").length).toBeGreaterThanOrEqual(2)
		expect(wrapper.vm.selectedItems).toEqual({})
		expect(wrapper.vm.unselectedItems).toEqual({})
		expect(errors).not.toHaveBeenCalled()
		errors.mockRestore()
		wrapper.unmount()
	})

	it("selects a row and clears the selection when the table identity changes", async () => {
		const wrapper = mountTable({ dataTableName: "one" })
		wrapper.vm.handleSelectClick("a")
		expect(Object.keys(wrapper.vm.selectedItems)).toEqual(["a"])

		await wrapper.setProps({ dataTableName: "two" })
		expect(wrapper.vm.selectedItems).toEqual({})
		expect(wrapper.vm.unselectedItems).toEqual({})
		wrapper.unmount()
	})
})
