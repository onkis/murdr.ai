import { describe, it, expect } from "vitest"
import { mount } from "@vue/test-utils"
import AgentThreadSearchResults from "./AgentThreadSearchResults.vue"

const RESULT = {
	thread_id: "thread-1",
	title: "Launch plan",
	updated_at: "2026-12-01T10:00:00Z",
	match_count: 4,
	matches: [
		{ message_id: "m-2", role: "assistant", created_at: "2026-12-01T10:00:00Z", snippet: "…the <b>Pelican</b> budget…" },
		{ message_id: "m-1", role: "user", created_at: "2026-12-01T09:00:00Z", snippet: "Draft the pelican checklist" }
	]
}

function mountResults (props) {
	return mount(AgentThreadSearchResults, { props: { query: "pelican", ...props } })
}

describe("AgentThreadSearchResults", () => {
	it("lists each thread with its match count and highlighted snippets", () => {
		const wrapper = mountResults({ results: { results: [RESULT], truncated: false } })
		expect(wrapper.find(".thread-search-summary").text()).toBe("1 thread for “pelican”")
		const card = wrapper.find(".thread-search-result")
		expect(card.find(".thread-search-title").text()).toBe("Launch plan")
		expect(card.text()).toContain("4 matches")
		const snippets = card.findAll(".thread-search-snippet")
		expect(snippets).toHaveLength(2)
		expect(snippets[0].text()).toContain("Reply")
		expect(snippets[1].text()).toContain("Prompt")
		expect(snippets.map(s => s.find("mark").text())).toEqual(["Pelican", "pelican"])
	})

	it("shows message text as text, never as markup", () => {
		const wrapper = mountResults({ results: { results: [RESULT], truncated: false } })
		const snippet = wrapper.find(".thread-search-snippet")
		expect(snippet.find("b").exists()).toBe(false)
		expect(snippet.text()).toContain("<b>Pelican</b>")
	})

	it("emits the chosen thread and the close request", async () => {
		const wrapper = mountResults({ results: { results: [RESULT], truncated: false } })
		await wrapper.find(".thread-search-result").trigger("click")
		expect(wrapper.emitted("select")[0][0].thread_id).toBe("thread-1")
		await wrapper.find(".thread-search-close").trigger("click")
		expect(wrapper.emitted("close")).toHaveLength(1)
	})

	it("says when nothing matches, when searching, when cut short and when it failed", () => {
		expect(mountResults({ results: { results: [], truncated: false } }).find(".thread-search-summary").text())
			.toBe("No conversations match “pelican”")
		expect(mountResults({ loading: true }).find(".thread-search-summary").text()).toBe("Searching…")
		expect(mountResults({ results: { results: [RESULT, { ...RESULT, thread_id: "thread-2", title: "" }], truncated: true } }).find(".thread-search-summary").text())
			.toBe("2 threads for “pelican”, newest matches only")
		const failed = mountResults({ error: "Search failed. Try again." })
		expect(failed.find(".thread-search-error").text()).toBe("Search failed. Try again.")
		expect(failed.find(".thread-search-summary").text()).toBe("")
	})

	it("labels a thread that has no title", () => {
		const wrapper = mountResults({ results: { results: [{ ...RESULT, title: "" }], truncated: false } })
		expect(wrapper.find(".thread-search-title").text()).toBe("(untitled)")
	})
})
