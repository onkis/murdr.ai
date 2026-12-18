<template lang="pug">
#AgentContextDetailPage.flex.flex-col.gap-y-4.h-full.pb-6.bg-murdr-canvas.text-murdr-bone
	.sticky.z-10.w-full.flex.flex-col.gap-y-3.bg-murdr-canvas.border-b.border-murdr-border(
		class="top-0 px-8 py-5"
	)
		BackToButton(
			default-path="/agents/context-admin"
			default-label="Back to Agent Context"
		)

		.flex.items-center.gap-x-3(v-if="context")
			DocumentIcon.w-6.h-6.text-murdr-muted.flex-none
			.font-display.text-murdr-bone.text-2xl.font-bold.tracking-tight
				| {{ context.name }}
			span.inline-flex.items-center.rounded-full.text-xs.font-bold(
				class="px-2.5 py-0.5"
				:class="typeBadgeClass(context.type)"
			)
				| {{ typeLabel(context.type) }}
			span.inline-flex.items-center.rounded-full.bg-murdr-amber-wash.text-murdr-amber-ink.text-xs.font-bold(
				v-if="context.is_agent_owned"
				class="px-2.5 py-0.5"
			)
				| Installed by agent
			.flex-1
			AppButton(
				v-if="context.is_agent_owned"
				type="primary"
				@click="addToLibrary"
			) Add to Library
			AppButton(
				v-else
				type="standard"
				@click="openEditModal"
			) Edit
			AppButton(
				type="dangerOutline"
				@click="deleteContext"
			) Delete

	.text-center.text-murdr-muted.py-10(v-if="loading")
		| Loading…

	.text-center.text-murdr-muted.py-10(v-else-if="!context")
		| Agent context not found.

	.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar.px-8.flex.gap-x-4(v-else class="items-start")
		//- Content
		.flex-auto.min-w-0.flex.flex-col.bg-murdr-feather.border.border-murdr-border.rounded-2xl.overflow-hidden(
			style="height: calc(100% - 2px)"
		)
			.flex-none.flex.items-center.gap-x-2.border-b.border-murdr-border.bg-murdr-night(
				class="px-4 py-3"
			)
				.text-xs.font-bold.tracking-wider.text-murdr-muted.uppercase
					| Content
				.flex-1
				span.text-xs.font-mono.text-murdr-subtle
					| {{ contentSizeLabel(context.content) }} · {{ contentLineCount(context.content) }} lines
			pre.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar.whitespace-pre-wrap.text-sm.font-mono.text-murdr-bone(
				class="px-5 py-4"
			) {{ context.content || "--" }}

		//- Usage + details rail
		.flex-none.flex.flex-col.gap-y-4.overflow-y-auto.thin-scrollbar(
			style="width: 320px; height: calc(100% - 2px)"
		)
			.flex-none.bg-murdr-amber-wash.border.rounded-2xl.text-sm.text-murdr-amber-ink(
				v-if="context.is_agent_owned"
				class="px-3.5 py-3 border-murdr-amber-ink/30"
			)
				| This skill was installed by the agent itself. It follows the agent's sandbox: edits the agent makes show up here, and it disappears when the agent removes it. Add it to the library to edit it or share it with other agents.

			.flex-none.bg-murdr-feather.border.border-murdr-border.rounded-2xl.overflow-hidden
				.flex.items-center.gap-x-2.border-b.border-murdr-border(class="px-4 py-3")
					.text-xs.font-bold.tracking-wider.text-murdr-muted.uppercase
						| Used by
					span.text-xs.font-semibold.text-murdr-bone.bg-murdr-active.rounded-full(class="px-2 py-0.5")
						| {{ assignedAgents.length }} {{ assignedAgents.length === 1 ? "agent" : "agents" }}
					.flex-1
					button.text-xs.font-medium.text-murdr-danger-ink.rounded(
						v-if="!context.is_agent_owned && assignedAgents.length > 0"
						class="px-1.5 py-0.5 mr-1 hover:bg-murdr-danger-wash transition-colors"
						@click="openRemoveModal"
					)
						| Remove
					button.text-xs.font-medium.text-murdr-lavender.rounded(
						v-if="!context.is_agent_owned"
						class="px-1.5 py-0.5 hover:bg-murdr-violet-wash transition-colors"
						@click="openAssignModal"
					)
						| + Add

				.text-sm.text-murdr-subtle(v-if="assignedAgents.length === 0" class="px-4 py-3")
					| Unassigned

				.flex.items-center.cursor-pointer.border-b.border-murdr-border(
					v-for="agent in assignedAgents"
					:key="agent.id"
					class="gap-x-2.5 px-4 py-2.5 hover:bg-murdr-active/60 last:border-b-0 transition-colors"
					@click="goToAgent(agent)"
				)
					.w-7.h-7.rounded-full.bg-murdr-teal-wash.text-murdr-teal-ink.font-bold.flex.items-center.justify-center.flex-none(class="text-[11px]")
						| {{ initials(agent.name) || "--" }}
					.min-w-0.flex-1.flex.flex-col(class="gap-y-0.5")
						.text-sm.font-semibold.text-murdr-bone.truncate
							| {{ agent.name || "Unnamed agent" }}
						.text-xs.font-mono.text-murdr-subtle.truncate(v-if="modelName(agent)")
							| {{ modelName(agent) }}
					span.flex-none.inline-flex.items-center.rounded-full.text-xs.font-bold(
						class="px-2 py-0.5"
						:class="statusBadgeClass(agent.status)"
					)
						| {{ statusLabel(agent.status) }}

			.flex-none.bg-murdr-feather.border.border-murdr-border.rounded-2xl.overflow-hidden
				.border-b.border-murdr-border(class="px-4 py-3")
					.text-xs.font-bold.tracking-wider.text-murdr-muted.uppercase
						| Details
				.flex.flex-col(class="px-4 py-1 pb-2.5")
					.flex.items-center.justify-between(class="py-1.5")
						span.text-xs.text-murdr-muted Owner
						span.text-xs.font-medium.text-murdr-bone {{ context.owner_name || "Unknown" }}
					.flex.items-center.justify-between.border-t(class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted Type
						span.text-xs.font-medium.text-murdr-bone {{ typeLabel(context.type) }}
					.flex.items-start.justify-between.gap-x-3.border-t(v-if="context.source_path" class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted.flex-none Found at
						span.text-xs.font-mono.font-medium.text-murdr-bone.text-right.break-all {{ context.source_path }}
					.flex.items-start.justify-between.gap-x-3.border-t(v-if="context.file_count" class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted.flex-none Other files
						span.text-xs.font-medium.text-right(:class="context.files_truncated ? 'text-murdr-amber-ink' : 'text-murdr-bone'")
							| {{ context.file_count }}{{ context.files_truncated ? " — folder too large, not all kept" : "" }}
					.flex.items-center.justify-between.border-t(class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted Size
						span.text-xs.font-mono.font-medium.text-murdr-bone {{ contentSizeLabel(context.content) }}
					.flex.items-center.justify-between.border-t(class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted Created
						span.text-xs.font-medium.text-murdr-bone {{ context.created_at ? $formatDate(context.created_at, 'YYYY-MM-DD') : "--" }}
					.flex.items-center.justify-between.border-t(class="py-1.5 border-murdr-border/60")
						span.text-xs.text-murdr-muted Updated
						span.text-xs.font-medium.text-murdr-bone {{ context.updated_at ? $formatDate(context.updated_at, 'YYYY-MM-DD') : "--" }}
</template>

<script>
import { inject } from "vue"
import { DocumentIcon } from "@heroicons/vue/20/solid"

import AppButton from "../components/base/AppButton.vue"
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
	skill: "bg-murdr-teal-wash text-murdr-teal-ink",
	system_prompt: "bg-murdr-violet-wash text-murdr-violet-ink"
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
	running: "bg-murdr-teal-wash text-murdr-teal-ink",
	starting: "bg-murdr-amber-wash text-murdr-amber-ink",
	deleting: "bg-murdr-amber-wash text-murdr-amber-ink",
	errored: "bg-murdr-danger-wash text-murdr-danger-ink",
	terminated: "bg-murdr-danger-wash text-murdr-danger-ink",
	deactivated: "bg-murdr-active text-murdr-muted",
	notfound: "bg-murdr-active text-murdr-muted"
}

const STATUS_KEY_BY_CODE = ["notfound", "starting", "running", "errored", "deleting", "terminated", "deactivated"]

export default {
	components: {
		DocumentIcon,
		AppButton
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
			return TYPE_BADGE_CLASS[type] || "bg-murdr-active text-murdr-muted"
		},
		statusLabel (statusCode) {
			return STATUS_LABEL[STATUS_KEY_BY_CODE[statusCode]] || "Unknown"
		},
		statusBadgeClass (statusCode) {
			return STATUS_BADGE_CLASS[STATUS_KEY_BY_CODE[statusCode]] || "bg-murdr-active text-murdr-muted"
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
