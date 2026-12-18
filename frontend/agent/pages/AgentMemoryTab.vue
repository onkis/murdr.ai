<template lang="pug">
.flex.flex-auto.min-h-0.text-murdr-bone
	//- Memory list sidebar
	.w-56.flex-none.border-r.border-murdr-border.bg-murdr-night.flex.flex-col.min-h-0
		.py-5.pl-5.pr-4.border-b.border-murdr-border.flex.items-center.gap-x-2
			TgButton.flex-auto(
				type="primaryOutline"
				@click="handleNewMemory"

				class="mb-0.5"
			)
				.flex.items-center.justify-center.gap-x-1.whitespace-nowrap
					PlusIcon.w-4.h-4.flex-none
					span New
			button.flex-none.text-murdr-muted(
				class="hover:text-murdr-bone"
				title="Refresh from agent"
				@click="handleRefresh"
			)
				ArrowPathIcon.w-4.h-4(
					:class="{ 'animate-spin text-murdr-teal': loading }"
				)
		.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar
			.text-center.text-murdr-subtle.text-xs.py-6(
				v-if="loaded && !memories.length && !isCreating"
			) No memories yet
			.flex.items-center.gap-x-1.px-3.py-2.text-sm.cursor-pointer.border-l-2.border-murdr-violet.bg-murdr-active.text-murdr-lavender.italic.select-none(
				v-if="isCreating"
			) New memory
			.flex.items-center.gap-x-2.px-3.py-2.text-sm.cursor-pointer.border-l-2(
				v-for="m in memories"
				:key="m.id"
				:class="m.id === selectedMemoryId && !isCreating ? 'border-murdr-violet bg-murdr-active text-murdr-bone' : 'border-transparent text-murdr-muted hover:bg-murdr-feather hover:text-murdr-bone'"
				@click="selectMemory(m.id)"
			)
				.flex-auto.truncate(
					:class="{ 'text-murdr-subtle': !m.is_enabled }"
					:title="m.name"
				) {{ m.name }}
				.text-xs.px-2.rounded-full.bg-murdr-feather.text-murdr-subtle.flex-none(
					class="py-0.5"
					v-if="!m.is_enabled"
				) disabled

	//- Detail pane
	.flex-auto.min-h-0.flex.flex-col(
		v-if="isCreating || selectedMemory"
	)
		.border-b.border-murdr-border.py-5.pr-6.px-4.flex.items-center.gap-x-3
			.flex-auto
				input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.px-3.text-sm.font-mono(
					class="py-1.5"
					type="text"
					placeholder="path/to/memory.md"
					v-model="form.name"
				)
				.text-xs.text-murdr-amber-ink.mt-1(
					v-if="nameError"
				) {{ nameError }}
			template(v-if="!isCreating")
				ArrowPathIcon.w-5.h-5.flex-none.text-murdr-teal.animate-spin(
					v-if="togglingId === selectedMemory.id"
				)
				TigaLabsToggle.flex-none(
					v-else
					:model-value="selectedMemory.is_enabled"
					:is-enabled="!togglingId"
					@toggle-changed="handleToggleEnabled(selectedMemory, $event)"
				)
			TgButton.flex-none(
				type="primary"
				:disabled="!canSave"
				@click="handleSave"
			)
				span
					| {{ saving ? "Saving…" : "Save" }}
		.p-4.h-full.flex.flex-col
			textarea.flex-auto.w-full.p-4.text-sm.font-mono.text-murdr-bone.resize-none.bg-murdr-night.rounded-xl.border.border-murdr-border(
				class="outline-none focus:outline-none focus:border-murdr-violet ring-0 focus:ring-0"
				v-model="form.data"
				placeholder="Markdown content…"
				spellcheck="false"
			)

	.flex-auto.flex.items-center.justify-center.text-murdr-subtle.text-sm(
		v-else
	) {{ loaded ? "Select a memory or create one." : "Loading memories…" }}
</template>

<script>
import { ArrowPathIcon } from "@heroicons/vue/24/outline"
import { PlusIcon } from "@heroicons/vue/20/solid"
import TigaLabsToggle from "../components/TigaLabsToggle.vue"

const { $confirm } = window

// memoryNameError returns a human-readable problem with a proposed memory
// name, or null if it looks valid. Client-side pre-check only — the server
// (agentruntime.ValidateMemoryName) is the authority; its 400 body is
// surfaced verbatim if something slips through. Exported for unit tests.
export function memoryNameError (name) {
	if (!name || !name.trim()) { return "Name is required" }
	if (name !== name.trim()) { return "Name can't start or end with whitespace" }
	if (name.length > 512) { return "Name is too long (max 512 characters)" }
	if (name.includes("\\")) { return "Use forward slashes only" }
	if (name.startsWith("/")) { return "Name must be a relative path" }
	const segments = name.split("/")
	if (segments.some((s) => s === "..")) { return "Name can't contain \"..\"" }
	if (segments.some((s) => !s)) { return "Name can't contain empty path segments" }
	if (segments.some((s) => s.startsWith("."))) { return "Path segments can't start with \".\"" }
	if (!name.endsWith(".md")) { return "Name must end in .md" }
	return null
}

function byName (a, b) {
	return a.name.localeCompare(b.name)
}

