<template lang="pug">
//- Shown at the top of the conversation while a new agent's container is being
//- set up, and when that setup failed. The server reports the current step in
//- agent.setup_stage and the failure in agent.setup_error (GET /agents/:id).
.agent-setup-banner.mx-4.mt-4.rounded-xl.border.px-4.py-3.flex.items-start.gap-x-3(
	v-if="isSettingUp || setupError"
	:class="setupError ? 'border-red-500/40 bg-murdr-danger-wash' : 'border-murdr-amber-ink/40 bg-murdr-amber-wash'"
	role="status"
	aria-live="polite"
)
	template(v-if="setupError")
		ExclamationTriangleIcon.w-5.h-5.flex-none.text-murdr-danger-ink(class="mt-0.5")
		.min-w-0
			.text-sm.font-semibold.text-murdr-danger-ink
				| The agent's container could not be set up
			.setup-error.text-sm.text-murdr-bone.mt-1.break-words
				| {{ setupError }}
			.text-xs.text-murdr-muted.mt-2
				| Fix the problem, then delete this agent and create it again.
	template(v-else)
		ArrowPathIcon.w-5.h-5.flex-none.text-murdr-amber-ink.animate-spin(class="mt-0.5")
		.min-w-0
			.text-sm.font-semibold.text-murdr-amber-ink
				| Setting up the agent's container
			.setup-stage.text-sm.text-murdr-bone.mt-1
				| {{ stageLabel }}…
			.setup-elapsed.text-xs.text-murdr-muted.mt-1(v-if="elapsedLabel")
				| {{ elapsedLabel }} so far. You can send messages as soon as this finishes.
</template>

<script>
import { ArrowPathIcon, ExclamationTriangleIcon } from "@heroicons/vue/24/outline"
import { STATUS } from "./models.js"

// elapsedLabel formats a duration in seconds as "45s" or "2m 05s".
export function elapsedLabel (seconds) {
	if (!Number.isFinite(seconds) || seconds < 0) { return "" }
	const s = Math.floor(seconds)
	if (s < 60) { return `${s}s` }
	return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`
}

export default {
	components: { ArrowPathIcon, ExclamationTriangleIcon },
	props: {
		agent: { type: Object, default: null }
	},
	data () {
		return {
			now: Date.now(),
			timer: null
		}
	},
	computed: {
		isSettingUp () {
			return this.agent?.status === STATUS.STARTING
		},
		// A failed setup leaves the agent ERRORED. Once the agent runs, an old
		// error no longer applies.
		setupError () {
			if (this.isSettingUp || this.agent?.status === STATUS.RUNNING) { return "" }
			return this.agent?.setup_error || ""
		},
		stageLabel () {
			return this.agent?.setup_stage || "Starting the container"
		},
		elapsedLabel () {
			const started = Date.parse(this.agent?.created_at || "")
			if (Number.isNaN(started)) { return "" }
			return elapsedLabel((this.now - started) / 1000)
		}
	},
	watch: {
		isSettingUp: {
			immediate: true,
			handler (settingUp) {
				if (settingUp) { this.startTimer() } else { this.stopTimer() }
			}
		}
	},
	beforeUnmount () {
		this.stopTimer()
	},
	methods: {
		startTimer () {
			if (this.timer) { return }
			this.now = Date.now()
			this.timer = setInterval(() => { this.now = Date.now() }, 1000)
		},
		stopTimer () {
			if (this.timer) {
				clearInterval(this.timer)
				this.timer = null
			}
		}
	}
}
</script>
