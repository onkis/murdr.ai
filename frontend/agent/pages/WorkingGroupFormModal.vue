<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.flex.items-start.justify-between.gap-x-2
			.font-display.text-lg.font-semibold.text-murdr-bone
				| {{ group ? "Edit Working Group" : "New Working Group" }}
			XCircleClose(@click="close")

		FormInput(
			name="workingGroupName"
			v-model="name"
			label="Name"
			placeholder="Research Squad"
		)
		.flex.flex-col.gap-y-1
			label.text-sm.font-medium.text-murdr-muted(for="workingGroupDescription") Description
			textarea#workingGroupDescription.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.text-sm(
				v-model="description"
				rows="3"
				placeholder="What this group is for"
			)

		.flex.gap-x-2
			TgButton.flex-1(type="standard" @click="close")
				span Cancel
			TgButton.flex-1(
				type="primary"
				:disabled="!name.trim()"
				@click="confirm"
			)
				span Save
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import FormInput from "../components/FormInput.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"

export default {
	components: { ModalWrapper, FormInput, TgButton, XCircleClose },
	props: {
		// null when creating a new group.
		group: { type: Object, default: null }
	},
	emits: ["confirmed", "closed"],
	data () {
		return {
			open: true,
			name: this.group?.name || "",
			description: this.group?.description || ""
		}
	},
	methods: {
		confirm () {
			this.$emit("confirmed", { name: this.name.trim(), description: this.description.trim() })
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
