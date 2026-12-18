<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.flex.items-start.justify-between.gap-x-2
			div
				.font-display.text-lg.font-semibold.text-murdr-bone Add Agent
				.text-xs.text-murdr-muted(class="mt-0.5")
					| {{ group.name }} &middot; new members start off
			XCircleClose(@click="close")

		.text-sm.text-murdr-muted(v-if="!agents.length")
			| Every agent is already in a working group.
		SelectDropdown(
			v-else
			v-model="agentId"
			:options="agents"
			value-field="id"
			label-field="name"
			placeholder="Choose an agent"
			:searchable="true"
			:use-fixed="true"
		)

		.flex.flex-col.gap-y-2
			label.flex.items-center.gap-x-2.text-sm(
				:class="hasLead ? 'text-murdr-subtle cursor-not-allowed' : 'text-murdr-bone cursor-pointer'"
				:title="hasLead ? 'This group already has a lead' : ''"
			)
				input(type="radio" value="lead" v-model="role" :disabled="hasLead")
				span Lead &mdash; talks to the user and delegates
			label.flex.items-center.gap-x-2.text-sm.text-murdr-bone.cursor-pointer
				input(type="radio" value="specialist" v-model="role")
				span Specialist &mdash; takes tasks from the lead

		.flex.gap-x-2
			TgButton.flex-1(type="standard" @click="close")
				span Cancel
			TgButton.flex-1(
				type="primary"
				:disabled="!agentId"
				@click="$emit('confirmed', { agent_id: agentId, role })"
			)
				span Add
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"
import SelectDropdown from "../components/SelectDropdown.vue"

export default {
	components: { ModalWrapper, TgButton, XCircleClose, SelectDropdown },
	props: {
		group: { type: Object, required: true },
		// Agents not yet in any group.
		agents: { type: Array, required: true }
	},
	emits: ["confirmed", "closed"],
	data () {
		return {
			open: true,
			agentId: null,
			role: "specialist"
		}
	},
	computed: {
		hasLead () {
			return this.group.members.some(m => m.role === "lead")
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
