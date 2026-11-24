<template lang="pug">
//- Lead thread: a delegated task's outcome, posted by the server as a prompt.
.w-full.rounded-xl.border.p-3.flex.flex-col.gap-y-2(
	v-if="source === 'delegation_result'"
	:class="tone.card"
)
	.flex.items-center.gap-x-2.text-sm.font-semibold(:class="tone.text")
		span {{ title }}
		span.text-xs.font-normal.text-gray-500(v-if="meta.specialist_role_name") {{ meta.specialist_role_name }}
	.text-sm.text-gray-800.whitespace-pre-wrap.break-words(
		:class="expanded ? '' : 'max-h-40 overflow-hidden'"
	) {{ message.content }}
	.flex.items-center.gap-x-3.text-xs
		.font-medium.text-blue-600.cursor-pointer(
			class="hover:underline"
			@click="expanded = !expanded"
		) {{ expanded ? "Show less" : "Show more" }}
		RouterLink.font-medium.text-blue-600(
			:to="threadLink"
			class="hover:underline"
		) Open specialist thread
//- Specialist thread: the task the lead handed over.
.w-full.rounded-xl.border.border-indigo-200.bg-indigo-50.p-3.flex.flex-col.gap-y-2(v-else)
	.text-sm.font-semibold.text-indigo-800 Task from {{ meta.lead_agent_name || "the lead" }}
	.text-xs.text-indigo-700
		| Replies typed in this thread won't reach {{ meta.lead_agent_name || "the lead" }}; only this task's final answer is sent back.
	.text-sm.text-gray-800.whitespace-pre-wrap.break-words {{ message.content }}
</template>

<script>
import { delegationSource } from "./delegation.js"

const VERBS = {
	completed: "finished a task",
	failed: "failed a task",
	cancelled: "had a task cancelled",
	timed_out: "timed out on a task"
}
const TONES = {
	completed: { card: "border-green-200 bg-green-50", text: "text-green-800" },
	failed: { card: "border-red-200 bg-red-50", text: "text-red-800" },
	cancelled: { card: "border-gray-200 bg-gray-50", text: "text-gray-700" },
	timed_out: { card: "border-amber-200 bg-amber-50", text: "text-amber-800" }
}

export default {
	props: {
		message: { type: Object, required: true }
	},
	data () {
		return { expanded: false }
	},
	computed: {
		meta () {
			return this.message?.source_metadata || {}
		},
		source () {
			return delegationSource(this.message)
		},
		status () {
			return this.meta.status || "completed"
		},
		title () {
			return `${this.meta.specialist_agent_name || "Specialist"} ${VERBS[this.status] || VERBS.failed}`
		},
		tone () {
			return TONES[this.status] || TONES.failed
		},
		threadLink () {
			return `/agents/${this.meta.specialist_agent_id}?thread=${this.meta.specialist_thread_id}`
		}
	}
}
</script>
