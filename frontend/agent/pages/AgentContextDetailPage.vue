<template lang="pug">
#AgentContextDetailPage.flex.flex-col.gap-y-4.h-full.pb-4
	.sticky.z-10.w-full.flex.flex-col.gap-y-3.bg-slate-50.shadow(
		class="top-0 px-6 py-4 md:px-6 lg:px-4"
	)
		BackToButton(
			default-path="/agents/context-admin"
			default-label="Back to Agent Context"
		)

		.flex.items-center.gap-x-3(v-if="context")
			DocumentIcon.w-6.h-6.text-gray-500.flex-none
			.text-gray-800.text-2xl.font-bold.tracking-wide
				| {{ context.name }}
			span.inline-flex.items-center.rounded-full.text-xs.font-semibold(
				class="px-2.5 py-0.5"
				:class="typeBadgeClass(context.type)"
			)
				| {{ typeLabel(context.type) }}
			span.inline-flex.items-center.rounded-full.bg-amber-100.text-amber-800.text-xs.font-semibold(
				v-if="context.is_agent_owned"
				class="px-2.5 py-0.5"
			)
				| Installed by agent
			.flex-1
			TgButton(
				v-if="context.is_agent_owned"
				type="primary"
				@click="addToLibrary"
			) Add to Library
			TgButton(
				v-else
				type="standard"
				@click="openEditModal"
			) Edit
			TgButton(
				type="dangerOutline"
				@click="deleteContext"
			) Delete

	.text-center.text-gray-400.py-10(v-if="loading")
		| Loading…

	.text-center.text-gray-400.py-10(v-else-if="!context")
		| Agent context not found.

	.flex-auto.min-h-0.overflow-y-auto.px-4.flex.gap-x-4(v-else class="items-start")
		//- Content
		.flex-auto.min-w-0.flex.flex-col.bg-white.border.border-gray-200.rounded-xl.overflow-hidden(
			style="height: calc(100% - 2px)"
		)
			.flex-none.flex.items-center.gap-x-2.border-b.border-gray-100.bg-gray-50(
				class="px-3.5 py-2.5"
			)
				.text-xs.font-bold.tracking-wide.text-gray-500.uppercase
					| Content
				.flex-1
				span.text-xs.text-gray-400(style="font-family:ui-monospace,Menlo,monospace")
					| {{ contentSizeLabel(context.content) }} · {{ contentLineCount(context.content) }} lines
			pre.flex-auto.min-h-0.overflow-y-auto.whitespace-pre-wrap.text-sm.text-gray-800(
				class="px-5 py-4"
				style="font-family: ui-monospace, Menlo, monospace"
			) {{ context.content || "--" }}

		//- Usage + details rail
		.flex-none.flex.flex-col.gap-y-4.overflow-y-auto(
			style="width: 320px; height: calc(100% - 2px)"
		)
			//- A skill the agent installed for itself: the sandbox is the truth
			//- until an admin adds it to the library.
			.flex-none.bg-amber-50.border.border-amber-200.rounded-xl.text-sm.text-amber-900(
				v-if="context.is_agent_owned"
				class="px-3.5 py-3"
			)
				| This skill was installed by the agent itself. It follows the agent's sandbox: edits the agent makes show up here, and it disappears when the agent removes it. Add it to the library to edit it or share it with other agents.

			.flex-none.bg-white.border.border-gray-200.rounded-xl.overflow-hidden
				.flex.items-center.gap-x-2.border-b.border-gray-100(class="px-3.5 py-2.5")
					.text-xs.font-bold.tracking-wide.text-gray-500.uppercase
						| Used by
					span.text-xs.font-semibold.text-gray-800.bg-gray-100.rounded-full(class="px-1.5 py-0.5")
						| {{ assignedAgents.length }} {{ assignedAgents.length === 1 ? "agent" : "agents" }}
					.flex-1
					button.text-xs.font-medium.text-red-600.rounded(
						v-if="!context.is_agent_owned && assignedAgents.length > 0"
						class="px-1 py-0.5 mr-1 hover:bg-red-100 active:bg-red-100/75 transition-all duration-100"
						@click="openRemoveModal"
					)
						| Remove
					button.text-xs.font-medium.text-blue-600.rounded(
						v-if="!context.is_agent_owned"
						class="px-1 py-0.5 hover:bg-blue-100 active:bg-blue-100/75 transition-all duration-100"
						@click="openAssignModal"
					)
						| + Add

				.text-sm.text-gray-400(v-if="assignedAgents.length === 0" class="px-3.5 py-3")
					| Unassigned

				.flex.items-center.gap-x-2.cursor-pointer.border-b.border-gray-50(
					v-for="agent in assignedAgents"
					:key="agent.id"
					class="px-3.5 py-2.5 hover:bg-blue-50/60 last:border-b-0"
					@click="goToAgent(agent)"
				)
					.w-7.h-7.rounded-full.bg-blue-50.text-blue-700.text-xs.font-semibold.flex.items-center.justify-center.flex-none
						| {{ initials(agent.name) || "--" }}
					.min-w-0.flex-1.flex.flex-col(class="gap-y-0.5")
						.text-sm.font-semibold.text-gray-800.truncate
							| {{ agent.name || "Unnamed agent" }}
						.text-xs.text-gray-400.truncate(v-if="modelName(agent)" style="font-family:ui-monospace,Menlo,monospace")
							| {{ modelName(agent) }}
					span.flex-none.inline-flex.items-center.rounded-full.text-xs.font-semibold(
						class="px-2 py-0.5"
						:class="statusBadgeClass(agent.status)"
					)
						| {{ statusLabel(agent.status) }}

			.flex-none.bg-white.border.border-gray-200.rounded-xl.overflow-hidden
				.border-b.border-gray-100(class="px-3.5 py-2.5")
					.text-xs.font-bold.tracking-wide.text-gray-500.uppercase
						| Details
				.flex.flex-col(class="px-3.5 py-1 pb-2.5")
					.flex.items-center.justify-between(class="py-1.5")
						span.text-xs.text-gray-500 Owner
						span.text-xs.font-medium.text-gray-800 {{ context.owner_name || "Unknown" }}
					.flex.items-center.justify-between.border-t.border-gray-50(class="py-1.5")
						span.text-xs.text-gray-500 Type
						span.text-xs.font-medium.text-gray-800 {{ typeLabel(context.type) }}
					.flex.items-start.justify-between.gap-x-3.border-t.border-gray-50(v-if="context.source_path" class="py-1.5")
						span.text-xs.text-gray-500.flex-none Found at
						span.text-xs.font-medium.text-gray-800.text-right.break-all(style="font-family:ui-monospace,Menlo,monospace") {{ context.source_path }}
					.flex.items-start.justify-between.gap-x-3.border-t.border-gray-50(v-if="context.file_count" class="py-1.5")
						span.text-xs.text-gray-500.flex-none Other files
						span.text-xs.font-medium.text-right(:class="context.files_truncated ? 'text-amber-700' : 'text-gray-800'")
							| {{ context.file_count }}{{ context.files_truncated ? " — folder too large, not all kept" : "" }}
					.flex.items-center.justify-between.border-t.border-gray-50(class="py-1.5")
						span.text-xs.text-gray-500 Size
						span.text-xs.font-medium.text-gray-800(style="font-family:ui-monospace,Menlo,monospace") {{ contentSizeLabel(context.content) }}
					.flex.items-center.justify-between.border-t.border-gray-50(class="py-1.5")
						span.text-xs.text-gray-500 Created
						span.text-xs.font-medium.text-gray-800 {{ context.created_at ? $formatDate(context.created_at, 'YYYY-MM-DD') : "--" }}
					.flex.items-center.justify-between.border-t.border-gray-50(class="py-1.5")
						span.text-xs.text-gray-500 Updated
						span.text-xs.font-medium.text-gray-800 {{ context.updated_at ? $formatDate(context.updated_at, 'YYYY-MM-DD') : "--" }}
