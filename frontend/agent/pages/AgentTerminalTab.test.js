import { describe, it, expect, beforeEach, afterEach, vi } from "vitest"
import { mount } from "@vue/test-utils"
import { nextTick } from "vue"

// xterm needs a real layout engine, so the tests replace it. The fake records
// what the component writes and lets a test type into it.
const fakes = vi.hoisted(() => {
	const state = { terminals: [], fits: [], width: 0, height: 0 }

	class FakeTerminal {
		constructor (options) {
			this.options = options
			this.cols = 80
			this.rows = 24
			this.writes = []
			this.dataHandlers = []
			this.binaryHandlers = []
			this.focusCalls = 0
			this.resetCalls = 0
			this.disposed = false
			state.terminals.push(this)
		}

		loadAddon (addon) { addon.terminal = this }
		open (element) { this.element = element }
		write (data, callback) { this.writes.push({ data, callback }) }
		onData (handler) { this.dataHandlers.push(handler); return { dispose () {} } }
		onBinary (handler) { this.binaryHandlers.push(handler); return { dispose () {} } }
		focus () { this.focusCalls++ }
		reset () { this.resetCalls++ }
		dispose () { this.disposed = true }
		type (text) { this.dataHandlers.forEach(handler => handler(text)) }
	}

	// 8 by 16 pixel cells; like the real addon it does nothing without a size.
	class FakeFitAddon {
		constructor () {
			this.calls = 0
			state.fits.push(this)
		}

		fit () {
			this.calls++
			if (!state.width || !state.height) { return }
			this.terminal.cols = Math.floor(state.width / 8)
			this.terminal.rows = Math.floor(state.height / 16)
		}
	}

	return { state, FakeTerminal, FakeFitAddon }
})

vi.mock("@xterm/xterm", () => ({ Terminal: fakes.FakeTerminal }))
vi.mock("@xterm/addon-fit", () => ({ FitAddon: fakes.FakeFitAddon }))
vi.mock("@xterm/xterm/css/xterm.css", () => ({}))

import AgentTerminalTab, { RECONNECT_DELAYS_MS, terminalSocketURL } from "./AgentTerminalTab.vue"

let sockets = []
let observers = []

class FakeWebSocket {
	constructor (url) {
		this.url = url
		this.sent = []
		this.readyState = 0
		this.closeCalls = 0
		sockets.push(this)
	}

	send (data) { this.sent.push(data) }
	close () { this.closeCalls++; this.readyState = 3 }

	// What the server would do.
	open () { this.readyState = 1; this.onopen && this.onopen({}) }
	control (message) { this.onmessage({ data: JSON.stringify(message) }) }
	bytes (values) { this.onmessage({ data: Uint8Array.from(values).buffer }) }
	drop () { this.readyState = 3; this.onclose && this.onclose({ code: 1006 }) }
}

class FakeResizeObserver {
	constructor (callback) {
		this.callback = callback
		this.disconnected = false
		observers.push(this)
	}

	observe () {}
	unobserve () {}
	disconnect () { this.disconnected = true }
}

// sizeTo gives the terminal's host a size, as the browser's layout would.
function sizeTo (width, height) {
	fakes.state.width = width
	fakes.state.height = height
	observers.forEach(observer => observer.callback([{ contentRect: { width, height } }]))
}

const term = () => fakes.state.terminals[fakes.state.terminals.length - 1]
const fit = () => fakes.state.fits[fakes.state.fits.length - 1]
const socket = () => sockets[sockets.length - 1]
const textFrames = ws => ws.sent.filter(frame => typeof frame === "string").map(frame => JSON.parse(frame))
const byteFrames = ws => ws.sent.filter(frame => typeof frame !== "string").map(frame => Array.from(frame))
const bytesOf = text => Array.from(new TextEncoder().encode(text))

let wrappers = []

function mountTab (props = {}) {
	const wrapper = mount(AgentTerminalTab, { props: { agentId: "a1", active: true, ...props } })
	wrappers.push(wrapper)
	return wrapper
}

