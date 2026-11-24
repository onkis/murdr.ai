import { describe, it, expect, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import AgentShellSheet from "./AgentShellSheet.vue"

function mountSheet (http, props = {}) {
	return mount(AgentShellSheet, {
		props: { agentId: "agent-1", open: true, ...props },
		global: { mocks: { $http: http } }
	})
}

async function submit (wrapper, command) {
	await wrapper.find(".shell-command-input").setValue(command)
	await wrapper.find("form").trigger("submit")
	await flushPromises()
}

describe("AgentShellSheet", () => {
	it("renders nothing while closed", () => {
		const wrapper = mountSheet({ post: vi.fn() }, { open: false })
		expect(wrapper.find("#AgentShellSheet").exists()).toBe(false)
	})

	it("runs the command against the current agent and shows stdout, stderr, and exit code", async () => {
		const http = {
			post: vi.fn().mockResolvedValue({
				data: { stdout: "hello\n", stderr: "warn\n", exit_code: 3 }
			})
		}
		const wrapper = mountSheet(http)
		await submit(wrapper, "echo hello")

		expect(http.post).toHaveBeenCalledWith("/api/openhands/agents/agent-1/shell", { command: "echo hello" })
		expect(wrapper.find(".shell-stdout").text()).toBe("hello")
		expect(wrapper.find(".shell-stderr").text()).toBe("warn")
		expect(wrapper.find(".shell-exit-code").text()).toBe("3")
	})

	it("does not submit an empty command", async () => {
		const http = { post: vi.fn() }
		const wrapper = mountSheet(http)
		await submit(wrapper, "   ")
		expect(http.post).not.toHaveBeenCalled()
	})

	it("shows the server's error message", async () => {
		const http = { post: vi.fn().mockRejectedValue({ response: { data: "Agent is not running" } }) }
		const wrapper = mountSheet(http)
		await submit(wrapper, "ls")
		expect(wrapper.find(".shell-error").text()).toBe("Agent is not running")
		expect(wrapper.find(".shell-stdout").exists()).toBe(false)
	})

	it("emits close on Escape", async () => {
		const wrapper = mountSheet({ post: vi.fn() })
		await wrapper.find("#AgentShellSheet").trigger("keydown", { key: "Escape" })
		expect(wrapper.emitted("close")).toHaveLength(1)
	})
})
