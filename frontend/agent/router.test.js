import { beforeEach, describe, expect, it } from "vitest"
import router, { recordNavigation, routes } from "./router.js"
import { NAV_HISTORY_KEY } from "./navHistory.js"

describe("agents app routes", () => {
	it("has exactly the agents, settings and users routes", () => {
		expect(routes.map(r => r.path)).toEqual([
			"/",
			"/agents",
			"/agents/:id",
			"/agents/admin",
			"/agents/context-admin",
			"/agents/context-admin/:id",
			"/agents/groups-admin",
			"/agents/groups/:id/board",
			"/settings",
			"/users",
			"/:pathMatch(.*)*"
		])
	})

	it("uses hash history", () => {
		expect(router.options.history.base).toContain("#")
	})

	it.each([
		["/agents", "Agents"],
		["/agents/abc", "Agent"],
		["/agents/admin", "AgentsManagement"],
		["/agents/context-admin", "AgentContexts"],
		["/agents/context-admin/abc", "AgentContextDetail"],
		["/agents/groups-admin", "AgentWorkingGroups"],
		["/agents/groups/abc/board", "AgentGroupBoard"],
		["/settings", "Settings"],
		["/users", "Users"]
	])("resolves %s to %s", (path, name) => {
		expect(router.resolve(path).name).toBe(name)
	})

	it("sends / to Agents", async () => {
		await router.push("/")
		expect(router.currentRoute.value.name).toBe("Agents")
	})

	it.each([
		"/people",
		"/sequences",
		"/signals",
		"/agents/permissions-admin/x",
		"/integrations",
		"/settings/credits"
	])("sends removed path %s to /", async (path) => {
		await router.push(path)
		expect(router.currentRoute.value.name).toBe("Agents")
	})
})

describe("nav history", () => {
	beforeEach(() => localStorage.clear())

	it("records the page left under TIGA_BOT_NAV_HISTORY", () => {
		expect(NAV_HISTORY_KEY).toBe("TIGA_BOT_NAV_HISTORY")
		recordNavigation(
			{ fullPath: "/settings" },
			{ path: "/agents", fullPath: "/agents", name: "Agents", meta: { pageKey: "Agents", backToLabel: "Agents" }, matched: [], query: {} }
		)
		const history = JSON.parse(localStorage.getItem(NAV_HISTORY_KEY))
		expect(history).toHaveLength(1)
		expect(history[0]).toMatchObject({ fullPath: "/agents", backToLabel: "Agents", pageKey: "Agents" })
	})

	it("trims history when navigating back to a recorded page", () => {
		localStorage.setItem(NAV_HISTORY_KEY, JSON.stringify([{ fullPath: "/users" }, { fullPath: "/agents" }]))
		recordNavigation({ fullPath: "/agents" }, { fullPath: "/settings", meta: {}, matched: [] })
		expect(JSON.parse(localStorage.getItem(NAV_HISTORY_KEY))).toEqual([])
	})

	it("survives corrupt stored history", () => {
		localStorage.setItem(NAV_HISTORY_KEY, "{not json")
		expect(recordNavigation({ fullPath: "/users" }, { fullPath: "/agents", meta: {}, matched: [] })).toBe(true)
	})
})
