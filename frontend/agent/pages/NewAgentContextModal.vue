<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-lg"
)
	.flex.flex-col.gap-y-4
		.flex.items-center.justify-between
			.font-display.text-lg.font-semibold.text-murdr-bone
				| New Agent Context
			XCircleClose(
				@click="close"
			)

		AgentContextForm(
			ref="form"
			mode="create"
		)

		.mt-1.flex.items-center.gap-x-2
			TgButton.w-full(
				type="standard"
				@click="close"
			)
				span Cancel
			TgButton.w-full(
				type="primary"
				@click="handleCreate"
				:disabled="submitting"
			)
				span Create
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"
import AgentContextForm from "./AgentContextForm.vue"

const aw = window.aw

export default {
	components: {
		ModalWrapper,
		TgButton,
		XCircleClose,
		AgentContextForm
	},
	emits: ["created", "closed"],
	data () {
		return {
			open: true,
			submitting: false
		}
	},
	methods: {
		async handleCreate () {
			const form = this.$refs.form
			if (!form.isValid() || this.submitting) {
				return
			}

			this.submitting = true
			const [err, res] = await aw(this.$http.post(
				"/api/openhands/agent-context",
				form.getPayload(),
				{ loading: 250 }
			))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data
				const friendly = typeof msg === "string" && msg ? msg : "Failed to create agent context"
				if (err?.response?.status === 409) {
					form.setServerError(friendly)
				}
				AlertManager.error(friendly)
				return
			}

			AlertManager.success("Agent context created")
			this.open = false
			await this.$wait(500)
			this.$emit("created", res?.data)
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
