import { describe, it, expect, beforeEach } from "vitest"
import { mount } from "@vue/test-utils"
import AttachmentTextarea, { formatSize, MAX_ATTACHMENT_BYTES, MAX_ATTACHMENTS } from "./AttachmentTextarea.vue"

// makeFile builds a minimal browser File-like object. jsdom/happy-dom's
// real File class ignores a custom `size`, so we use a plain object —
// the component only ever reads .name/.size/.file off of it.
function makeFile (name, size) {
	return { name, size }
}

// dataTransfer wraps a file list the way a real DragEvent's dataTransfer
// would, plus the bits the component touches (types, dropEffect).
function dataTransfer (files = []) {
	return {
		files,
		types: files.length ? ["Files"] : [],
		dropEffect: ""
	}
}

describe("AttachmentTextarea", () => {
	beforeEach(() => {
		window.AlertManager.error.mockClear()
	})

	it("emits update:modelValue as the user types", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").setValue("hello")
		expect(wrapper.emitted("update:modelValue")).toEqual([["hello"]])
	})

	it("emits submit on Enter without Shift", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").trigger("keydown.enter")
		expect(wrapper.emitted("submit")).toBeTruthy()
	})

	it("adds a chip for a dropped file", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([makeFile("notes.txt", 2048)]) })

		expect(wrapper.vm.attachments).toHaveLength(1)
		expect(wrapper.vm.attachments[0].name).toBe("notes.txt")
		expect(wrapper.text()).toContain("notes.txt")
		expect(wrapper.text()).toContain(formatSize(2048))
	})

	it("removeAttachment drops the chip by id", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([makeFile("a.txt", 10)]) })
		const id = wrapper.vm.attachments[0].id

		wrapper.vm.removeAttachment(id)
		await wrapper.vm.$nextTick()

		expect(wrapper.vm.attachments).toEqual([])
	})

	it("clearAttachments empties the list", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([makeFile("a.txt", 10)]) })

		wrapper.vm.clearAttachments()

		expect(wrapper.vm.attachments).toEqual([])
	})

	it("focus() delegates to the underlying textarea", () => {
		const wrapper = mount(AttachmentTextarea)
		const textarea = wrapper.find("textarea").element
		let focused = false
		textarea.focus = () => { focused = true }

		wrapper.vm.focus()

		expect(focused).toBe(true)
	})

	it("rejects a file over the size limit instead of attaching it", async () => {
		const wrapper = mount(AttachmentTextarea)
		await wrapper.find("textarea").trigger("drop", {
			dataTransfer: dataTransfer([makeFile("huge.zip", MAX_ATTACHMENT_BYTES + 1)])
		})

		expect(wrapper.vm.attachments).toEqual([])
		expect(window.AlertManager.error).toHaveBeenCalledWith(
			expect.stringContaining("huge.zip")
		)
	})

	it("dedupes a re-dropped file by name + size instead of adding a duplicate", async () => {
		const wrapper = mount(AttachmentTextarea)
		const file = makeFile("dup.csv", 100)
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([file]) })
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([file]) })

		expect(wrapper.vm.attachments).toHaveLength(1)
	})

	it("flashes the existing chip when a duplicate is dropped", async () => {
		const wrapper = mount(AttachmentTextarea)
		const file = makeFile("dup.csv", 100)
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([file]) })
		expect(wrapper.vm.attachments[0].flash).toBeFalsy()

		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([file]) })
		await wrapper.vm.$nextTick()

		expect(wrapper.vm.attachments[0].flash).toBe(true)
	})

	it("caps attachments at MAX_ATTACHMENTS and alerts once", async () => {
		const wrapper = mount(AttachmentTextarea)
		const files = Array.from({ length: MAX_ATTACHMENTS + 3 }, (_, i) => makeFile(`f${i}.txt`, 10))
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer(files) })

		expect(wrapper.vm.attachments).toHaveLength(MAX_ATTACHMENTS)
		expect(window.AlertManager.error).toHaveBeenCalledWith(
			expect.stringContaining(`up to ${MAX_ATTACHMENTS}`)
		)
	})

	it("ignores drops entirely when canAttachFiles is false", async () => {
		const wrapper = mount(AttachmentTextarea, { props: { canAttachFiles: false } })
		await wrapper.find("textarea").trigger("dragenter", { dataTransfer: dataTransfer([makeFile("a.txt", 10)]) })
		await wrapper.find("textarea").trigger("drop", { dataTransfer: dataTransfer([makeFile("a.txt", 10)]) })

		expect(wrapper.vm.dragActive).toBe(false)
		expect(wrapper.vm.attachments).toEqual([])
	})

	it("tracks dragActive across nested dragenter/dragleave pairs", async () => {
		const wrapper = mount(AttachmentTextarea)
		const dt = dataTransfer([makeFile("a.txt", 10)])

		await wrapper.find("textarea").trigger("dragenter", { dataTransfer: dt })
		expect(wrapper.vm.dragActive).toBe(true)

		await wrapper.find("textarea").trigger("dragleave", { dataTransfer: dt })
		expect(wrapper.vm.dragActive).toBe(false)
	})
})

describe("formatSize", () => {
	it("renders bytes under 1KB plainly", () => {
		expect(formatSize(512)).toBe("512 B")
	})

	it("renders KB with one decimal", () => {
		expect(formatSize(1536)).toBe("1.5 KB")
	})

	it("renders MB with one decimal", () => {
		expect(formatSize(2 * 1024 * 1024)).toBe("2.0 MB")
	})
})
