<template lang="pug">
//- Customize tab card: import the conversations of a claude.ai export as
//- threads of this agent. The file is read here in the browser and sent in
//- batches; the server skips conversations it already has.
#ImportConversationsCard.agent-tab-card.w-full.max-w-5xl.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6
	.font-display.text-base.font-semibold.text-murdr-bone Import conversations
	.text-sm.text-murdr-muted.mb-3
		| Bring your Claude history into this agent: each conversation becomes a thread you can read, search and continue.
		| Get the file from claude.ai under Settings → Privacy → Export data, and choose its
		code.mx-1.text-xs.font-mono.text-murdr-lavender conversations-000.zip
		| here. Only your messages and Claude's written replies are imported.

	.flex.items-center.gap-x-3.flex-wrap.gap-y-2
		input.hidden(
			ref="fileInput"
			type="file"
			accept=".zip,.json,application/zip,application/json"
			multiple
			@change="handleFilesChosen"
		)
		AppButton(
			type="primaryOutline"
			:disabled="reading || importing"
			@click="$refs.fileInput.click()"
		)
			span {{ reading ? "Reading…" : "Choose export file" }}
		template(v-if="summary && !finished")
			.import-summary.text-sm.text-murdr-muted {{ summaryLabel }}
			AppButton(
				type="primary"
				:disabled="importing || !summary.conversations"
				@click="handleImport"
			)
				span {{ importing ? "Importing…" : "Import" }}

	.import-progress.mt-3(v-if="importing")
		.text-sm.text-murdr-muted {{ sent }} of {{ summary.conversations }} conversations
		.mt-1.h-2.rounded-full.bg-murdr-border.overflow-hidden
			.h-full.bg-murdr-teal.transition-all(:style="{ width: progressPercent + '%' }")
	.import-result.mt-3.text-sm.text-murdr-teal-ink(v-if="finished && !error") {{ resultLabel }}
	.import-error.mt-3.text-sm.text-murdr-danger-ink(v-if="error") {{ error }}
</template>

<script>
import dayjs from "dayjs"
import {
	ClaudeExportError,
	IMPORT_SOURCE_CLAUDE,
	batchConversations,
	convertClaudeConversations,
	readClaudeExportFiles,
	summarizeConversations
} from "./claudeExport.js"

function plural (count, word) {
	return `${count.toLocaleString("en-US")} ${word}${count === 1 ? "" : "s"}`
}

export default {

	name: "AgentImportCard",

	props: {
		agentId: {
			type: String,
			required: true
		}
	},

	// imported: at least one thread was added to the agent.
	emits: ["imported"],

	data () {
		return {
			reading: false,
			// conversations is the chosen export, converted; summary describes it.
			conversations: [],
			summary: null,
			importing: false,
			finished: false,
			// sent counts the conversations the server has answered for;
			// imported and skipped are what it said it did with them.
			sent: 0,
			imported: 0,
			skipped: 0,
			error: ""
		}
	},

	computed: {
		summaryLabel () {
			const s = this.summary
			if (!s.conversations) { return "No conversations to import in this file." }
			const from = dayjs(s.from).format("MMM YYYY")
			const to = dayjs(s.to).format("MMM YYYY")
			return `${plural(s.conversations, "conversation")}, ${plural(s.messages, "message")}, ${from === to ? from : `${from} – ${to}`}`
		},
		progressPercent () {
			return this.summary?.conversations ? Math.round(100 * this.sent / this.summary.conversations) : 0
		},
		resultLabel () {
			const parts = [`Imported ${plural(this.imported, "thread")}.`]
			if (this.skipped) {
				parts.push(`${plural(this.skipped, "conversation")} ${this.skipped === 1 ? "was" : "were"} already imported or empty.`)
			}
			return parts.join(" ")
		}
	},

	watch: {
		// A chosen file is for the agent it was chosen on.
		agentId () {
			this._reset()
		}
	},

	methods: {
		_reset () {
			this.conversations = []
			this.summary = null
			this.finished = false
			this.sent = 0
			this.imported = 0
			this.skipped = 0
			this.error = ""
		},
		async handleFilesChosen (event) {
			const files = [...(event.target.files || [])]
			// So that choosing the same file again is still a change.
			event.target.value = ""
			if (!files.length) { return }
			this._reset()
			this.reading = true
			try {
				this.conversations = convertClaudeConversations(await readClaudeExportFiles(files))
				this.summary = summarizeConversations(this.conversations)
			} catch (err) {
				this.error = err instanceof ClaudeExportError ? err.message : "That file could not be read."
			} finally {
				this.reading = false
			}
		},
		async handleImport () {
			if (this.importing || !this.conversations.length) { return }
			const agentId = this.agentId
			this.importing = true
			this.error = ""
			for (const batch of batchConversations(this.conversations)) {
				const [err, res] = await aw(this.$http.post(
					`/api/openhands/agents/${agentId}/threads/import`,
					{ source: IMPORT_SOURCE_CLAUDE, conversations: batch }
				))
				// The page moved to another agent: stop, and say nothing here.
				if (agentId !== this.agentId) { return }
				if (err) {
					const detail = typeof err.response?.data === "string" && err.response.data
					this.error = `The import stopped after ${plural(this.imported, "thread")}` +
						`${detail ? ` (${detail})` : ""}. Import the file again to continue: what is already here is skipped.`
					break
				}
				this.sent += batch.length
				this.imported += res.data.imported || 0
				this.skipped += res.data.skipped || 0
			}
			this.importing = false
			this.finished = true
			if (this.imported) { this.$emit("imported") }
		}
	}
}
</script>
