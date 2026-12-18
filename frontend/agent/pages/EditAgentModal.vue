<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.font-display.text-lg.font-semibold.text-murdr-bone
			| Edit Agent

		AgentForm(
			ref="form"
			mode="edit"
			:initial="initialFormState"
		)

		.flex.flex-col.gap-y-2
			.flex.items-center.justify-between.gap-x-2
				.text-sm.font-medium.text-murdr-bone Spending Limits (USD)
				.text-xs.text-murdr-muted(v-if="isLocked")
					| Locked by your agent admin
			.grid.grid-cols-3.gap-x-3
				div
					label.block.text-xs.text-murdr-muted.mb-1 Daily
					.relative
						span.pointer-events-none.absolute.inset-y-0.left-0.flex.items-center.pl-2.text-sm(
							:class="isLocked ? 'text-murdr-subtle' : 'text-murdr-muted'"
						) $
						input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.pl-5.pr-2.text-sm(
							class="py-1.5"
							:class="{ 'opacity-60 text-murdr-subtle': isLocked }"
							type="text"
							inputmode="decimal"
							:readonly="isLocked"
							:value="creditLimitInputs.daily_limit"
							@keydown="onDollarKeydown"
							@input="onLimitInput('daily_limit', $event)"
						)
					.text-xs.text-murdr-subtle.mt-1.font-mono
						| {{ limitCredits.daily_limit > 0 ? `${formatCreditsCount(limitCredits.daily_limit)} credits` : "0 = $35 default" }}
				div
					label.block.text-xs.text-murdr-muted.mb-1 Weekly
					.relative
						span.pointer-events-none.absolute.inset-y-0.left-0.flex.items-center.pl-2.text-sm(
							:class="isLocked ? 'text-murdr-subtle' : 'text-murdr-muted'"
						) $
						input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.pl-5.pr-2.text-sm(
							class="py-1.5"
							:class="{ 'opacity-60 text-murdr-subtle': isLocked }"
							type="text"
							inputmode="decimal"
							:readonly="isLocked"
							:value="creditLimitInputs.weekly_limit"
							@keydown="onDollarKeydown"
							@input="onLimitInput('weekly_limit', $event)"
						)
					.text-xs.text-murdr-subtle.mt-1.font-mono
						| {{ limitCredits.weekly_limit > 0 ? `${formatCreditsCount(limitCredits.weekly_limit)} credits` : "0 = no limit" }}
				div
					label.block.text-xs.text-murdr-muted.mb-1 Lifetime
					.relative
						span.pointer-events-none.absolute.inset-y-0.left-0.flex.items-center.pl-2.text-sm(
							:class="isLocked ? 'text-murdr-subtle' : 'text-murdr-muted'"
						) $
						input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.pl-5.pr-2.text-sm(
							class="py-1.5"
							:class="{ 'opacity-60 text-murdr-subtle': isLocked }"
							type="text"
							inputmode="decimal"
							:readonly="isLocked"
							:value="creditLimitInputs.absolute_limit"
							@keydown="onDollarKeydown"
							@input="onLimitInput('absolute_limit', $event)"
						)
					.text-xs.text-murdr-subtle.mt-1.font-mono
						| {{ limitCredits.absolute_limit > 0 ? `${formatCreditsCount(limitCredits.absolute_limit)} credits` : "0 = no limit" }}

		.mt-1.flex.justify-end.gap-x-2
			AppButton(
				type="secondary"
				@click="close"
			)
				span Cancel
			AppButton(
				type="primary"
				@click="handleSave"
				:disabled="submitting"
			)
				span Save
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import AgentForm from "./AgentForm.vue"
import {
	formatCreditsCount,
	formatDollarInput,
	onDollarKeydown,
	parseDollarInput,
	sanitizeDollarInput
} from "./credits.js"

const aw = window.aw

