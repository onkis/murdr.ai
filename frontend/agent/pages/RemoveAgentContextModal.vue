<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-3
		.flex.items-start.justify-between.gap-x-3
			.flex.flex-col(class="gap-y-0.5")
				.font-display.text-lg.font-semibold.text-murdr-bone
					| Remove from Agents
				.text-xs.text-murdr-muted
					| Detaches the content from the agents you pick. The entry itself is kept.
			XCircleClose(
				@click="close"
			)

		.flex.items-center.border.border-murdr-border.bg-murdr-night.rounded-xl(class="gap-x-2.5 p-2.5")
			DocumentIcon.w-5.h-5.text-murdr-muted.flex-none
			.flex-auto.min-w-0.flex.flex-col
				.text-sm.font-semibold.text-murdr-bone.truncate
					| {{ context.name }}
				.text-xs.font-mono.text-murdr-subtle.truncate
					| {{ context.slug }}
			span.inline-flex.items-center.rounded-full.text-xs.font-bold.flex-none(
				class="px-2.5 py-0.5"
				:class="typeBadgeClass"
			)
				| {{ typeLabel }}

		.flex.items-center.justify-between.h-5
			.text-xs.font-bold.tracking-wider.text-murdr-muted.uppercase
				| Assigned to {{ agents.length }} {{ agents.length === 1 ? "agent" : "agents" }}
			.text-sm.font-medium.text-murdr-danger-ink.rounded.cursor-pointer.select-none(
				v-if="agents.length > 0 && markedIds.length < agents.length"
				@click="selectAll"
				class="px-1.5 py-0.5 hover:bg-murdr-danger-wash transition-colors"
			) Select all

		.rounded-xl.border.border-murdr-border.bg-murdr-night.overflow-y-auto.thin-scrollbar(style="max-height: 20rem")
			.flex.items-center.gap-x-2.border-b.border-murdr-border.cursor-pointer(
				v-for="agent in agents"
				:key="agent.id"
				class="p-2.5 last:border-b-0 transition-colors"
				:class="isMarked(agent.id) ? 'bg-murdr-danger-wash/60' : 'hover:bg-murdr-active/50'"
				@click="toggleAgent(agent.id)"
			)
				MinusCircleIcon.w-5.h-5.flex-none(
					:class="isMarked(agent.id) ? 'text-murdr-danger-ink' : 'text-murdr-border-strong'"
				)
				.flex-auto.min-w-0
					.text-sm.font-medium.text-murdr-bone.truncate
						| {{ agent.name || "Unnamed agent" }}
					.text-xs.text-murdr-muted.truncate
						| {{ agentMeta(agent) }}
				.text-xs.font-bold.text-murdr-danger-ink.uppercase.tracking-wide.flex-none(
					v-if="isMarked(agent.id)"
				) Removing

		.flex.items-start.gap-x-2.bg-murdr-danger-wash.border.rounded-xl(class="px-3 py-2.5 border-red-500/40")
			ExclamationTriangleIcon.w-4.h-4.text-murdr-danger-ink.flex-none(class="mt-0.5")
			.text-xs.text-murdr-danger-ink
				| {{ summary }}

		.mt-1.flex.items-center.gap-x-2
			TgButton.w-full(
				type="standard"
				@click="close"
			)
				span Cancel
			TgButton.w-full(
				type="danger"
				@click="handleConfirm"
				:disabled="submitting || markedIds.length === 0"
			)
				span Remove{{ markedIds.length ? ` (${markedIds.length})` : "" }}
</template>

<script>
import { DocumentIcon, MinusCircleIcon, ExclamationTriangleIcon } from "@heroicons/vue/20/solid"

import ModalWrapper from "../components/ModalWrapper.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"

const aw = window.aw

// Mirrors model.AgentContextTypeSkill / model.AgentContextTypeSystemPrompt in
// pkg/model/agentcontext.go.
const TYPE_LABEL = {
	skill: "Skill",
	system_prompt: "Core Instructions"
}

const TYPE_BADGE_CLASS = {
	skill: "bg-murdr-teal-wash text-murdr-teal-ink",
	system_prompt: "bg-murdr-violet-wash text-murdr-violet-ink"
}

// Mirrors STATUS_KEY_BY_CODE in AgentContextDetailPage.vue / agentsManagementPage.vue
// — index is the numeric status GET /api/openhands/agent-context returns per assigned agent.
const STATUS_KEY_BY_CODE = ["notfound", "starting", "running", "errored", "deleting", "terminated", "deactivated"]

export default {
	components: {
		DocumentIcon,
		MinusCircleIcon,
		ExclamationTriangleIcon,
		ModalWrapper,
		TgButton,
		XCircleClose
	},
	props: {
		context: {
			type: Object,
			required: true
		}
	},
	emits: ["removed", "closed"],
	data () {
		return {
			open: true,
			submitting: false,
			// Ids checked off for removal. Starts empty — this is a destructive
			// action, so nothing is pre-marked.
			markedIds: []
		}
	},
	computed: {
		agents () {
			return this.context.assignedAgents || this.context.assigned_agents || []
		},
		typeLabel () {
			return TYPE_LABEL[this.context.type] || this.context.type
		},
		typeBadgeClass () {
			return TYPE_BADGE_CLASS[this.context.type] || "bg-murdr-active text-murdr-muted"
		},
		// Skills are written to an agent's sandbox and only cleaned up on that
		// agent's next sync (see BulkRemoveAgentContextFromAgentConfigs in
		// pkg/handlers/agentcontext.go); a system_prompt context is just read
		// fresh on every request, so there's no sandbox file to wait on.
		summary () {
			const count = this.markedIds.length
			if (this.context.type === "skill") {
				return `${count} of ${this.agents.length} assignments will be removed. Running sandboxes drop the skill on their next sync — they aren't restarted.`
			}
			return `${count} of ${this.agents.length} assignments will be removed. Agents stop receiving these instructions on their next request.`
		}
	},
	methods: {
		isMarked (agentId) {
			return this.markedIds.includes(agentId)
		},
		toggleAgent (agentId) {
			this.markedIds = this.isMarked(agentId)
				? this.markedIds.filter(id => id !== agentId)
				: [...this.markedIds, agentId]
		},
		selectAll () {
			this.markedIds = this.agents.map(a => a.id)
		},
		agentMeta (agent) {
			const model = (agent.model || "").split("/").pop()
			const status = STATUS_KEY_BY_CODE[agent.status] || "unknown"
			return [model, status].filter(Boolean).join(" · ")
		},
		async handleConfirm () {
			if (this.markedIds.length === 0 || this.submitting) {
				return
			}

			this.submitting = true
			const [err] = await aw(this.$http.post("/api/openhands/agent-context/bulk-remove-from-agents", {
				agent_context_id: this.context.id,
				agent_config_ids: this.markedIds
			}, { loading: 250 }))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to remove agent context")
				return
			}

			AlertManager.success(`Removed from ${this.markedIds.length} agent(s)`)
			this.open = false
			await this.$wait(500)
			this.$emit("removed", this.markedIds)
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
