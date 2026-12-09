import { flushPromises, mount } from "@vue/test-utils"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import UsersPage, { inviteErrorMessage } from "./UsersPage.vue"

const USERS = [
	{ user_id: "u1", user_name: "Ada", role_id: "r1", is_admin: true, permissions: { is_agent_admin: true }, credit_limits: {} },
	{ user_id: "u2", user_name: "Bo", role_id: "r2", is_admin: false, permissions: { is_agent_admin: false }, credit_limits: { daily_limit_enabled: true, daily_limit: 2000 } }
]

function makeHttp () {
	return {
		get: vi.fn().mockResolvedValue({ data: USERS }),
		post: vi.fn().mockResolvedValue({ data: {} }),
		delete: vi.fn().mockResolvedValue({ data: {} })
	}
}

async function mountPage (http) {
	const wrapper = mount(UsersPage, {
		global: {
			mocks: { $http: http },
			stubs: { UserCreditLimitsModal: true }
		}
	})
	await flushPromises()
	return wrapper
}

async function fillInvite (wrapper, name, email) {
	await wrapper.get("#inviteName").setValue(name)
	await wrapper.get("#inviteEmail").setValue(email)
}

describe("UsersPage", () => {
	beforeEach(() => {
		window.CurrentUser = { id: "u1", role: { is_admin: true, permissions: { is_agent_admin: true } } }
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
	})
	afterEach(() => { delete window.CurrentUser })

	it("lists members with their dollar and credit limits", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(http.get).toHaveBeenCalledWith("/api/users-roles")
		const text = wrapper.text()
		expect(text).toContain("Ada")
		expect(text).toContain("Bo")
		expect(text).toContain("Unlimited")
		expect(text).toContain("$2/day")
		expect(text).toContain("(2,000 credits)")
	})

	it("sends an invite to POST /api/user and reloads", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await fillInvite(wrapper, " Cy ", " cy@example.com ")
		await wrapper.vm.invite()
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith("/api/user", { name: "Cy", email: "cy@example.com" })
		expect(window.AlertManager.success).toHaveBeenCalledWith("Invite sent to cy@example.com")
		expect(wrapper.vm.inviteName).toBe("")
		expect(http.get).toHaveBeenCalledTimes(2)
	})

	it.each([
		[409, "A user with that email is already on this team"],
		[502, "Could not send the invite email. The user was not added; please try again."]
	])("shows the server's %i message to the admin", async (status, body) => {
		const http = makeHttp()
		http.post.mockRejectedValue({ response: { status, data: body } })
		const wrapper = await mountPage(http)
		await fillInvite(wrapper, "Cy", "cy@example.com")
		await wrapper.vm.invite()
		await flushPromises()

		expect(wrapper.get("#InviteError").text()).toBe(body)
		expect(wrapper.vm.inviteName).toBe("Cy")
	})

	it("falls back to fixed messages when the body is empty", () => {
		expect(inviteErrorMessage({ response: { status: 409, data: "" } })).toMatch(/already on this team/)
		expect(inviteErrorMessage({ response: { status: 502 } })).toMatch(/not added/)
		expect(inviteErrorMessage({ response: { status: 400 } })).toMatch(/name and an email/)
		expect(inviteErrorMessage({ response: { status: 403 } })).toMatch(/Only team admins/)
		expect(inviteErrorMessage({})).toMatch(/Could not invite/)
	})

	it("toggles agent admin through POST /api/role/:id", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.vm.toggleAgentAdmin(wrapper.vm.users[1])
		await flushPromises()

		expect(http.post).toHaveBeenCalledWith("/api/role/r2", { is_admin: false, permissions: { is_agent_admin: true } })
		expect(wrapper.vm.users[1].permissions.is_agent_admin).toBe(true)
	})

	it("reports a failed role update", async () => {
		const http = makeHttp()
		http.post.mockRejectedValue({ response: { status: 500, data: "boom" } })
		const wrapper = await mountPage(http)
		await wrapper.vm.toggleAdmin(wrapper.vm.users[1])
		await flushPromises()

		expect(window.AlertManager.error).toHaveBeenCalledWith("boom")
	})

	it("disables a user after confirming", async () => {
		const http = makeHttp()
		const wrapper = await mountPage(http)
		await wrapper.vm.disable(wrapper.vm.users[1])
		await flushPromises()

		expect(window.$confirm).toHaveBeenCalled()
		expect(http.delete).toHaveBeenCalledWith("/api/user/u2")
	})

	it("tells non-admins they cannot manage users and loads nothing", async () => {
		window.CurrentUser = { role: { is_admin: false, permissions: {} } }
		const http = makeHttp()
		const wrapper = await mountPage(http)
		expect(wrapper.text()).toContain("Only team admins can manage users.")
		expect(http.get).not.toHaveBeenCalled()
	})
})
