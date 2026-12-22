<template lang="pug">
//- Customize tab card: platform access. With it on, the agent gets tools to
//- create agents and working groups, acting with its owner's rights. Only an
//- agent admin can change it; everyone else sees the current state.
#PlatformAccessCard.agent-tab-card.w-full.max-w-5xl.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6
	.flex.items-start.justify-between.gap-x-6
		div
			.font-display.text-base.font-semibold.text-murdr-bone Platform access
			.text-sm.text-murdr-muted.mt-1
				| Lets this agent create other agents and set up working groups when asked. It acts with its
				| owner's permissions: new agents belong to the owner, and working groups need the owner to be
				| an agent admin. It cannot delete anything or change settings, secrets or credit limits.
		ToggleSwitch.flex-none.mt-1(
			v-if="canEdit"
			:key="toggleKey"
			:model-value="enabled"
			:is-enabled="!saving"
			@toggle-changed="save"
		)
		.platform-access-state.text-sm.font-medium.flex-none.mt-1(
			v-else
			:class="enabled ? 'text-murdr-teal-ink' : 'text-murdr-muted'"
		) {{ enabled ? "On" : "Off" }}
	.platform-access-hint.text-xs.text-murdr-subtle.mt-3(v-if="!canEdit")
		| Only an agent admin can change this.
	.platform-access-created-by.text-xs.text-murdr-subtle.mt-3(v-if="createdByAgentName")
		| This agent was created by the agent {{ createdByAgentName }}.
</template>

<script>
import ToggleSwitch from "../components/ToggleSwitch.vue"

export default {

	name: "AgentPlatformAccessCard",

	components: { ToggleSwitch },

	props: {
		agentId: {
			type: String,
			required: true
		},
		// The stored setting (agent.settings.platform_access).
		enabled: {
			type: Boolean,
			default: false
		},
		// Agent admins only; the server enforces it.
		canEdit: {
			type: Boolean,
			default: false
		},
		createdByAgentName: {
			type: String,
			default: ""
		}
	},

	// changed: the server saved the new value (true or false).
	emits: ["changed"],

	data () {
		return {
			saving: false,
			// Bumped after a failed save: the switch has already moved on its
			// own, and a new one starts from the stored value again.
			toggleKey: 0
		}
	},

	methods: {
		async save (value) {
			if (this.saving || value === this.enabled) { return }
			this.saving = true
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agentId}/platform-access`,
				{ enabled: value }
			))
			this.saving = false
			if (err) {
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to update platform access")
				this.toggleKey++
				return
			}
			this.$emit("changed", !!res?.data?.platform_access)
			AlertManager.success(value ? "Platform access is on. It applies from the agent's next message." : "Platform access is off")
		}
	}
}
</script>
