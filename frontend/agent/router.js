import * as VueRouter from "vue-router"
import { NAV_HISTORY_KEY } from "./navHistory.js"

const AgentPage = () => import("./pages/AgentPage.vue")
const AgentsManagementPage = () => import("./pages/AgentsManagementPage.vue")
const AgentContextManagementPage = () => import("./pages/AgentContextManagementPage.vue")
const AgentContextDetailPage = () => import("./pages/AgentContextDetailPage.vue")
const AgentWorkingGroupsPage = () => import("./pages/AgentWorkingGroupsPage.vue")
const AgentGroupBoardPage = () => import("./pages/AgentGroupBoardPage.vue")
const SettingsPage = () => import("./pages/SettingsPage.vue")
const UsersPage = () => import("./pages/UsersPage.vue")

export const routes = [
	{
		path: "/",
		redirect: { name: "Agents" }
	},
	{
		path: "/agents",
		name: "Agents",
		meta: { pageKey: "Agents", backToLabel: "Agents" },
		component: AgentPage
	},
	{
		path: "/agents/:id",
		name: "Agent",
		meta: { pageKey: "Agent", backToLabel: "Agent" },
		component: AgentPage
	},
	{
		path: "/agents/admin",
		name: "AgentsManagement",
		meta: { pageKey: "AgentsManagement", backToLabel: "Agents" },
		component: AgentsManagementPage
	},
	{
		path: "/agents/context-admin",
		name: "AgentContexts",
		meta: { pageKey: "AgentContexts", backToLabel: "Agent Contexts" },
		component: AgentContextManagementPage
	},
	{
		path: "/agents/context-admin/:id",
		name: "AgentContextDetail",
		meta: { pageKey: "AgentContextDetail", backToLabel: "Agent Context" },
		component: AgentContextDetailPage
	},
	{
		path: "/agents/groups-admin",
		name: "AgentWorkingGroups",
		meta: { pageKey: "AgentWorkingGroups", backToLabel: "Working Groups" },
		component: AgentWorkingGroupsPage
	},
	{
		path: "/agents/groups/:id/board",
		name: "AgentGroupBoard",
		meta: { pageKey: "AgentGroupBoard", backToLabel: "Board" },
		component: AgentGroupBoardPage
	},
	{
		path: "/settings",
		name: "Settings",
		meta: { pageKey: "Settings", backToLabel: "Settings" },
		component: SettingsPage
	},
	{
		path: "/users",
		name: "Users",
		meta: { pageKey: "Users", backToLabel: "Users" },
		component: UsersPage
	},
	{ path: "/:pathMatch(.*)*", redirect: "/" }
]

// recordNavigation keeps the last 25 pages the user left (newest first) in
// localStorage for BackToButton. Navigating back to a page already in the
// list trims everything up to and including it.
export function recordNavigation (to, from) {
	let history = []
	try {
		history = JSON.parse(localStorage.getItem(NAV_HISTORY_KEY) || "[]") || []
	} catch (e) {
		history = []
	}
	const previous = history?.[0]

	/* Don't save the same exact path on refresh */
	if (previous?.fullPath === from?.fullPath) {
		return true
	}

	let isNavigatingViaBackButton = false
	for (let i = 0; i < history?.length; i++) {
		const nav = history?.[i]
		if (to?.fullPath === nav?.fullPath) {
			history = history?.slice(i + 1)
			isNavigatingViaBackButton = true
			break
		}
	}

	if (!isNavigatingViaBackButton) {
		const { path, fullPath, name, meta, matched, query } = from
		const backToLabel = meta?.backToLabel || matched?.[0]?.meta?.backToLabel
		const pageKey = meta?.pageKey || matched?.[0]?.meta?.pageKey

		history = [{ path, fullPath, name, backToLabel, pageKey, query }, ...history].slice(0, 25)
	}

	try {
		localStorage.setItem(NAV_HISTORY_KEY, JSON.stringify(history))
	} catch (e) {
		console.error("failed to save nav history | router.js", e)
	}

	return true
}

const router = VueRouter.createRouter({
	history: VueRouter.createWebHashHistory(),
	routes
})

router.beforeEach(recordNavigation)

export default router
