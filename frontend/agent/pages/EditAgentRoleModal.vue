<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-lg"
)
	.flex.flex-col.gap-y-4
		.flex.items-start.justify-between.gap-x-2
			div
				.font-display.text-lg.font-semibold.text-murdr-bone Edit Role
				.text-xs.text-murdr-muted(class="mt-0.5") {{ member.agent_name }}
			XCircleClose(@click="close")

		FormInput(
			name="agentRoleName"
			v-model="roleName"
			label="Role name"
			placeholder="e.g. Researcher"
		)
		.text-xs.font-mono(:class="roleName.length > NAME_MAX ? 'text-murdr-danger-ink' : 'text-murdr-subtle'")
			| {{ roleName.length }} / {{ NAME_MAX }}

		.flex.flex-col.gap-y-1
			label.text-sm.font-medium.text-murdr-muted(for="agentRoleDescription") Description
			textarea#agentRoleDescription.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.text-sm(
				v-model="roleDescription"
				rows="5"
				placeholder="What this agent does and when the lead should hand it work"
			)
			.text-xs.font-mono(:class="roleDescription.length > DESCRIPTION_MAX ? 'text-murdr-danger-ink' : 'text-murdr-subtle'")
				| {{ roleDescription.length }} / {{ DESCRIPTION_MAX }}

		.flex.gap-x-2
			TgButton.flex-1(type="standard" @click="close")
				span Cancel
			TgButton.flex-1(
				type="primary"
				:disabled="tooLong"
				@click="$emit('confirmed', { role_name: roleName.trim(), role_description: roleDescription.trim() })"
			)
				span Save
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import FormInput from "../components/FormInput.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"

// Mirror model.AgentRoleNameMaxLen / AgentRoleDescriptionMaxLen.
const NAME_MAX = 60
const DESCRIPTION_MAX = 1000

export default {
	components: { ModalWrapper, FormInput, TgButton, XCircleClose },
	props: {
		member: { type: Object, required: true }
	},
	emits: ["confirmed", "closed"],
	data () {
		return {
			NAME_MAX,
			DESCRIPTION_MAX,
			open: true,
			roleName: this.member.role_name || "",
			roleDescription: this.member.role_description || ""
		}
	},
	computed: {
		tooLong () {
			return this.roleName.length > NAME_MAX || this.roleDescription.length > DESCRIPTION_MAX
		}
	},
	methods: {
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
