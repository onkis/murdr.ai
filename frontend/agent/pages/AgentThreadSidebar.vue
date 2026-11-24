<template lang="pug">
aside.agent-thread-sidebar.w-72.flex-none.border-r.border-gray-200.bg-white.flex.flex-col.min-h-0
	.p-4.flex.flex-col.gap-y-3
		.flex.items-center.justify-between.px-1
			.text-xs.font-semibold.uppercase.text-gray-800 Agents
			.text-xs.text-gray-400 {{ agents.length }} agent(s)
		button.w-full.rounded-lg.border.border-blue-600.bg-white.px-3.py-2.text-sm.font-semibold.text-blue-700.transition-colors(
			type="button"
			class="hover:bg-blue-50"
			@click="$emit('new-agent')"
		)
			.flex.items-center.justify-center.gap-x-2
				PlusIcon.w-4.h-4
				span New Agent
		button.self-end.flex.items-center.gap-x-1.px-1.text-xs.font-medium.transition-colors(
			type="button"
			aria-label="Close all agents"
			:disabled="!hasExpandedAgents"
			:class="hasExpandedAgents ? 'text-blue-600 hover:text-blue-800' : 'text-gray-300 cursor-default'"
			@click="$emit('close-all-agents')"
		)
			span Close all
			ChevronUpIcon.w-3.h-3.transition-transform.duration-150(
				:class="{ 'rotate-180': !hasExpandedAgents }"
			)

	.flex-auto.min-h-0.overflow-y-auto.px-2.pb-4.thin-scrollbar
		.text-center.text-sm.text-gray-400.px-4.py-8(v-if="!loading && !agents.length")
			| No agents yet

		.flex.flex-col(v-for="agent in agents" :key="agent.id")
			button.group.w-full.flex.items-center.gap-x-2.rounded-lg.px-2.py-2.text-left.transition-colors(
				type="button"
				:class="agent.id === activeAgentId ? 'bg-slate-100' : 'hover:bg-slate-50'"
				:aria-expanded="isExpanded(agent.id)"
				@click="$emit('toggle-agent', agent)"
			)
				ChevronRightIcon.w-3.h-3.flex-none.text-slate-400.transition-transform.duration-150(
					:class="{ 'rotate-90 text-slate-600': isExpanded(agent.id) }"
				)
				.w-2.h-2.rounded-full.flex-none(
					:class="statusDotClass(agent.status)"
				)
				.font-semibold.text-sm.text-slate-800.truncate.flex-auto(:title="agent.name")
					| {{ agent.name }}
				.text-xs.px-2.rounded-full.flex-none(
					class="py-0.5"
					:class="badgeClass(agent.status)"
				)
					| {{ statusLabel(agent.status) }}
				.text-xs.text-slate-400.w-4.text-right.flex-none(
					v-if="hasLoadedThreads(agent.id)"
				) {{ agentThreads(agent.id).length }}

			.flex.flex-col.pb-2(v-if="isExpanded(agent.id)")
				.px-8.pt-1.pb-2.text-xs.text-slate-400.truncate(
					:title="agent.settings?.model || 'default'"
				)
					| Model: {{ agent.settings?.model || 'default' }}
				.px-8.pb-2.text-xs.text-slate-400.truncate(
					v-if="agent.owner_name"
					:title="agent.owner_name"
				)
					| Owner: {{ agent.owner_name }}

				button.mx-7.mb-1.flex.items-center.gap-x-2.rounded-md.px-2.py-2.text-sm.font-medium.text-blue-700.transition-colors(
					type="button"
					class="hover:bg-blue-50"
					@click="$emit('new-thread', agent)"
				)
					PlusIcon.w-4.h-4.flex-none
					span New Thread

				.text-xs.text-center.text-slate-400.py-3(v-if="isLoadingThreads(agent.id)") Loading threads…
				.text-xs.text-center.text-slate-400.py-3(
					v-else-if="hasLoadedThreads(agent.id) && !agentThreads(agent.id).length"
				) No threads yet

				.group.flex.items-center.gap-x-2.mx-7.rounded-md.px-2.py-2.text-sm.cursor-pointer.transition-colors(
					v-for="thread in agentThreads(agent.id)"
					:key="thread.id"
					:class="isActiveThread(agent.id, thread.id) ? 'bg-blue-50 text-blue-800 font-medium' : 'text-slate-500 hover:bg-slate-50 hover:text-slate-700'"
					@click="$emit('select-thread', { agent, thread })"
				)
					.flex-auto.truncate(:class="{ 'italic text-slate-400': !thread.title }")
						| {{ thread.title || '(untitled)' }}
					.text-xs.text-slate-300.flex-none(v-if="thread.updated_at")
						| {{ $timeAgo(thread.updated_at) }}
					button.flex-none.opacity-0.text-slate-400.transition-opacity(
						type="button"
						class="group-hover:opacity-100 hover:text-red-600"
						aria-label="Delete thread"
						@click.stop="$emit('delete-thread', { agent, thread })"
					)
						TrashIcon.w-4.h-4
</template>

<script>
import { ChevronRightIcon, ChevronUpIcon, TrashIcon } from "@heroicons/vue/24/outline"
import { PlusIcon } from "@heroicons/vue/20/solid"
import { STATUS, badgeClass, statusLabel } from "./models.js"

export default {
	components: {
		ChevronRightIcon,
		ChevronUpIcon,
		PlusIcon,
		TrashIcon
	},
	props: {
		agents: { type: Array, default: () => [] },
		activeAgentId: { type: String, default: null },
		activeThreadId: { type: String, default: null },
		expandedAgentIds: { type: Object, default: () => ({}) },
		threadsByAgentId: { type: Object, default: () => ({}) },
		loadingThreadAgentIds: { type: Object, default: () => ({}) },
		loadedThreadAgentIds: { type: Object, default: () => ({}) },
		loading: { type: Boolean, default: false }
	},
	emits: ["close-all-agents", "delete-thread", "new-agent", "new-thread", "select-thread", "toggle-agent"],
	computed: {
		hasExpandedAgents () {
			return this.agents.some(agent => this.isExpanded(agent.id))
		}
	},
	methods: {
		badgeClass,
		statusLabel,
		agentThreads (agentId) {
			return this.threadsByAgentId[agentId] || []
		},
		hasLoadedThreads (agentId) {
			return Boolean(this.loadedThreadAgentIds[agentId])
		},
		isActiveThread (agentId, threadId) {
			return agentId === this.activeAgentId && threadId === this.activeThreadId
		},
		isExpanded (agentId) {
			return Boolean(this.expandedAgentIds[agentId])
		},
		isLoadingThreads (agentId) {
			return Boolean(this.loadingThreadAgentIds[agentId])
		},
		statusDotClass (status) {
			switch (status) {
				case STATUS.RUNNING: return "bg-green-500"
				case STATUS.STARTING: return "bg-amber-500 animate-pulse"
				case STATUS.ERRORED:
				case STATUS.TERMINATED: return "bg-red-500"
				case STATUS.DELETING: return "bg-amber-500"
				default: return "bg-slate-300"
			}
		}
	}
}
</script>