// connected mounts the tab and brings it to an open terminal with no scrollback.
async function connected (props = {}) {
	const wrapper = mountTab(props)
	sizeTo(800, 480)
	socket().open()
	socket().control({ type: "replay", bytes: 0 })
	await nextTick()
	return wrapper
}

describe("AgentTerminalTab", () => {
	beforeEach(() => {
		vi.useFakeTimers()
		sockets = []
		observers = []
		fakes.state.terminals = []
		fakes.state.fits = []
		fakes.state.width = 0
		fakes.state.height = 0
		vi.stubGlobal("WebSocket", FakeWebSocket)
		vi.stubGlobal("ResizeObserver", FakeResizeObserver)
	})

	afterEach(() => {
		wrappers.forEach(wrapper => wrapper.unmount())
		wrappers = []
		vi.unstubAllGlobals()
		vi.useRealTimers()
	})

	it("builds the socket URL from the page's own origin", () => {
		expect(terminalSocketURL({ protocol: "http:", host: "localhost:3000" }, "a1", 100, 30))
			.toBe("ws://localhost:3000/api/openhands/agents/a1/terminal?cols=100&rows=30")
	})

	it("uses wss on an https page", () => {
		expect(terminalSocketURL({ protocol: "https:", host: "bot.example.com" }, "a1", 80, 24))
			.toBe("wss://bot.example.com/api/openhands/agents/a1/terminal?cols=80&rows=24")
	})

	it("does not connect until the host has a real size", () => {
		const wrapper = mountTab()
		sizeTo(0, 0)
		expect(sockets).toHaveLength(0)
		expect(wrapper.text()).toContain("Connecting…")

		sizeTo(800, 480)
		expect(sockets).toHaveLength(1)
		expect(socket().url.endsWith("/api/openhands/agents/a1/terminal?cols=100&rows=30")).toBe(true)
		expect(socket().binaryType).toBe("arraybuffer")
	})

	it("opens xterm on a host element without padding", () => {
		const wrapper = mountTab()
		const host = term().element
		expect(host).toBe(wrapper.get("[data-terminal-host]").element)
		expect(host.className).not.toMatch(/(^|\s)p[xytrbl]?-/)
	})

	it("hides the overlay once the terminal is open", async () => {
		const wrapper = await connected()
		expect(wrapper.vm.state).toBe("open")
		expect(wrapper.find("[data-terminal-overlay]").exists()).toBe(false)
	})

	// Review Focus 4: output is bytes, not text.
	it("writes binary frames to xterm as bytes", async () => {
		await connected()
		socket().bytes([0xff, 0xfe, 0xe2, 0x82])
		const last = term().writes[term().writes.length - 1].data
		expect(last).toBeInstanceOf(Uint8Array)
		expect(Array.from(last)).toEqual([0xff, 0xfe, 0xe2, 0x82])
	})

	it("drops xterm input while replay is being written", async () => {
		mountTab()
		sizeTo(800, 480)
		socket().open()
		socket().control({ type: "replay", bytes: 5 })
		socket().bytes([104, 101])
		socket().bytes([108, 108, 111])

		// xterm answers a query that was in the scrollback before it has
		// finished writing it.
		term().type("\x1b[?1;2c")
		expect(socket().sent).toHaveLength(0)

		const pending = term().writes.filter(write => write.callback)
		expect(pending).toHaveLength(1)
		expect(Array.from(pending[0].data)).toEqual([108, 108, 111])
		pending[0].callback()

		expect(textFrames(socket())).toEqual([{ type: "resize", cols: 100, rows: 30 }])
		term().type("ls")
		expect(byteFrames(socket())).toEqual([bytesOf("ls")])
	})

	it("writes a frame that straddles the end of the replay whole", async () => {
		mountTab()
		sizeTo(800, 480)
		socket().open()
		socket().control({ type: "replay", bytes: 3 })
		socket().bytes([1, 2, 3, 4, 5])
		expect(term().writes).toHaveLength(1)
		expect(Array.from(term().writes[0].data)).toEqual([1, 2, 3, 4, 5])
		term().type("x")
		expect(socket().sent).toHaveLength(0)
		term().writes[0].callback()
		term().type("x")
		expect(byteFrames(socket())).toEqual([bytesOf("x")])
	})

	it("sends input immediately when the replay is empty", async () => {
		await connected()
		expect(textFrames(socket())).toEqual([{ type: "resize", cols: 100, rows: 30 }])
		term().type("pwd\r")
		expect(byteFrames(socket())).toEqual([bytesOf("pwd\r")])
	})

	it("sends characters outside ASCII as UTF-8", async () => {
		await connected()
		term().type("é€")
		expect(byteFrames(socket())).toEqual([[0xc3, 0xa9, 0xe2, 0x82, 0xac]])
	})

	it("sends xterm's binary input byte for byte", async () => {
		await connected()
		term().binaryHandlers.forEach(handler => handler("\x1b[M\xff\x80"))
		expect(byteFrames(socket())).toEqual([[0x1b, 0x5b, 0x4d, 0xff, 0x80]])
	})

	it("clears the screen before a replay, so a reconnect does not repeat it", async () => {
		await connected()
		expect(term().resetCalls).toBe(1)
	})

	// Review Focus 5: a hidden pane measures 0 by 0.
	it("sends a resize when the size changes while open, and none while hidden", async () => {
		const wrapper = await connected()
		const before = textFrames(socket()).length

		sizeTo(960, 640)
		expect(textFrames(socket())).toHaveLength(before)
		vi.advanceTimersByTime(100)
		expect(textFrames(socket()).slice(before)).toEqual([{ type: "resize", cols: 120, rows: 40 }])

		// The same size again says nothing.
		sizeTo(960, 640)
		vi.advanceTimersByTime(100)
		expect(textFrames(socket())).toHaveLength(before + 1)

		await wrapper.setProps({ active: false })
		const fitsBefore = fit().calls
		sizeTo(0, 0)
		vi.advanceTimersByTime(1000)
		expect(fit().calls).toBe(fitsBefore)
		expect(textFrames(socket())).toHaveLength(before + 1)
		expect(term().cols).toBe(120)
	})

	it("fits, resizes and focuses when it becomes active again", async () => {
		const wrapper = await connected()
		await wrapper.setProps({ active: false })
		const fitsBefore = fit().calls
		const framesBefore = textFrames(socket()).length
		const focusBefore = term().focusCalls

		fakes.state.width = 640
		fakes.state.height = 320
		await wrapper.setProps({ active: true })
		await nextTick()

		expect(fit().calls).toBeGreaterThan(fitsBefore)
		expect(textFrames(socket()).slice(framesBefore)).toEqual([{ type: "resize", cols: 80, rows: 20 }])
		expect(term().focusCalls).toBeGreaterThan(focusBefore)
	})

	it("waits for the tab to be shown when it is mounted hidden", async () => {
		const wrapper = mountTab({ active: false })
		sizeTo(0, 0)
		expect(sockets).toHaveLength(0)
		await wrapper.setProps({ active: true })
		sizeTo(800, 480)
		expect(sockets).toHaveLength(1)
	})

	it.each([
		[{ type: "exit" }, "exited", "The shell exited.", "New shell"],
		[{ type: "error", code: "displaced" }, "displaced", "This terminal was opened in another window.", "Use it here"],
		[{ type: "error", code: "unsupported" }, "unsupported", "This agent's sandbox was created before the terminal existed. Recreate the agent to use it.", null],
		[{ type: "error", code: "not_running" }, "not_running", "This agent has no running sandbox.", "Retry"]
	])("shows the final state for %j and does not reconnect", async (message, state, text, button) => {
		const wrapper = await connected()
		socket().control(message)
		socket().drop()
		await nextTick()

		expect(wrapper.vm.state).toBe(state)
		expect(wrapper.get("[data-terminal-overlay]").text()).toContain(text)
		const buttons = wrapper.get("[data-terminal-overlay]").findAll("button")
		expect(buttons.map(b => b.text())).toEqual(button ? [button] : [])

		vi.advanceTimersByTime(60000)
		expect(sockets).toHaveLength(1)
	})

	it("ignores input after the shell exited", async () => {
		await connected()
		const ws = socket()
		const before = ws.sent.length
		ws.control({ type: "exit" })
		term().type("x")
		expect(ws.sent).toHaveLength(before)
	})

	// Review Focus 3: the server or the sandbox restarted.
	it("reconnects with backoff after an unexpected close", async () => {
		const wrapper = await connected()
		expect(RECONNECT_DELAYS_MS).toEqual([1000, 2000, 5000, 10000])

		socket().drop()
		await nextTick()
		expect(wrapper.vm.state).toBe("reconnecting")
		expect(wrapper.get("[data-terminal-overlay]").text()).toContain("Connection lost. Reconnecting…")

		for (const [index, delay] of [1000, 2000, 5000, 10000, 10000].entries()) {
			vi.advanceTimersByTime(delay - 1)
			expect(sockets).toHaveLength(index + 1)
			vi.advanceTimersByTime(1)
			expect(sockets).toHaveLength(index + 2)
			expect(wrapper.vm.state).toBe("reconnecting")
			socket().drop()
		}

		// A connection that works starts the backoff over.
		vi.advanceTimersByTime(10000)
		const count = sockets.length
		socket().open()
		socket().control({ type: "replay", bytes: 0 })
		await nextTick()
		expect(wrapper.vm.state).toBe("open")
		socket().drop()
		vi.advanceTimersByTime(1000)
		expect(sockets).toHaveLength(count + 1)
	})

	it("reconnects with the current size", async () => {
		await connected()
		sizeTo(960, 640)
		socket().drop()
		vi.advanceTimersByTime(1000)
		expect(socket().url.endsWith("?cols=120&rows=40")).toBe(true)
	})

	it("ignores a late message from a socket it has replaced", async () => {
		await connected()
		const old = socket()
		old.drop()
		vi.advanceTimersByTime(1000)
		const writes = term().writes.length
		old.onmessage({ data: Uint8Array.from([1, 2, 3]).buffer })
		expect(term().writes).toHaveLength(writes)
	})

	it("starts a new connection from the overlay button", async () => {
		const wrapper = await connected()
		socket().control({ type: "exit" })
		socket().drop()
		await nextTick()

		await wrapper.get("[data-terminal-overlay] button").trigger("click")
		expect(sockets).toHaveLength(2)
		expect(wrapper.vm.state).toBe("connecting")
		expect(wrapper.get("[data-terminal-overlay]").text()).toContain("Connecting…")
	})

	it("reconnects to the new agent when agentId changes", async () => {
		const wrapper = await connected()
		const old = socket()
		const resets = term().resetCalls

		await wrapper.setProps({ agentId: "a2" })
		expect(old.closeCalls).toBe(1)
		expect(term().resetCalls).toBe(resets + 1)
		expect(sockets).toHaveLength(2)
		expect(socket().url).toContain("/api/openhands/agents/a2/terminal")
		expect(wrapper.vm.state).toBe("connecting")

		// The old socket's close must not start a reconnect of its own.
		old.drop()
		vi.advanceTimersByTime(60000)
		expect(sockets).toHaveLength(2)
	})

	it("closes the socket and disposes xterm on unmount, and cancels a pending reconnect", async () => {
		const first = await connected()
		const ws = socket()
		const terminal = term()
		const observer = observers[observers.length - 1]
		first.unmount()
		expect(ws.closeCalls).toBe(1)
		expect(terminal.disposed).toBe(true)
		expect(observer.disconnected).toBe(true)
		ws.drop()
		vi.advanceTimersByTime(60000)
		expect(sockets).toHaveLength(1)

		const second = await connected()
		socket().drop()
		const count = sockets.length
		second.unmount()
		vi.advanceTimersByTime(60000)
		expect(sockets).toHaveLength(count)
	})
})
