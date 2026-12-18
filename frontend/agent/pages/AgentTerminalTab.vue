<template lang="pug">
//- An interactive shell in the agent's sandbox. The shell lives in the
//- sandbox: closing this tab or the page leaves it running, and coming back
//- attaches to it again.
//- The black wrapper carries the padding. The host must have none: xterm
//- measures the host to size itself, and a click in a padded edge would miss it.
//- isolate: xterm stacks its layers with z-index; without it they would paint
//- over the page's dialog backdrops.
.flex-auto.min-w-0.min-h-0.flex.flex-col.bg-murdr-night.p-2.relative.isolate
	.flex-auto.min-w-0.min-h-0(
		ref="host"
		data-terminal-host
	)
	.absolute.inset-0.flex.flex-col.items-center.justify-center.gap-y-3.text-center.px-6(
		v-if="overlay"
		data-terminal-overlay
		class="bg-murdr-night/85"
	)
		.text-sm.text-murdr-bone.max-w-md {{ overlay.text }}
		button.rounded-lg.border.border-murdr-border-strong.bg-murdr-feather.px-3.text-sm.font-medium.text-murdr-bone(
			v-if="overlay.button"
			type="button"
			class="py-1.5 hover:bg-murdr-active"
			@click="handleRestart"
		) {{ overlay.button }}
</template>

<script>
import { markRaw, nextTick } from "vue"
import { Terminal } from "@xterm/xterm"
import { FitAddon } from "@xterm/addon-fit"
import "@xterm/xterm/css/xterm.css"

// How long to wait before each new attempt after the connection dropped; the
// last value repeats.
export const RECONNECT_DELAYS_MS = [1000, 2000, 5000, 10000]
export const RESIZE_DEBOUNCE_MS = 100

const SOCKET_OPEN = 1

const OVERLAYS = {
	connecting: { text: "Connecting…" },
	reconnecting: { text: "Connection lost. Reconnecting…" },
	exited: { text: "The shell exited.", button: "New shell" },
	displaced: { text: "This terminal was opened in another window.", button: "Use it here" },
	unsupported: { text: "This agent's sandbox was created before the terminal existed. Recreate the agent to use it." },
	not_running: { text: "This agent has no running sandbox.", button: "Retry" }
}

// The terminal socket is on the page's own origin, so the session cookie
// goes with it.
export function terminalSocketURL (location, agentId, cols, rows) {
	const scheme = location.protocol === "https:" ? "wss:" : "ws:"
	return `${scheme}//${location.host}/api/openhands/agents/${agentId}/terminal?cols=${cols}&rows=${rows}`
}

