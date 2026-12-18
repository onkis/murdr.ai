<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-6 w-full max-w-4xl"
)
	.flex.flex-col.gap-y-4
		.flex.items-center.justify-between
			.font-display.text-lg.font-semibold.text-murdr-bone
				| Edit Agent Context
			XCircleClose(
				@click="close"
			)

		AgentContextForm(
			ref="form"
			mode="edit"
			:initial="context"
			:content-min-height="320"
			:content-max-height="480"
		)

		.flex.items-center.gap-x-2
			TgButton.w-full(
				type="standard"
				@click="close"
			)
				span Cancel
			TgButton.w-full(
				type="primary"
				@click="handleSave"
				:disabled="submitting"
			)
				span Save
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
	props: {
		context: {
			type: Object,
			required: true
		}
	},
	emits: ["updated", "closed"],
	data () {
		return {
			open: true,
			submitting: false
		}
	},
	methods: {
		async handleSave () {
			const form = this.$refs.form
			if (!form.isValid() || this.submitting) {
				return
			}

			this.submitting = true
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agent-context/${this.context.id}`,
				form.getPayload(),
				{ loading: 250 }
			))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to update agent context")
				return
			}

			AlertManager.success("Agent context updated")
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