</template>

<script>
import { inject } from "vue"
import { DocumentIcon } from "@heroicons/vue/20/solid"

import TgButton from "../components/tg_base/TgButton.vue"
import EditAgentContextModal from "./EditAgentContextModal.vue"
import AssignAgentContextModal from "./AssignAgentContextModal.vue"
import RemoveAgentContextModal from "./RemoveAgentContextModal.vue"

const aw = window.aw
const { $confirm } = window

const TYPE_LABEL = {
	skill: "Skill",
	system_prompt: "Core Instructions"
}

const TYPE_BADGE_CLASS = {
	skill: "bg-blue-100 text-blue-800",
	system_prompt: "bg-purple-100 text-purple-800"
}

// Mirrors STATUS_LABEL/STATUS_BADGE_CLASS/STATUS_KEY_BY_CODE in
// agentsManagementPage.vue — kept in sync with the Go status enum in
// pkg/model/agentconfig.go (OH_AGENT_STATUS_*).
const STATUS_LABEL = {
	notfound: "Not Found",
	starting: "Starting…",
	running: "Running",
	errored: "Errored",
	deleting: "Deleting",
	terminated: "Terminated",
	deactivated: "Deactivated"
}

const STATUS_BADGE_CLASS = {
	running: "bg-green-100 text-green-800",
	starting: "bg-amber-100 text-amber-800",
	deleting: "bg-amber-100 text-amber-800",
	errored: "bg-red-100 text-red-800",
	terminated: "bg-red-100 text-red-800",
	deactivated: "bg-gray-100 text-gray-600",
	notfound: "bg-gray-100 text-gray-600"
}

