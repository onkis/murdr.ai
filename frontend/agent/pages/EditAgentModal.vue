<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.text-lg.font-semibold.text-gray-900
			| Edit Agent

		AgentForm(
			ref="form"
			mode="edit"
			:initial="initialFormState"
		)

		.flex.flex-col.gap-y-2
			.flex.items-center.justify-between.gap-x-2
				.text-sm.font-medium.text-gray-700 Credit Limits
				.text-xs.text-gray-400(v-if="isLocked")
					| Locked by your agent admin
			.grid.grid-cols-3.gap-x-3
				div
					label.block.text-xs.text-gray-500.mb-1 Daily
					input.w-full.rounded-md.border.border-gray-300.px-2.text-sm(
						class="py-1.5"
						:class="{ 'bg-gray-50 text-gray-400': isLocked }"
						type="number"
						min="0"
						:readonly="isLocked"
						v-model.number="creditLimits.daily_limit"
					)
				div
					label.block.text-xs.text-gray-500.mb-1 Weekly
					input.w-full.rounded-md.border.border-gray-300.px-2.text-sm(
						class="py-1.5"
						:class="{ 'bg-gray-50 text-gray-400': isLocked }"
						type="number"
						min="0"
						:readonly="isLocked"
						v-model.number="creditLimits.weekly_limit"
					)
					.text-xs.text-gray-300.mt-1 0 = no limit
				div
					label.block.text-xs.text-gray-500.mb-1 Absolute
					input.w-full.rounded-md.border.border-gray-300.px-2.text-sm(
						class="py-1.5"
						:class="{ 'bg-gray-50 text-gray-400': isLocked }"
						type="number"
						min="0"
						:readonly="isLocked"
						v-model.number="creditLimits.absolute_limit"
					)
					.text-xs.text-gray-300.mt-1 0 = no limit

		.mt-1.flex.justify-end.gap-x-2
			TgButton(
				type="secondary"
				@click="close"
			)
				span Cancel
			TgButton(
				type="primary"
				@click="handleSave"
				:disabled="submitting"
			)
				span Save
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import AgentForm from "./AgentForm.vue"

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
		const modelProvider = s.api_key ? "api_key" : "tiga"
		const cl = this.agent.agent_credit_limits || {}
		return {
			open: true,
			submitting: false,
			initialFormState: {
				name: this.agent.name,
				model: s.model,
				modelProvider,
				runner: s.runner,
				apiKey: "",
				baseUrl: s.base_url || ""
			},
			previousProvider: modelProvider,
			creditLimits: {
				daily_limit: cl.daily_limit || 0,
				weekly_limit: cl.weekly_limit || 0,
				absolute_limit: cl.absolute_limit || 0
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
		}
	},
	methods: {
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

			// User flipped from API Key back to Tiga — explicitly tell the
			// backend to wipe the previously stored key.
			const clearAPIKey = this.previousProvider === "api_key" && payload.modelProvider === "tiga"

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
				...(this.isLocked ? {} : { agent_credit_limits: this.creditLimits })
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
