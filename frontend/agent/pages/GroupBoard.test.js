import { beforeEach, describe, expect, it, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import GroupBoard from "./GroupBoard.vue"

const post = (id, extra = {}) => ({
	id,
	kind: "update",
	body: `body ${id}`,
	created_at: "2026-10-08T14:00:00Z",
	pinned_at: null,
	author_kind: "agent",
	author_name: "Scout Agent",
	author_role_name: "Researcher",
	...extra
})

function listResponse ({ posts, pinned = false, canModerate = true, nextBefore = null }) {
	return { data: { group: { id: "g1", name: "Research Squad" }, can_moderate: canModerate, posts, next_before: nextBefore } }
}

async function mountBoard ({ canModerate = true, feed = [post("p2"), post("p1")], pinned = [post("p0", { pinned_at: "2026-10-07T00:00:00Z", kind: "warning" })], nextBefore = "p1" } = {}) {
	const http = {
		get: vi.fn((url, config) => {
			const params = config?.params || {}
			if (params.pinned === 1) {
				return Promise.resolve(listResponse({ posts: pinned, canModerate }))
			}
			if (params.before === "p1") {
				return Promise.resolve(listResponse({ posts: [post("p-old")], canModerate }))
			}
			return Promise.resolve(listResponse({ posts: feed, canModerate, nextBefore }))
		}),
		post: vi.fn((_url, body) => Promise.resolve({ data: post("p3", { ...body, author_kind: "user", author_name: "Me" }) })),
		put: vi.fn(() => Promise.resolve({ data: post("p2", { pinned_at: "2026-10-08T15:00:00Z" }) })),
		delete: vi.fn(() => Promise.resolve({ data: post("p2") }))
	}
	const wrapper = mount(GroupBoard, {
		props: { groupId: "g1" },
		global: { mocks: { $http: http } }
	})
	await flushPromises()
	return { wrapper, http }
}

describe("GroupBoard", () => {
	beforeEach(() => {
		vi.useRealTimers()
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
		window.$confirm.mockClear()
		window.$confirm.mockResolvedValue(true)
	})

	it("loads pinned and the feed, and reports the group name", async () => {
		const { wrapper, http } = await mountBoard()
		expect(http.get).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board", { params: { pinned: 1, limit: 50 } })
		expect(wrapper.emitted("loaded")[0]).toEqual([{ name: "Research Squad" }])
		const text = wrapper.text()
		expect(text.indexOf("body p0")).toBeLessThan(text.indexOf("body p2"))
		expect(wrapper.vm.nextBefore).toBe("p1")
	})

	it("posts and prepends the new post", async () => {
		const { wrapper, http } = await mountBoard()
		wrapper.vm.kind = "decision"
		wrapper.vm.body = "  Use Postgres  "
		await wrapper.vm.submit()
		expect(http.post).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board", { kind: "decision", body: "Use Postgres" })
		expect(wrapper.vm.posts[0].id).toBe("p3")
		expect(wrapper.vm.body).toBe("")
	})

	it("loads older posts with the cursor", async () => {
		const { wrapper, http } = await mountBoard()
		await wrapper.vm.loadOlder()
		expect(http.get).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board", { params: { before: "p1" } })
		expect(wrapper.vm.posts.map(p => p.id)).toEqual(["p2", "p1", "p-old"])
		expect(wrapper.vm.nextBefore).toBe(null)
	})

	it("hides pin and delete without moderation rights", async () => {
		const { wrapper } = await mountBoard({ canModerate: false })
		expect(wrapper.find("[data-test='pin-post']").exists()).toBe(false)
		expect(wrapper.find("[data-test='delete-post']").exists()).toBe(false)
	})

	it("polling merges new posts without duplicates", async () => {
		const { wrapper, http } = await mountBoard()
		http.get.mockImplementation((url, config) => Promise.resolve(
			config?.params?.pinned === 1
				? listResponse({ posts: [] })
				: listResponse({ posts: [post("p9"), post("p2")] })
		))
		await wrapper.vm.poll()
		expect(wrapper.vm.posts.map(p => p.id)).toEqual(["p9", "p2", "p1"])
		expect(wrapper.vm.nextBefore).toBe("p1")
	})

	it("polling replaces the feed and cursor when more than a page of posts arrived", async () => {
		const { wrapper, http } = await mountBoard()
		const page = ["n5", "n4", "n3", "n2", "n1"].map(id => post(id))
		http.get.mockImplementation((url, config) => Promise.resolve(
			config?.params?.pinned === 1
				? listResponse({ posts: [] })
				: listResponse({ posts: page, nextBefore: "n1" })
		))
		await wrapper.vm.poll()
		expect(wrapper.vm.posts.map(p => p.id)).toEqual(["n5", "n4", "n3", "n2", "n1"])
		expect(wrapper.vm.nextBefore).toBe("n1")
	})

	it("polling recovers a failed first load", async () => {
		let fail = true
		const http = {
			get: vi.fn((url, config) => {
				if (fail) {
					return Promise.reject(Object.assign(new Error("boom"), { response: { status: 500 } }))
				}
				return Promise.resolve(config?.params?.pinned === 1
					? listResponse({ posts: [post("p0", { pinned_at: "2026-10-07T00:00:00Z" })] })
					: listResponse({ posts: [post("p2"), post("p1")], nextBefore: "p1" }))
			})
		}
		const wrapper = mount(GroupBoard, { props: { groupId: "g1" }, global: { mocks: { $http: http } } })
		await flushPromises()
		expect(wrapper.vm.loaded).toBe(false)
		expect(wrapper.emitted("loaded")).toBeFalsy()
		expect(window.AlertManager.error).toHaveBeenCalledTimes(1)

		await wrapper.vm.poll()
		expect(wrapper.vm.loaded).toBe(false)
		expect(window.AlertManager.error).toHaveBeenCalledTimes(1)

		fail = false
		await wrapper.vm.poll()
		expect(wrapper.vm.loaded).toBe(true)
		expect(wrapper.vm.canModerate).toBe(true)
		expect(wrapper.vm.nextBefore).toBe("p1")
		expect(wrapper.vm.posts.map(p => p.id)).toEqual(["p2", "p1"])
		expect(wrapper.vm.pinned.map(p => p.id)).toEqual(["p0"])
		expect(wrapper.emitted("loaded")[0]).toEqual([{ name: "Research Squad" }])
		wrapper.unmount()
	})

	it("pins a post and moves it into the pinned list", async () => {
		const { wrapper, http } = await mountBoard()
		await wrapper.vm.togglePin(wrapper.vm.posts[0])
		expect(http.put).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board/p2/pin")
		expect(wrapper.vm.pinned.map(p => p.id)).toContain("p2")
	})

	it("deletes a post after confirming", async () => {
		const { wrapper, http } = await mountBoard()
		await wrapper.vm.deletePost(wrapper.vm.posts[0])
		expect(http.delete).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board/p2")
		expect(wrapper.vm.posts.map(p => p.id)).toEqual(["p1"])
	})

	it("unpins and deletes straight from the Pinned section", async () => {
		const { wrapper, http } = await mountBoard()
		http.delete.mockResolvedValueOnce({ data: post("p0", { pinned_at: null, kind: "warning" }) })
		await wrapper.get("[data-test='unpin-pinned']").trigger("click")
		await flushPromises()
		expect(http.delete).toHaveBeenCalledWith("/api/openhands/working-groups/g1/board/p0/pin")
		expect(wrapper.vm.pinned).toEqual([])
		expect(wrapper.find("[data-test='delete-pinned']").exists()).toBe(false)
	})

	it("hides Pinned-section controls without moderation rights", async () => {
		const { wrapper } = await mountBoard({ canModerate: false })
		expect(wrapper.find("[data-test='unpin-pinned']").exists()).toBe(false)
		expect(wrapper.find("[data-test='delete-pinned']").exists()).toBe(false)
	})

	it("stops polling on unmount", async () => {
		vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] })
		const { wrapper } = await mountBoard()
		expect(vi.getTimerCount()).toBe(1)
		wrapper.unmount()
		expect(vi.getTimerCount()).toBe(0)
	})

	it("never starts polling when unmounted during the first load", async () => {
		vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] })
		// Both initial GETs (pins + feed) stay pending until after unmount.
		const pending = []
		const http = { get: vi.fn(() => new Promise(resolve => { pending.push(resolve) })) }
		const wrapper = mount(GroupBoard, { props: { groupId: "g1" }, global: { mocks: { $http: http } } })
		wrapper.unmount()
		expect(pending).toHaveLength(2)
		pending.forEach(resolve => resolve(listResponse({ posts: [] })))
		await flushPromises()
		expect(vi.getTimerCount()).toBe(0)
	})

	it("never starts polling after a 404", async () => {
		vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] })
		const http = { get: vi.fn(() => Promise.reject(Object.assign(new Error("not found"), { response: { status: 404 } }))) }
		mount(GroupBoard, { props: { groupId: "g1" }, global: { mocks: { $http: http } } })
		await flushPromises()
		expect(vi.getTimerCount()).toBe(0)
	})

	it("emits not-found on a 404", async () => {
		const http = { get: vi.fn(() => Promise.reject(Object.assign(new Error("not found"), { response: { status: 404 } }))) }
		const wrapper = mount(GroupBoard, { props: { groupId: "g1" }, global: { mocks: { $http: http } } })
		await flushPromises()
		expect(wrapper.emitted("not-found")).toBeTruthy()
	})
})
