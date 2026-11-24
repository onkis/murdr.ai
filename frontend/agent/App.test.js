import { shallowMount } from "@vue/test-utils"
import { afterEach, describe, expect, it, vi } from "vitest"
import App, { buildNavItems } from "./App.vue"

const REMOVED_LABELS = ["People", "Signals", "Sequences", "Accounts", "Lists", "Integrations", "Help Center", "Permissions"]

function mountApp (currentUser) {
	window.CurrentUser = currentUser
	return shallowMount(App, {
		global: {
			renderStubDefaultSlot: true,
			stubs: {
				"router-view": true,
				"router-link": { props: ["to"], template: "<a :href='to'><slot /></a>" }
			},
			mocks: {
				$route: { path: "/agents" },
				$router: { push: vi.fn() }
			}
		}
	})
}

const admin = { id: "u1", role: { is_admin: true, permissions: { is_agent_admin: true } } }
const member = { id: "u2", role: { is_admin: false, permissions: { is_agent_admin: false } } }

describe("App nav", () => {
	afterEach(() => { delete window.CurrentUser })

	it("shows only agent and admin entries for an admin, with no removed product entries", () => {
		const labels = buildNavItems(admin).map(i => i.label)
		expect(labels).toEqual(["Agents", "Contexts", "Working Groups", "Settings", "Users"])
		for (const removed of REMOVED_LABELS) {
			expect(labels).not.toContain(removed)
		}

		const text = mountApp(admin).text()
		for (const removed of REMOVED_LABELS) {
			expect(text).not.toContain(removed)
		}
		expect(text).toContain("Logout")
	})

	it("sends agent admins to the fleet console", () => {
		expect(buildNavItems(admin)[0].to).toBe("/agents/admin")
		expect(buildNavItems(member)[0].to).toBe("/agents")
	})

	it("hides admin pages from plain members", () => {
		expect(buildNavItems(member).map(i => i.label)).toEqual(["Agents"])
	})

	it("shows Settings and Users to a team admin who is not an agent admin", () => {
		const user = { role: { is_admin: true, permissions: { is_agent_admin: false } } }
		expect(buildNavItems(user).map(i => i.label)).toEqual(["Agents", "Settings", "Users"])
	})

	it("has no trial, subscribe or support UI", () => {
		const html = mountApp(admin).html()
		expect(html).not.toMatch(/trial|subscribe|chatwoot|credits used/i)
	})
})
