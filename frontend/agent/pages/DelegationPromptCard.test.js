import { describe, expect, it } from "vitest"
import { mount } from "@vue/test-utils"
import DelegationPromptCard from "./DelegationPromptCard.vue"
import { delegationSource } from "./delegation.js"

const meta = extra => ({
	delegation_task_id: "t1",
	lead_agent_id: "lead-1",
	lead_agent_name: "Lead Agent",
	specialist_agent_id: "spec-1",
	specialist_agent_name: "Scout Agent",
	specialist_role_name: "Researcher",
	specialist_thread_id: "thr-9",
	...extra
})
const msg = (source, extra = {}, content = "body text") => ({
	id: "m1", kind: "user_prompt", role: "user", content, source_metadata: meta({ source, ...extra })
})
const mountCard = message => mount(DelegationPromptCard, {
	props: { message },
	global: { components: { RouterLink: { props: ["to"], template: "<a :href='to'><slot /></a>" } }, stubs: { "router-link": false } }
})

describe("delegationSource", () => {
	it("recognizes delegation rows only", () => {
		expect(delegationSource(msg("delegation_result"))).toBe("delegation_result")
		expect(delegationSource(msg("delegation_task"))).toBe("delegation_task")
		expect(delegationSource({ kind: "user_prompt", source_metadata: { source: "web" } })).toBe(null)
		expect(delegationSource({ kind: "user_prompt" })).toBe(null)
		expect(delegationSource({ kind: "assistant_text", source_metadata: { source: "delegation_result" } })).toBe(null)
	})
})

describe("DelegationPromptCard", () => {
	it("renders a completed result with a link to the specialist thread", () => {
		const w = mountCard(msg("delegation_result", { status: "completed" }, "[Delegation result] …\nResult:\n12 sources"))
		expect(w.text()).toContain("Scout Agent finished a task")
		expect(w.text()).toContain("12 sources")
		expect(w.find("a").attributes("href")).toBe("/agents/spec-1?thread=thr-9")
	})

	it("labels failures and timeouts", () => {
		expect(mountCard(msg("delegation_result", { status: "failed" })).text()).toContain("Scout Agent failed a task")
		expect(mountCard(msg("delegation_result", { status: "timed_out" })).text()).toContain("Scout Agent timed out on a task")
	})

	it("renders the task header and the no-reply banner in the specialist thread", () => {
		const w = mountCard(msg("delegation_task", {}, "You are Researcher…"))
		expect(w.text()).toContain("Task from Lead Agent")
		expect(w.text()).toContain("won't reach Lead Agent")
		expect(w.text()).toContain("You are Researcher")
	})
})
