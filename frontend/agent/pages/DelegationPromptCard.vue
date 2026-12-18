<template lang="pug">
//- Lead thread: a delegated task's outcome, posted by the server as a prompt.
.w-full.rounded-xl.border.p-3.flex.flex-col.gap-y-2(
	v-if="source === 'delegation_result'"
	:class="tone.card"
)
	.flex.items-center.gap-x-2.text-sm.font-semibold(:class="tone.text")
		span {{ title }}
		span.text-xs.font-normal.text-murdr-muted(v-if="meta.specialist_role_name") {{ meta.specialist_role_name }}
	.text-sm.text-murdr-bone.whitespace-pre-wrap.break-words(
		:class="expanded ? '' : 'max-h-40 overflow-hidden'"
	) {{ message.content }}
	.flex.items-center.gap-x-3.text-xs
		.font-medium.text-murdr-lavender.cursor-pointer(
			class="hover:underline"
			@click="expanded = !expanded"
		) {{ expanded ? "Show less" : "Show more" }}
		RouterLink.font-medium.text-murdr-lavender(
			:to="threadLink"
			class="hover:underline"
		) Open specialist thread
//- Specialist thread: the task the lead handed over.
.w-full.rounded-xl.border.p-3.flex.flex-col.gap-y-2(v-else class="border-murdr-violet/40 bg-murdr-violet-wash/50")
	.text-sm.font-semibold.text-murdr-lavender Task from {{ meta.lead_agent_name || "the lead" }}
	.text-xs.text-murdr-muted
		| Replies typed in this thread won't reach {{ meta.lead_agent_name || "the lead" }}; only this task's final answer is sent back.
	.text-sm.text-murdr-bone.whitespace-pre-wrap.break-words {{ message.content }}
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
	completed: { card: "border-murdr-teal/40 bg-murdr-teal-wash/60", text: "text-murdr-teal-ink" },
	failed: { card: "border-red-500/40 bg-murdr-danger-wash/70", text: "text-murdr-danger-ink" },
	cancelled: { card: "border-murdr-border bg-murdr-feather", text: "text-murdr-muted" },
	timed_out: { card: "border-murdr-amber-ink/40 bg-murdr-amber-wash/70", text: "text-murdr-amber-ink" }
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
