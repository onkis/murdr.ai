import { beforeEach, describe, expect, it, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import AgentWorkingGroupsPage from "./AgentWorkingGroupsPage.vue"

const groups = () => [
	{
		id: "g1",
		name: "Research Squad",
		description: "Outbound",
		members: [
			{ id: "m1", agent_config_id: "a1", agent_name: "Lead Agent", role_name: "Lead", role_description: "", role: "lead", is_active: true },
			{ id: "m2", agent_config_id: "a2", agent_name: "Scout Agent", role_name: "Researcher", role_description: "", role: "specialist", is_active: false }
		]
	},
	{ id: "g2", name: "Empty Squad", description: "", members: [] }
]

const agents = [
	{ id: "a1", name: "Lead Agent" },
	{ id: "a2", name: "Scout Agent" },
	{ id: "a3", name: "Free Agent" }
]

async function mountPage ({ isAdmin = true } = {}) {
	window.CurrentUser = { role: { permissions: { is_agent_admin: isAdmin } } }
	const http = {
		get: vi.fn(url => Promise.resolve({
			data: url === "/api/openhands/working-groups" ? groups() : agents
		})),
		post: vi.fn(() => Promise.resolve({ data: groups()[1] })),
		put: vi.fn(() => Promise.resolve({ data: {} })),
		patch: vi.fn((_url, body) => {
			const g = groups()[0]
			g.members[1] = { ...g.members[1], ...body }
			return Promise.resolve({ data: g })
		}),
		delete: vi.fn(() => Promise.resolve({ data: groups()[0] }))
	}
	const router = { replace: vi.fn() }
	const wrapper = mount(AgentWorkingGroupsPage, {
		global: {
			mocks: { $http: http, $router: router },
			stubs: {
				AgentsPageNav: true,
				WorkingGroupFormModal: true,
				AddWorkingGroupMemberModal: true,
				EditAgentRoleModal: true,
				TigaLabsToggle: {
					props: ["modelValue", "isEnabled"],
					emits: ["toggle-changed"],
					template: "<button data-test='member-toggle' @click='$emit(\"toggle-changed\", !modelValue)'>toggle</button>"
				}
			}
		}
	})
	await flushPromises()
	return { wrapper, http, router }
}

describe("AgentWorkingGroupsPage", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
		window.$confirm.mockClear()
		window.$confirm.mockResolvedValue(true)
	})

	it("redirects non-admins", async () => {
		const { router, http } = await mountPage({ isAdmin: false })
		expect(router.replace).toHaveBeenCalledWith({ name: "Agents" })
		expect(http.get).not.toHaveBeenCalled()
	})

	it("renders groups, members, and a no-lead warning", async () => {
		const { wrapper } = await mountPage()
		const text = wrapper.text()
		expect(text).toContain("Research Squad")
		expect(text).toContain("Lead Agent")
		expect(text).toContain("Researcher")
		expect(text).toContain("No lead")
		expect(wrapper.vm.groupStatus(wrapper.vm.groups[0])).toEqual({ label: "Active", tone: "green" })
	})

	it("flags a group whose lead is off as inactive", async () => {
		const { wrapper } = await mountPage()
		const g = { members: [{ role: "lead", is_active: false }] }
		expect(wrapper.vm.groupStatus(g)).toEqual({ label: "Lead off", tone: "amber" })
	})

	it("toggling a member PATCHes is_active and updates the card", async () => {
		const { wrapper, http } = await mountPage()
		const toggles = wrapper.findAll("[data-test='member-toggle']")
		await toggles[1].trigger("click")
		await flushPromises()
		expect(http.patch).toHaveBeenCalledWith(
			"/api/openhands/working-groups/g1/members/m2",
			{ is_active: true }
		)
		expect(wrapper.vm.groups[0].members[1].is_active).toBe(true)
	})

	it("only offers agents that are not in any group", async () => {
		const { wrapper } = await mountPage()
		expect(wrapper.vm.availableAgents.map(a => a.id)).toEqual(["a3"])
	})

	it("adds a member to the selected group", async () => {
		const { wrapper, http } = await mountPage()
		wrapper.vm.memberGroup = wrapper.vm.groups[1]
		await wrapper.vm.addMember({ agent_id: "a3", role: "lead" })
		expect(http.post).toHaveBeenCalledWith(
			"/api/openhands/working-groups/g2/members",
			{ agent_id: "a3", role: "lead" }
		)
	})

	it("shows the server's message when a call fails", async () => {
		const { wrapper, http } = await mountPage()
		http.patch.mockRejectedValueOnce({ response: { data: "working group already has a lead" } })
		await wrapper.vm.setLead(wrapper.vm.groups[0], wrapper.vm.groups[0].members[1])
		expect(window.AlertManager.error).toHaveBeenCalledWith("working group already has a lead")
	})
})