export default {
	components: {
		ModalWrapper,
		AgentForm
	},
	props: {
		agent: {
			type: Object,
			required: true
		}
	},
	emits: ["updated", "closed"],
	data () {
		const s = this.agent.settings || {}
		// Provider derives from whether the saved settings include a key.
		// We never round-trip the actual key through the form; AgentForm starts
		// blank with the "leave blank to keep" placeholder, so saving without
		// touching the field preserves the stored value on the backend.
		const modelProvider = s.api_key ? "api_key" : "murdr"
		const cl = this.agent.agent_credit_limits || {}
		const dailyCredits = cl.daily_limit_enabled ? (Number(cl.daily_limit) || 0) : 0
		const weeklyCredits = cl.weekly_limit_enabled ? (Number(cl.weekly_limit) || 0) : 0
		const absoluteCredits = cl.absolute_limit_enabled ? (Number(cl.absolute_limit) || 0) : 0
		return {
			open: true,
			submitting: false,
			initialFormState: {
				name: this.agent.name,
				model: s.model,
				modelProvider,
				apiKey: "",
				baseUrl: s.base_url || ""
			},
			previousProvider: modelProvider,
			creditLimitInputs: {
				daily_limit: formatDollarInput(dailyCredits),
				weekly_limit: formatDollarInput(weeklyCredits),
				absolute_limit: formatDollarInput(absoluteCredits)
			},
			touchedLimits: {
				daily_limit: false,
				weekly_limit: false,
				absolute_limit: false
			},
			isAgentAdmin: !!window.CurrentUser?.role?.permissions?.is_agent_admin,
			lockedByAdmin: !!cl.is_credit_limit_locked_by_admin
		}
	},
	computed: {
		// An agent admin can still edit a locked agent's own limits (they're
		// the one who locked it); only a non-admin owner is blocked.
		isLocked () {
			return this.lockedByAdmin && !this.isAgentAdmin
		},
		limitCredits () {
			return {
				daily_limit: parseDollarInput(this.creditLimitInputs.daily_limit),
				weekly_limit: parseDollarInput(this.creditLimitInputs.weekly_limit),
				absolute_limit: parseDollarInput(this.creditLimitInputs.absolute_limit)
			}
		}
	},
	methods: {
		formatCreditsCount,
		onDollarKeydown,
		onLimitInput (field, event) {
			if (this.isLocked) { return }
			const sanitized = sanitizeDollarInput(event.target.value)
			this.creditLimitInputs[field] = sanitized
			this.touchedLimits[field] = true
			event.target.value = sanitized
		},
		_buildCreditLimitsPayload () {
			const prev = this.agent.agent_credit_limits || {}
			const next = { ...prev }
			const pairs = [
				["daily_limit", "daily_limit_enabled"],
				["weekly_limit", "weekly_limit_enabled"],
				["absolute_limit", "absolute_limit_enabled"]
			]
			for (const [key, enabledKey] of pairs) {
				if (this.touchedLimits[key]) {
					const credits = this.limitCredits[key]
					next[key] = credits
					next[enabledKey] = credits > 0
				}
			}
			return next
		},
		async handleSave () {
			const form = this.$refs.form
			if (!form.isValid() || this.submitting) {
				return
			}

			const payload = form.getPayload()

			// Preserve sandbox/lifecycle fields by merging onto the existing
			// settings; the backend also defends SandboxName, but sending
			// what we already know keeps the UI in sync if the request
			// races with a status change.
			const merged = { ...(this.agent.settings || {}), ...payload.settings }

			// User flipped from API Key back to murdr.ai — explicitly tell the
			// backend to wipe the previously stored key.
			const clearAPIKey = this.previousProvider === "api_key" && payload.modelProvider === "murdr"

			if (clearAPIKey) {
				delete merged.api_key
				delete merged.base_url
			}

			this.submitting = true
			const [err, res] = await aw(this.$http.put(`/api/openhands/agents/${this.agent.id}`, {
				name: payload.name,
				settings: merged,
				clear_api_key: clearAPIKey,
				// Locked agents keep their existing limits — the backend
				// would reject a non-admin's agent_credit_limits anyway, but
				// omitting it here skips the round trip to the 403 path.
				...(this.isLocked ? {} : { agent_credit_limits: this._buildCreditLimitsPayload() })
			}, { loading: 250 }))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data || "Failed to update agent"
				AlertManager.error(typeof msg === "string" ? msg : "Failed to update agent")
				return
			}

			AlertManager.success("Agent updated")
			this.open = false
			await this.$wait(500)
			this.$emit("updated", res?.data)
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