export default {

	components: {
		ArrowPathIcon,
		PlusIcon,
		TigaLabsToggle
	},

	props: {
		agentId: {
			type: String,
			required: true
		}
	},

	data () {
		return {
			memories: [],
			loading: false,
			// loaded gates the empty-state text so it doesn't flash before the
			// first fetch resolves.
			loaded: false,

			// selectedMemoryId + isCreating form the selection state machine:
			// isCreating means the detail pane shows the blank draft form and
			// selectedMemoryId is null.
			selectedMemoryId: null,
			isCreating: false,

			// form is the editable buffer; original holds the last-saved values
			// for the dirty check.
			form: { name: "", data: "" },
			original: { name: "", data: "" },
			saving: false,
			// togglingId gates concurrent enable/disable toggles (cf. togglingSlug
			// on the skills list).
			togglingId: null
		}
	},

	computed: {
		selectedMemory () {
			return this.memories.find((m) => m.id === this.selectedMemoryId) || null
		},
		isDirty () {
			if (this.isCreating) {
				return this.form.name !== "" || this.form.data !== ""
			}
			return !!this.selectedMemory &&
				(this.form.name !== this.original.name || this.form.data !== this.original.data)
		},
		// Hidden while the name is still empty (fresh draft) so the form doesn't
		// open with a complaint.
		nameError () {
			return this.form.name ? memoryNameError(this.form.name) : null
		},
		canSave () {
			return this.isDirty && !this.saving && !memoryNameError(this.form.name)
		}
	},

	watch: {
		agentId: {
			immediate: true,
			handler () {
				this._fetchMemories(true)
			}
		}
	},

	methods: {
		async _fetchMemories (autoSelect) {
			if (!this.agentId) { return }
			this.loading = true
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agentId}/memories`
			))
			this.loading = false
			if (err) {
				AlertManager.error("Failed to load memories")
				return
			}
			this.memories = (res?.data || []).slice().sort(byName)
			this.loaded = true
			if (this.selectedMemoryId && !this.selectedMemory) {
				this.selectedMemoryId = null
			}
			if (autoSelect && !this.isCreating && !this.selectedMemoryId && this.memories.length) {
				this._selectMemoryRow(this.memories[0])
			}
		},

		_selectMemoryRow (m) {
			this.isCreating = false
			this.selectedMemoryId = m.id
			this.form = { name: m.name, data: m.data }
			this.original = { name: m.name, data: m.data }
		},

		async _confirmDiscard () {
			if (!this.isDirty) { return true }
			return $confirm({
				title: "Discard changes?",
				message: "You have unsaved edits to this memory. Discard them?",
				confirmButtonText: "Discard",
				cancelButtonText: "Keep Editing",
				style: "danger"
			})
		},

		async selectMemory (id) {
			if (id === this.selectedMemoryId && !this.isCreating) { return }
			const m = this.memories.find((mem) => mem.id === id)
			if (!m) { return }
			if (!(await this._confirmDiscard())) { return }
			this._selectMemoryRow(m)
		},

		async handleNewMemory () {
			if (!(await this._confirmDiscard())) { return }
			this.isCreating = true
			this.selectedMemoryId = null
			this.form = { name: "", data: "" }
		},

		async handleRefresh () {
			if (!(await this._confirmDiscard())) { return }
			await this._fetchMemories(false)
			// The disk sync may have refreshed the selected memory's content.
			if (this.selectedMemory) {
				this._selectMemoryRow(this.selectedMemory)
			}
		},

		async handleSave () {
			if (!this.canSave) { return }
			this.saving = true
			if (this.isCreating) {
				const [err, res] = await aw(this.$http.post(
					`/api/openhands/agents/${this.agentId}/memory`,
					{ name: this.form.name, data: this.form.data }
				))
				this.saving = false
				if (err) {
					const msg = (typeof err.response?.data === "string" && err.response.data)
						? err.response.data
						: "Failed to create memory"
					AlertManager.error(msg)
					return
				}
				this.memories = this.memories.concat([res.data]).sort(byName)
				this._selectMemoryRow(res.data)
				AlertManager.success("Memory created")
				return
			}

			// The server PUT treats absent fields as "leave unchanged", so only
			// send what's actually dirty.
			const body = {}
			if (this.form.name !== this.original.name) { body.name = this.form.name }
			if (this.form.data !== this.original.data) { body.data = this.form.data }
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agentId}/memory/${this.selectedMemoryId}`,
				body
			))
			this.saving = false
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update memory"
				AlertManager.error(msg)
				return
			}
			const row = this.selectedMemory
			if (row) { Object.assign(row, res.data) }
			this.memories = this.memories.slice().sort(byName)
			this.original = { name: res.data.name, data: res.data.data }
			this.form = { name: res.data.name, data: res.data.data }
			AlertManager.success("Memory saved")
		},

		// Enable/disable saves immediately, independent of the Save button, and
		// deliberately leaves form/original alone so unsaved edits survive.
		async handleToggleEnabled (memory, newVal) {
			if (this.togglingId) { return }
			this.togglingId = memory.id
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agentId}/memory/${memory.id}`,
				{ is_enabled: newVal }
			))
			this.togglingId = null
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update memory"
				AlertManager.error(msg)
				await this._fetchMemories(false)
				return
			}
			Object.assign(memory, res.data)
			AlertManager.success(`${memory.name} ${newVal ? "enabled" : "disabled"}`)
		}
	}
}
</script>