const STATUS_KEY_BY_CODE = ["notfound", "starting", "running", "errored", "deleting", "terminated", "deactivated"]

export default {
	components: {
		DocumentIcon,
		TgButton
	},
	setup () {
		const modalManager = inject("modalManager")
		return { modalManager }
	},
	data () {
		return {
			loading: true,
			context: null
		}
	},
	computed: {
		assignedAgents () {
			return this.context?.assigned_agents || []
		}
	},
	mounted () {
		if (!window.CurrentUser?.role?.permissions?.is_agent_admin) {
			this.$router.replace({ name: "Agents" })
			return
		}
		this._getContext()
	},
	methods: {
		async _getContext () {
			this.loading = true
			const [err, res] = await aw(this.$http.get(`/api/openhands/agent-context/${this.$route.params.id}`))
			this.loading = false
			if (err) {
				console.error("failed to load agent context | AgentContextDetailPage#_getContext", err)
				return
			}
			this.context = res?.data || null
		},
		typeLabel (type) {
			return TYPE_LABEL[type] || type
		},
		typeBadgeClass (type) {
			return TYPE_BADGE_CLASS[type] || "bg-gray-100 text-gray-600"
		},
		statusLabel (statusCode) {
			return STATUS_LABEL[STATUS_KEY_BY_CODE[statusCode]] || "Unknown"
		},
		statusBadgeClass (statusCode) {
			return STATUS_BADGE_CLASS[STATUS_KEY_BY_CODE[statusCode]] || "bg-gray-100 text-gray-600"
		},
		initials (name) {
			return (name || "").split(" ").map(p => p[0]).join("")
		},
		modelName (agent) {
			const model = agent?.model || ""
			const idx = model.indexOf("/")
			return idx === -1 ? model : model.slice(idx + 1)
		},
		contentSizeLabel (content) {
			const bytes = new Blob([content || ""]).size
			if (!bytes) {
				return "--"
			}
			return `${(bytes / 1024).toFixed(2)} KB`
		},
		contentLineCount (content) {
			return content ? content.split("\n").length : 0
		},
		goToAgent (agent) {
			this.$router.push({ name: "Agent", params: { id: agent.id } })
		},
		openEditModal () {
			this.modalManager.showModal(EditAgentContextModal, { context: this.context }, {
				updated: this.handleContextUpdated,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextUpdated () {
			this.modalManager.hideModal()
			await this._getContext()
		},
		openAssignModal () {
			this.modalManager.showModal(AssignAgentContextModal, { context: this.context }, {
				assigned: this.handleContextAssigned,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextAssigned () {
			this.modalManager.hideModal()
			await this._getContext()
		},
		openRemoveModal () {
			this.modalManager.showModal(RemoveAgentContextModal, { context: this.context }, {
				removed: this.handleContextRemoved,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextRemoved () {
			this.modalManager.hideModal()
			await this._getContext()
		},
		// See addToLibrary in AgentContextManagementPage.vue.
		async addToLibrary () {
			const label = this.context.name
			if (!await $confirm({
				title: "Add Skill to Library?",
				message: `"${label}" will be managed here from now on: you can edit it and add it to other agents, with all of its files, and the agent that installed it can no longer change or remove it.${this.context.files_truncated ? " Its folder holds more than is kept here, so it may not work on other agents." : ""}`,
				confirmButtonText: "Add to Library",
				style: "info"
			})) {
				return
			}

			const [err] = await aw(this.$http.patch(`/api/openhands/agent-context/${this.context.id}`, { is_agent_owned: false }))
			if (err) {
				console.error("failed to add skill to library | AgentContextDetailPage#addToLibrary", this.context.id, err)
				AlertManager.error(`Couldn't add "${label}" to the library — try again`)
				return
			}

			AlertManager.success(`"${label}" added to the library`)
			await this._getContext()
		},
		async deleteContext () {
			const label = this.context.name
			if (!await $confirm({
				title: "Delete Agent Context?",
				message: this.context.is_agent_owned
					? `Deleting "${label}" removes the skill from the sandbox of the agent that installed it. This cannot be undone.`
					: `Deleting "${label}" removes it from every agent it's assigned to. This cannot be undone.`,
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const [err] = await aw(this.$http.delete(`/api/openhands/agent-context/${this.context.id}`))
			if (err) {
				console.error("failed to delete agent context | AgentContextDetailPage#deleteContext", this.context.id, err)
				AlertManager.error(`Failed to delete ${label}`)
				return
			}

			AlertManager.success("Agent context deleted")
			this.$router.push({ name: "AgentContexts" })
		}
	}
}
</script>
