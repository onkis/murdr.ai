<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-3
		.flex.items-center.justify-between
			.font-display.text-lg.font-semibold.text-murdr-bone
				| Manage "{{ context.name }}" Agents
			XCircleClose(
				@click="close"
			)

		TigaLabsSearchInput(
			v-model="search"
			placeholder="Search agents, owners, models"
		)

		.overflow-y-auto.thin-scrollbar.rounded-xl.border.border-murdr-border.bg-murdr-night(
			class="max-h-72 lg:max-h-80"
		)
			.text-sm.text-murdr-subtle.text-center(
				class="py-6"
				v-if="!loading && agents.length === 0"
			)
				| No agents match these filters.

			ul.divide-y.divide-murdr-border(role="list")
				li.flex.items-center.gap-x-2.select-none.cursor-pointer.transition-colors.duration-150(
					v-for="agent in agents"
					:key="agent.id"
					:class="isSelected(agent.id) && 'bg-murdr-active'"
					class="p-2.5 hover:bg-murdr-active/60"
					@click="toggleAgent(agent.id)"
				)
					CheckCircleIcon.w-5.h-5.flex-none(
						:class="isSelected(agent.id) ? 'text-murdr-teal' : 'text-murdr-border-strong'"
					)
					.flex-auto.min-w-0
						.text-sm.font-medium.text-murdr-bone.truncate
							| {{ agent.name || "--" }}
						.text-xs.text-murdr-muted.truncate
							| {{ agent.owner_name || "Unassigned" }}

		.mt-1.flex.items-center.gap-x-2
			TgButton.w-full(
				type="standard"
				@click="close"
			)
				span Cancel
			TgButton.w-full(
				type="primary"
				@click="handleConfirm"
				:disabled="submitting || !hasChanges"
			)
				span Save{{ selectedIds.length ? ` (${selectedIds.length})` : "" }}
</template>

<script>
import { CheckCircleIcon } from "@heroicons/vue/20/solid"

import ModalWrapper from "../components/ModalWrapper.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import TigaLabsSearchInput from "../components/TigaLabsSearchInput.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"

const aw = window.aw

export default {
	components: {
		CheckCircleIcon,
		ModalWrapper,
		TgButton,
		TigaLabsSearchInput,
		XCircleClose
	},
	props: {
		context: {
			type: Object,
			required: true
		}
	},
	emits: ["assigned", "closed"],
	data () {
		return {
			open: true,
			loading: false,
			submitting: false,
			search: "",
			agents: [],
			// Snapshot of the starting assignment, so handleConfirm can diff it
			// against selectedIds to know what to add vs. remove.
			originalIds: (this.context.assignedAgents || this.context.assigned_agents || []).map(a => a.id),
			selectedIds: (this.context.assignedAgents || this.context.assigned_agents || []).map(a => a.id)
		}
	},
	computed: {
		// True once the checked set differs from originalIds.
		hasChanges () {
			return this.selectedIds.length !== this.originalIds.length ||
				this.selectedIds.some(id => !this.originalIds.includes(id))
		}
	},
	watch: {
		search () {
			// TigaLabsSearchInput already debounces before updating this value.
			this._getAgents()
		}
	},
	mounted () {
		this._getAgents()
	},
	methods: {
		async _getAgents () {
			this.loading = true
			const filterHeader = { search_term: this.search.trim() }
			const config = {
				headers: { "Tiga-Filter": JSON.stringify(filterHeader) }
			}
			const [err, res] = await aw(this.$http.get("/api/openhands/agents", config))
			this.loading = false
			if (err) {
				console.error("failed to load agents | AssignAgentContextModal#_getAgents", err)
				return
			}
			this.agents = res?.data || []
		},
		isSelected (agentId) {
			return this.selectedIds.includes(agentId)
		},
		toggleAgent (agentId) {
			if (this.isSelected(agentId)) {
				this.selectedIds = this.selectedIds.filter(id => id !== agentId)
			} else {
				this.selectedIds = [...this.selectedIds, agentId]
			}
		},
		async handleConfirm () {
			// Newly checked agents get added, newly unchecked ones get removed.
			const addedIds = this.selectedIds.filter(id => !this.originalIds.includes(id))
			const removedIds = this.originalIds.filter(id => !this.selectedIds.includes(id))
			if ((addedIds.length === 0 && removedIds.length === 0) || this.submitting) {
				return
			}

			this.submitting = true
			const calls = []
			if (addedIds.length) {
				calls.push(aw(this.$http.post("/api/openhands/agent-context/bulk-add-to-agents", {
					agent_context_id: this.context.id,
					agent_config_ids: addedIds
				}, { loading: 250 })))
			}
			if (removedIds.length) {
				calls.push(aw(this.$http.post("/api/openhands/agent-context/bulk-remove-from-agents", {
					agent_context_id: this.context.id,
					agent_config_ids: removedIds
				}, { loading: 250 })))
			}
			const results = await Promise.all(calls)
			this.submitting = false

			const failed = results.find(([err]) => err)
			if (failed) {
				const msg = failed[0]?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to update agent context assignment")
				return
			}

			AlertManager.success("Agent context assignment updated")
			this.open = false
			await this.$wait(500)
			this.$emit("assigned")
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
