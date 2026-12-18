<template lang="pug">
//- What a search of one agent's conversations found: its threads with a
//- match, newest match first. Choosing one opens the thread.
#AgentThreadSearchResults.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar.p-4
	.w-full.max-w-3xl.mx-auto.flex.flex-col.gap-y-3
		.flex.items-center.justify-between.gap-x-3
			.thread-search-summary.text-sm.text-murdr-muted {{ summary }}
			button.thread-search-close.flex.items-center.gap-x-1.text-sm.text-murdr-muted(
				type="button"
				class="hover:text-murdr-bone"
				@click="$emit('close')"
			)
				XMarkIcon.w-4.h-4
				span Close search

		.thread-search-error.text-sm.text-murdr-danger-ink(v-if="error") {{ error }}

		button.thread-search-result.text-left.bg-murdr-feather.rounded-xl.border.border-murdr-border.p-4.transition-colors(
			v-for="result in threads"
			:key="result.thread_id"
			type="button"
			class="hover:border-murdr-violet hover:bg-murdr-active"
			@click="$emit('select', result)"
		)
			.flex.items-baseline.justify-between.gap-x-3
				.thread-search-title.font-medium.text-murdr-bone.truncate(:class="{ 'italic text-murdr-subtle': !result.title }")
					| {{ result.title || '(untitled)' }}
				.text-xs.text-murdr-subtle.flex-none
					| {{ matchLabel(result.match_count) }}
					template(v-if="result.updated_at")  · {{ $timeAgo(result.updated_at) }}
			.mt-2.flex.flex-col.gap-y-1
				.thread-search-snippet.text-sm.text-murdr-muted.break-words(
					v-for="match in result.matches"
					:key="match.message_id"
				)
					span.text-xs.font-medium.text-murdr-subtle.mr-2 {{ match.role === 'user' ? 'Prompt' : 'Reply' }}
					template(v-for="(part, i) in highlight(match.snippet)" :key="i")
						mark.bg-murdr-violet-wash.text-murdr-violet-ink.rounded-sm(v-if="part.match" class="px-0.5") {{ part.text }}
						span(v-else) {{ part.text }}
</template>

<script>
import { XMarkIcon } from "@heroicons/vue/24/outline"
import { splitHighlights } from "./searchHighlight.js"

export default {

	components: {
		XMarkIcon
	},

	props: {
		// query is the text the results are for.
		query: {
			type: String,
			default: ""
		},
		// results is the search response, { results, truncated }, or null
		// before the first answer.
		results: {
			type: Object,
			default: null
		},
		loading: {
			type: Boolean,
			default: false
		},
		error: {
			type: String,
			default: ""
		}
	},

	emits: ["select", "close"],

	computed: {
		threads () {
			return this.results?.results || []
		},
		summary () {
			if (this.error) { return "" }
			if (!this.results) { return this.loading ? "Searching…" : "" }
			const count = this.threads.length
			if (!count) { return `No conversations match “${this.query}”` }
			const found = `${count} ${count === 1 ? "thread" : "threads"} for “${this.query}”`
			return this.results.truncated ? `${found}, newest matches only` : found
		}
	},

	methods: {
		highlight (snippet) {
			return splitHighlights(snippet, this.query)
		},
		matchLabel (count) {
			return `${count} ${count === 1 ? "match" : "matches"}`
		}
	}
}
</script>
