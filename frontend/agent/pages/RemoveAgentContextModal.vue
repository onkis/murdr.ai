<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-3
		.flex.items-start.justify-between.gap-x-3
			.flex.flex-col(class="gap-y-0.5")
				.text-lg.font-semibold.text-gray-900
					| Remove from Agents
				.text-xs.text-gray-500
					| Detaches the content from the agents you pick. The entry itself is kept.
			XCircleClose(
				@click="close"
			)

		//- Context being removed — same summary card AssignAgentContextModal implicitly targets via context.name.
		.flex.items-center.border.border-gray-200.bg-gray-50.rounded-md(class="gap-x-2.5 p-2.5")
			DocumentIcon.w-5.h-5.text-gray-500.flex-none
			.flex-auto.min-w-0.flex.flex-col
				.text-sm.font-semibold.text-gray-800.truncate
					| {{ context.name }}
				.text-xs.text-gray-400.truncate(style="font-family:ui-monospace,Menlo,monospace")
					| {{ context.slug }}
			span.inline-flex.items-center.rounded-full.text-xs.font-semibold.flex-none(
				class="px-2.5 py-0.5"
				:class="typeBadgeClass"
			)
				| {{ typeLabel }}

		.flex.items-center.justify-between.h-5
			.text-xs.font-bold.tracking-wide.text-gray-400.uppercase
				| Assigned to {{ agents.length }} {{ agents.length === 1 ? "agent" : "agents" }}
			.text-sm.font-medium.text-red-600.rounded-sm.cursor-pointer.select-none(
				v-if="agents.length > 0 && markedIds.length < agents.length"
				@click="selectAll"
				class="px-1 py-0.5 hover:bg-red-100 hover:rounded active:bg-red-100/75 transition-all duration-100"
			) Select all

		.rounded-md.border.border-gray-300.bg-white.overflow-y-auto(style="max-height: 20rem")
			.flex.items-center.gap-x-2.border-b.border-gray-100.cursor-pointer(
				v-for="agent in agents"
				:key="agent.id"
				class="p-2 last:border-b-0"
				:class="isMarked(agent.id) ? 'bg-red-50' : 'bg-white'"
				@click="toggleAgent(agent.id)"
			)
				MinusCircleIcon.w-5.h-5.flex-none(
					:class="isMarked(agent.id) ? 'text-red-600' : 'text-gray-300'"
				)
				.flex-auto.min-w-0
					.text-sm.font-medium.text-gray-800.truncate
						| {{ agent.name || "Unnamed agent" }}
					.text-xs.text-gray-400.truncate
						| {{ agentMeta(agent) }}
				.text-xs.font-semibold.text-red-600.uppercase.tracking-wide.flex-none(
					v-if="isMarked(agent.id)"
				) Removing

		.flex.items-start.gap-x-2.bg-red-50.border.border-red-200.rounded-md(class="px-2.5 py-2")
			ExclamationTriangleIcon.w-4.h-4.text-red-600.flex-none(class="mt-0.5")
			.text-xs.text-red-900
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
	skill: "bg-blue-100 text-blue-800",
	system_prompt: "bg-purple-100 text-purple-800"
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
			return TYPE_BADGE_CLASS[this.context.type] || "bg-gray-100 text-gray-600"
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
