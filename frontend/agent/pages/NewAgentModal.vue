<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.font-display.text-lg.font-semibold.text-murdr-bone
			| New Agent

		AgentForm(
			ref="form"
			mode="create"
		)

		.mt-1.flex.justify-end.gap-x-2
			AppButton(
				type="standard"
				@click="close"
			)
				span Cancel
			AppButton(
				type="primary"
				@click="handleCreate"
				:disabled="submitting"
			)
				span {{ submitting ? "Creating…" : "Create" }}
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

			const payload = form.getPayload()
			this.submitting = true
			const [err, res] = await aw(this.$http.post("/api/openhands/agents", {
				name: payload.name,
				settings: payload.settings
			}, { loading: 250 }))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data || "Failed to create agent"
				AlertManager.error(typeof msg === "string" ? msg : "Failed to create agent")
				return
			}

			AlertManager.success("Agent created")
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