export default {
	name: "AgentTerminalTab",
	props: {
		agentId: { type: String, required: true },
		// Whether the tab is the visible one. A hidden tab has no size.
		active: { type: Boolean, default: false }
	},
	data () {
		return {
			// connecting | open | reconnecting | exited | displaced | unsupported | not_running
			state: "connecting"
		}
	},
	computed: {
		overlay () {
			return OVERLAYS[this.state] || null
		}
	},
	watch: {
		agentId () {
			this._closeSocket()
			this.term.reset()
			this.state = "connecting"
			this.attempt = 0
			if (this.sized) {
				this._connect()
			}
		},
		active (isActive) {
			if (!isActive) { return }
			// The pane was display:none until now; wait for it to have a size.
			nextTick(() => {
				if (this.unmounted || !this.active) { return }
				this._fit()
				this._sendResize()
				this.term.focus()
			})
		}
	},
	created () {
		// Not reactive: Vue must not wrap xterm, the socket or the observer.
		this.term = null
		this.fitAddon = null
		this.observer = null
		this.socket = null
		this.reconnectTimer = null
		this.resizeTimer = null
		this.attempt = 0
		// sized: the host has had a real size, so cols and rows mean something.
		this.sized = false
		// accepting: keystrokes go to the shell. False while scrollback is
		// being written, see _handleBytes.
		this.accepting = false
		this.replayLeft = 0
		this.lastSent = ""
		this.unmounted = false
	},
	mounted () {
		this.term = markRaw(new Terminal({
			cursorBlink: true,
			fontFamily: "'JetBrains Mono', Menlo, Monaco, 'Courier New', monospace",
			fontSize: 13,
			scrollback: 5000,
			theme: {
				background: "#0E0F13",
				foreground: "#EDEBE6",
				cursor: "#3FB8AF",
				selectionBackground: "#2A2550"
			}
		}))
		this.fitAddon = markRaw(new FitAddon())
		this.term.loadAddon(this.fitAddon)
		this.term.open(this.$refs.host)
		this.term.onData(data => this._sendInput(new TextEncoder().encode(data)))
		// Binary input (some mouse reports) arrives as one character per byte.
		this.term.onBinary(data => this._sendInput(Uint8Array.from(data, ch => ch.charCodeAt(0))))

		this.observer = markRaw(new ResizeObserver(entries => this._handleHostResize(entries)))
		this.observer.observe(this.$refs.host)
	},
	beforeUnmount () {
		this.unmounted = true
		clearTimeout(this.resizeTimer)
		this._closeSocket()
		if (this.observer) {
			this.observer.disconnect()
		}
		if (this.term) {
			this.term.dispose()
		}
	},
	methods: {
		handleRestart () {
			this._closeSocket()
			this.attempt = 0
			this.state = "connecting"
			this._connect()
		},

		_fit () {
			try {
				this.fitAddon.fit()
			} catch (err) {
				// xterm throws when it is asked to fit before it has rendered.
			}
		},

		_handleHostResize (entries) {
			const rect = entries.length ? entries[entries.length - 1].contentRect : null
			// A hidden tab reports 0 by 0. Fitting to that would tell the shell
			// its window is gone.
			if (!this.active || !rect || !rect.width || !rect.height) { return }
			this._fit()
			if (!this.sized) {
				this.sized = true
				this._connect()
				return
			}
			clearTimeout(this.resizeTimer)
			this.resizeTimer = setTimeout(() => this._sendResize({ onlyIfChanged: true }), RESIZE_DEBOUNCE_MS)
		},

		_connect () {
			clearTimeout(this.reconnectTimer)
			this.reconnectTimer = null
			this.accepting = false
			this.replayLeft = 0
			this.lastSent = ""

			const socket = markRaw(new WebSocket(terminalSocketURL(window.location, this.agentId, this.term.cols, this.term.rows)))
			socket.binaryType = "arraybuffer"
			this.socket = socket
			// ended: the server said why the terminal is over; do not reconnect.
			let ended = false

			socket.onmessage = (event) => {
				if (this.socket !== socket) { return }
				if (typeof event.data !== "string") {
					this._handleBytes(socket, new Uint8Array(event.data))
					return
				}
				let message = null
				try {
					message = JSON.parse(event.data)
				} catch (err) {
					return
				}
				if (message.type === "replay") {
					this.attempt = 0
					this.state = "open"
					// The scrollback redraws what an earlier connection showed.
					this.term.reset()
					this.replayLeft = Number(message.bytes) || 0
					if (!this.replayLeft) {
						this._replayDone(socket)
					}
				} else if (message.type === "exit") {
					ended = true
					this.accepting = false
					this.state = "exited"
				} else if (message.type === "error") {
					ended = true
					this.accepting = false
					this.state = OVERLAYS[message.code] ? message.code : "exited"
				}
			}

			socket.onclose = () => {
				if (this.socket !== socket) { return }
				this.socket = null
				this.accepting = false
				if (ended || this.unmounted) { return }
				this.state = "reconnecting"
				const delay = RECONNECT_DELAYS_MS[Math.min(this.attempt, RECONNECT_DELAYS_MS.length - 1)]
				this.attempt++
				this.reconnectTimer = setTimeout(() => this._connect(), delay)
			}
		},

		// _handleBytes writes terminal output. While the scrollback is being
		// written, keystrokes are held back: xterm answers the status queries
		// that programs printed in the past, and those answers would be typed
		// into the shell.
		_handleBytes (socket, bytes) {
			if (!this.replayLeft) {
				this.term.write(bytes)
				return
			}
			this.replayLeft = Math.max(0, this.replayLeft - bytes.length)
			if (this.replayLeft) {
				this.term.write(bytes)
				return
			}
			this.term.write(bytes, () => this._replayDone(socket))
		},

		_replayDone (socket) {
			if (this.socket !== socket || this.state !== "open") { return }
			this.accepting = true
			// The shell may have been left at another window's size. This also
			// makes a full-screen program redraw.
			this._sendResize()
			if (this.active) {
				this.term.focus()
			}
		},

		_sendInput (bytes) {
			if (!this.accepting || !this.socket || this.socket.readyState !== SOCKET_OPEN) { return }
			this.socket.send(bytes)
		},

		_sendResize ({ onlyIfChanged = false } = {}) {
			if (!this.accepting || !this.socket || this.socket.readyState !== SOCKET_OPEN) { return }
			const { cols, rows } = this.term
			if (!cols || !rows) { return }
			const size = `${cols}x${rows}`
			if (onlyIfChanged && size === this.lastSent) { return }
			this.lastSent = size
			this.socket.send(JSON.stringify({ type: "resize", cols, rows }))
		},

		_closeSocket () {
			clearTimeout(this.reconnectTimer)
			this.reconnectTimer = null
			const socket = this.socket
			this.socket = null
			this.accepting = false
			if (socket) {
				socket.close()
			}
		}
	}
}
</script>
