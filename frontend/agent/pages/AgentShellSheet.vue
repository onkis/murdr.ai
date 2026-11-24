<template lang="pug">
Transition(
	enter-from-class="translate-y-full"
	leave-to-class="translate-y-full"
	enter-active-class="transition-transform duration-200 ease-out"
	leave-active-class="transition-transform duration-200 ease-in"
)
	#AgentShellSheet.absolute.inset-x-0.bottom-0.z-30.ml-72.flex.flex-col.gap-y-3.bg-white.border-t.border-gray-200.rounded-t-2xl.shadow-2xl.p-6(
		v-if="open"
		class="max-h-[70vh]"
		@keydown.esc="$emit('close')"
	)
		.flex.items-center.justify-between
			.text-gray-800.text-lg.font-semibold Run Shell Command
			button.text-gray-400(
				type="button"
				class="hover:text-gray-600"
				aria-label="Close"
				@click="$emit('close')"
			)
				XMarkIcon.w-5.h-5
		.text-xs.text-gray-500
			| Runs one command in this agent's container and shows the output when it finishes.
			| Commands time out after 5 minutes. Runs are not saved.

		form.flex.items-center.gap-x-3(@submit.prevent="runCommand")
			input.shell-command-input.flex-auto.rounded-md.border.border-gray-300.px-3.py-2.text-sm.font-mono(
				ref="commandInput"
				v-model="command"
				type="text"
				placeholder="e.g. npm install -g some-cli"
				autocomplete="off"
				spellcheck="false"
				:disabled="running"
			)
			TgButton(
				type="primary"
				:disabled="!canRun"
			)
				span {{ running ? 'Running…' : 'Run' }}

		.shell-error.text-sm.text-red-700(v-if="error") {{ error }}

		.flex.flex-col.gap-y-3.min-h-0.overflow-y-auto(v-if="result")
			.flex.items-center.gap-x-2.text-sm
				span.font-medium.text-gray-700 Exit code
				span.shell-exit-code.font-mono.px-2.rounded-full(
					class="py-0.5"
					:class="result.exit_code === 0 ? 'bg-green-50 text-green-700' : 'bg-red-50 text-red-700'"
				) {{ result.exit_code }}
			div
				.text-xs.font-medium.text-gray-500.mb-1
					| stdout
					span(v-if="result.stdout_truncated")  (showing the last 64 KB)
				pre.shell-stdout.text-xs.font-mono.bg-slate-900.text-slate-100.rounded-md.p-3.whitespace-pre-wrap.break-all.max-h-64.overflow-y-auto {{ result.stdout || '(empty)' }}
			div
				.text-xs.font-medium.text-gray-500.mb-1
					| stderr
					span(v-if="result.stderr_truncated")  (showing the last 64 KB)
				pre.shell-stderr.text-xs.font-mono.bg-slate-900.text-red-200.rounded-md.p-3.whitespace-pre-wrap.break-all.max-h-64.overflow-y-auto {{ result.stderr || '(empty)' }}
</template>

<script>
import { nextTick } from "vue"
import { XMarkIcon } from "@heroicons/vue/24/outline"

// AgentShellSheet runs one shell command in the agent's Blaxel container.
// The result is kept only in component state; nothing is stored server-side.
export default {

	components: {
		XMarkIcon
	},

	props: {
		agentId: {
			type: String,
			required: true
		},
		open: {
			type: Boolean,
			default: false
		}
	},

	emits: ["close"],

	data () {
		return {
			command: "",
			running: false,
			result: null,
			error: null
		}
	},

	computed: {
		canRun () {
			return !this.running && !!this.command.trim()
		}
	},

	watch: {
		open (isOpen) {
			if (isOpen) { nextTick(() => this.$refs.commandInput?.focus()) }
		},
		// A result belongs to one agent's container; clear it on agent switch.
		agentId () {
			this.result = null
			this.error = null
		}
	},

	methods: {
		async runCommand () {
			if (!this.canRun) { return }
			const agentId = this.agentId
			this.running = true
			this.result = null
			this.error = null
			try {
				const res = await this.$http.post(`/api/openhands/agents/${agentId}/shell`, { command: this.command })
				if (agentId === this.agentId) { this.result = res.data }
			} catch (err) {
				if (agentId === this.agentId) {
					this.error = (typeof err.response?.data === "string" && err.response.data) ||
						"Failed to run command"
				}
			} finally {
				this.running = false
			}
		}
	}
}
</script>
