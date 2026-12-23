import { afterEach, describe, it, expect, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import MessageMarkdown from "./MessageMarkdown.vue"

vi.mock("katex/dist/katex.min.css", () => ({}))

const mountMarkdown = content => mount(MessageMarkdown, {
	props: { content, downloadHref: path => path }
})

describe("MessageMarkdown", () => {
	afterEach(() => { vi.unstubAllGlobals() })

	it("keeps finished blocks in place while text streams in", async () => {
		const wrapper = mountMarkdown("```go\nfunc a() {}\n```\n\nThen")
		const code = wrapper.find("pre").element
		await wrapper.setProps({ content: "```go\nfunc a() {}\n```\n\nThen **more**" })
		expect(wrapper.find("pre").element).toBe(code)
		expect(wrapper.find("strong").text()).toBe("more")
	})

	it("copies a code block", async () => {
		const writeText = vi.fn(async () => {})
		vi.stubGlobal("navigator", { clipboard: { writeText } })
		const wrapper = mountMarkdown("```go\nfunc a() {}\n```")
		await wrapper.find("[data-copy-code]").trigger("click")
		await flushPromises()
		expect(writeText).toHaveBeenCalledWith("func a() {}\n")
		expect(wrapper.find("[data-copy-code]").text()).toBe("Copied")
	})

	it("reports a failed copy", async () => {
		vi.stubGlobal("navigator", {})
		const wrapper = mountMarkdown("```\na\n```")
		await wrapper.find("[data-copy-code]").trigger("click")
		await flushPromises()
		expect(window.AlertManager.error).toHaveBeenCalled()
		expect(wrapper.find("[data-copy-code]").text()).toBe("Copy")
	})

	it("loads KaTeX for a formula", async () => {
		const wrapper = mountMarkdown("\\(x\\)")
		expect(wrapper.find(".md-math-source").exists()).toBe(true)
		await vi.waitFor(() => expect(wrapper.find(".katex").exists()).toBe(true))
	})
})
