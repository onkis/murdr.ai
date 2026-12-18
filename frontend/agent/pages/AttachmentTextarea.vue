<template lang="pug">
.flex.flex-col.gap-y-2.bg-murdr-feather.w-full.rounded-2xl.shadow-sm.transition-all.duration-200.border.border-murdr-border(
	@dragenter.prevent="handleDragEnter"
	@dragover.prevent="handleDragOver"
	@dragleave.prevent="handleDragLeave"
	@drop.prevent="handleDrop"
	:class=`{
		'border-dashed border-murdr-violet bg-murdr-violet-wash/40': dragActive,
		'hover:border-murdr-border-strong': !dragActive
	}`
)
	//- Row of "chips", one per attached file. Only shown once at least one
	//- file has been dropped.
	.flex.flex-wrap.gap-x-2.gap-y-1.px-4.pt-4(
		v-if="attachments.length"
	)
		.flex.items-center.gap-x-1.bg-murdr-night.text-murdr-bone.text-xs.rounded-md.border.border-murdr-border.px-2(
			v-for="a in attachments"
			:key="a.id"
			class="py-1"
			:class="{ 'attachment-pop': a.entering, 'attachment-shake': a.flash }"
		)
			PaperClipIcon.w-3.h-3.flex-none.text-murdr-muted
			span.truncate(class="max-w-[12rem]" :title="a.name") {{ a.name }}
			span.text-murdr-subtle ({{ formatSize(a.size) }})
			XMarkIcon.w-4.h-4.flex-none.cursor-pointer.text-murdr-muted(
				class="hover:text-murdr-danger-ink"
				@click="removeAttachment(a.id)"
			)
	//- relative + absolute lets the "drop files here" hint sit centered on
	//- top of the textarea without changing its size.
	.relative
		TextAreaAutoGrow.rounded-2xl.px-4.pt-4.pb-2.text-base.w-full.border-none.outline-none.bg-transparent.text-murdr-bone(
			v-model="prompt"
			:disabled="disabled"
			:placeholder="dragActive ? '' : placeholder"
			:min-height="75"
			:max-height="250"
			name="agent-prompt-textarea"
			class="focus:ring-0 placeholder:text-murdr-subtle"
			ref="textarea"
			@keydown.enter.exact.prevent="$emit('submit')"
		)
		//- Overlay shown only while a file is being dragged over the box.
		//- pointer-events-none so it never blocks the drag/drop events.
		.absolute.inset-0.flex.flex-col.items-center.justify-center.pointer-events-none(
			v-if="dragActive"
		)
			CloudArrowUpIcon.w-6.h-6.text-murdr-lavender
			span.font-semibold.text-murdr-lavender Drop files to attach

	.flex.items-center.justify-between.px-4.pb-4
		input.hidden(
			type="file"
			multiple
			ref="fileInput"
			:disabled="disabled || !canAttachFiles"
			@change="handleFileInputChange"
		)
		.relative.group
			button.p-2.rounded-lg.text-murdr-muted.outline-offset-4.bg-murdr-night.border.border-murdr-border.transition-all.duration-150(
				type="button"
				tabindex="1"
				:disabled="disabled || !canAttachFiles"
				@click="openFileDialog"
				class="focus:outline-murdr-violet active:scale-[1.03] hover:bg-murdr-active hover:text-murdr-bone"
			)
				PaperClipIcon.h-5.w-5
			.absolute.left-full.top-2.text-xs.text-murdr-subtle.font-normal.w-max.pointer-events-none(
				class="ml-1.5 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 transition-all duration-150 ease-out"
			)
				| Attach File

		.text-xs.text-murdr-subtle.font-mono(
			v-if="showCreditsUsed && creditsLabel"
		)
			| {{ creditsLabel }} spent today

		.flex.items-center.gap-x-2
			.relative.group
				.absolute.px-2.py-1.rounded-full.text-xs.mb-1.bottom-full.w-max.border.border-murdr-border.bg-murdr-night.text-murdr-bone.shadow-sm.pointer-events-none(
					class="left-1/2 -translate-x-1/2 opacity-0 translate-y-1 scale-[0.85] group-hover:opacity-100 group-hover:scale-100 group-hover:translate-y-0 transition-all duration-150 ease-out"
				)
					| Stop Response
				button.rounded-lg.bg-murdr-night.border.border-murdr-border.outline-offset-4.transition-all.duration-150.cursor-pointer(
					v-if="canDisplayStopButton"
					type="button"
					@click="$emit('stop')"
					:class=`[
						"p-1.5 hover:border-murdr-danger-ink/50 hover:bg-murdr-danger-wash"
					]`
					tabindex="0"
				)
					StopIcon.h-6.w-6.text-murdr-danger-ink

			button.p-2.rounded-lg.bg-murdr-violet-bright.text-murdr-night.outline-offset-4.transition-all.duration-150(
				type="button"
				@click="$emit('submit')"
				:disabled="disabled || (!modelValue && !attachments.length)"
				:class=`[
					(disabled || (!modelValue && !attachments.length)) ?
						"opacity-[0.4] cursor-not-allowed" :
						"hover:bg-murdr-violet-hover focus:outline-murdr-violet active:scale-[1.03] cursor-pointer"
				]`
				tabindex="0"
			)
				ArrowUpIcon.h-5.w-5
</template>

<style scoped>
/* Plays once when a chip is first added: quickly grows from slightly
   smaller + invisible to full size + visible. */
@keyframes attachment-pop {
	from { transform: scale(0.85); opacity: 0; }
	to { transform: scale(1); opacity: 1; }
}
.attachment-pop {
	animation: attachment-pop 0.12s ease-out;
}

/* Plays when the user drops a file that's already attached, as a "this is
   already here" nudge — wiggles the chip left/right and settles back. */
@keyframes attachment-shake {
	10%, 90% { transform: translateX(-1px); }
	20%, 80% { transform: translateX(2px); }
	30%, 50%, 70% { transform: translateX(-4px); }
	40%, 60% { transform: translateX(4px); }
}
.attachment-shake {
	animation: attachment-shake 0.5s ease-in-out;
}
</style>

<script>
import { nextTick } from "vue"
import {
	ArrowUpIcon,
	ArrowUpCircleIcon,
	CloudArrowUpIcon,
	PaperClipIcon,
	StopIcon,
	XMarkIcon,
} from "@heroicons/vue/24/outline"

import { formatSize } from "./fileSize.js"
import TextAreaAutoGrow from "../components/tg_base/TextAreaAutoGrow.vue"

// MAX_ATTACHMENT_BYTES caps the size of a single dropped file. Oversized
// files are rejected client-side rather than added as an attachment.
export const MAX_ATTACHMENT_BYTES = 50 * 1024 * 1024 // 50 MiB

// MAX_ATTACHMENTS caps the total number of files attached at once.
export const MAX_ATTACHMENTS = 10

// Re-exported so existing imports/tests of this component keep working —
// the actual implementation now lives in fileSize.js (see that file for why).
export { formatSize }

// This component behaves like a normal <textarea> from the parent's point
// of view (it takes v-model and a "submit" event), but it also lets users
// drag and drop files onto it. Dropped files are tracked locally as
// "attachments" and shown as removable chips above the textarea — this
// component does NOT upload anything anywhere, it just manages that local
// list and the drag/drop UI feedback (highlighted border, shake, pop-in).
export default {
	components: {
		TextAreaAutoGrow,

		// Outline Icon()
		ArrowUpIcon,
		ArrowUpCircleIcon,
		CloudArrowUpIcon,
		PaperClipIcon,
		StopIcon,
		XMarkIcon
	},
	props: {
		// Bound via v-model from the parent — the text typed into the box.
		modelValue: { type: String, default: "" },
		disabled: { type: Boolean, default: false },
		placeholder: { type: String, default: "" },
		// When false, this behaves like a plain textarea — drag/drop is
		// ignored entirely (no highlight, no hint, nothing gets attached).
		canAttachFiles: { type: Boolean, default: true },
		// Pre-formatted "Credits Used Today" label, computed by the parent
		// (see AgentPage's creditsSpentTodayLabel). null hides the
		// row until the parent's first fetch resolves.
		creditsLabel: { type: String, default: null },
		// Lets a parent opt out of the credits row entirely (e.g. a context
		// where showing spend doesn't make sense), independent of whether
		// creditsLabel has a value.
		showCreditsUsed: { type: Boolean, default: true },
		// Shows the Stop button when true. Defaults to false so a parent has
		// to opt in explicitly (e.g. only once there's an active run to stop).
		canDisplayStopButton: { type: Boolean, default: false }
	},
	// update:modelValue is what makes v-model work. submit fires when the
	// user presses Enter (without Shift) — the parent decides what to do
	// with it (e.g. actually send the message). attachment-count-change
	// lets the parent know how many files are attached right now, since
	// that list otherwise lives entirely inside this component (e.g. to
	// allow submitting with just an attachment and no typed text).
	emits: ["update:modelValue", "submit", "attachment-count-change"],
	data () {
		return {
			// Each attachment looks like:
			// { id, name, size, file, entering?, flash? }
			// `file` is the raw browser File object. `entering`/`flash` are
			// short-lived UI flags used only to trigger the animations below.
			attachments: [],
			// dragDepth counts nested dragenter/dragleave pairs so the
			// highlight doesn't flicker off when the pointer crosses from
			// the wrapper onto a child element (the textarea, a chip).
			dragDepth: 0,
			// flashTimers tracks the pending "already attached" highlight
			// timeout per attachment id, keyed so a repeat duplicate drop
			// restarts the 1s window instead of stacking timers.
			flashTimers: {}
		}
	},
	computed: {
		// True while the user is actively dragging a file over the box.
		// Used to show the blue dashed-border + "Drop files to attach" hint.
		dragActive () {
			return this.dragDepth > 0
		},
		// Pass-through to modelValue so TextAreaAutoGrow's v-model="prompt"
		// actually reads/writes the parent's bound value instead of
		// disconnected local state.
		prompt: {
			get () { return this.modelValue },
			set (value) { this.$emit("update:modelValue", value) }
		}
	},
	watch: {
		// Only fires when a file is actually added/removed (not on every
		// flash/entering toggle), since those don't change the length.
		"attachments.length" (count) {
			this.$emit("attachment-count-change", count)
		}
	},
	methods: {
		formatSize,
		// Lets the parent put the cursor back in the box (e.g. after sending
		// a message), the same way it would call .focus() on a plain
		// <textarea> ref.
		focus () {
			const textarea = this.$refs.textarea?.$refs?.tgtextarea || this.$refs.textarea
			textarea?.focus()
		},
		// clearAttachments lets the parent reset attachments after a
		// successful submit, mirroring how it clears modelValue itself.
		clearAttachments () {
			this.attachments = []
		},
		// getFiles hands the parent the raw browser File objects (no UI
		// state like `entering`/`flash`) so it can attach them to the
		// outgoing submit request.
		getFiles () {
			return this.attachments.map((a) => a.file)
		},
		// Called when the user clicks the X on a chip.
		removeAttachment (id) {
			this.attachments = this.attachments.filter((a) => a.id !== id)
		},
		// Plays the "shake" animation on an existing chip, used to tell the
		// user "you already attached this file" instead of adding a
		// duplicate. async/await is just used here to pause for one tick.
		async flashAttachment (attachment) {
			clearTimeout(this.flashTimers[attachment.id])
			// Toggle off first so a repeat duplicate drop mid-shake removes
			// and re-adds the animation class, restarting it rather than
			// being a no-op (CSS animations don't replay if the class never
			// actually leaves the DOM).
			attachment.flash = false
			await nextTick()
			attachment.flash = true
			this.flashTimers[attachment.id] = setTimeout(() => { attachment.flash = false }, 1000)
		},
		// Finds an already-attached file with the same name + size, if any.
		// Used to tell a genuine new file apart from a re-drop of one we
		// already have.
		findDuplicate (file) {
			return this.attachments.find((a) => a.name === file.name && a.size === file.size)
		},
		// Adds a brand new attachment and lets its "pop in" animation play
		// once before turning it off again (see the `entering` comment above).
		addAttachment (file) {
			const attachment = {
				id: `${Date.now()}-${Math.random().toString(36).slice(2)}`,
				name: file.name,
				size: file.size,
				file,
				entering: true
			}
			this.attachments.push(attachment)
			setTimeout(() => { attachment.entering = false }, 150)
		},
		// Drag events fire for lots of things (text selections, links, etc),
		// not just files — this checks the browser told us "Files" are
		// actually being dragged before we react to the event.
		hasFiles (event) {
			return Array.from(event.dataTransfer?.types || []).includes("Files")
		},
		// dragenter/dragleave fire repeatedly as the cursor moves over child
		// elements inside the drop zone (the textarea, a chip, etc), not just
		// once. Counting "how many things we're currently inside" (dragDepth)
		// instead of using a plain true/false avoids the highlight flickering
		// off whenever the cursor crosses one of those child elements.
		handleDragEnter (event) {
			if (!this.canAttachFiles || !this.hasFiles(event)) { return }
			this.dragDepth++
		},
		// Without this, the browser shows a "no entry" cursor instead of the
		// "copy" cursor while dragging over the box.
		handleDragOver (event) {
			if (this.canAttachFiles && this.hasFiles(event)) { event.dataTransfer.dropEffect = "copy" }
		},
		handleDragLeave (event) {
			if (!this.canAttachFiles || !this.hasFiles(event)) { return }
			this.dragDepth = Math.max(0, this.dragDepth - 1)
		},
		// Runs when the user actually releases the file(s) on the box.
		// Loops through every dropped file and decides what to do with each
		// one: reject it (too many files / too big), flash an existing chip
		// (duplicate), or add it as a new attachment.
		handleDrop (event) {
			this.dragDepth = 0
			if (!this.canAttachFiles) { return }
			this.handleFiles(event.dataTransfer?.files)
		},
		// Shared by handleDrop and the file input's change event — decides
		// what to do with each incoming file: reject it (too many files /
		// too big), flash an existing chip (duplicate), or add it as a new
		// attachment.
		handleFiles (fileList) {
			const files = Array.from(fileList || [])
			for (const file of files) {
				// Stop entirely once we're at the cap — any remaining files
				// in this drop are silently ignored after the one alert.
				if (this.attachments.length >= MAX_ATTACHMENTS) {
					AlertManager.error(`You can attach up to ${MAX_ATTACHMENTS} files at a time`)
					break
				}
				if (file.size > MAX_ATTACHMENT_BYTES) {
					AlertManager.error(`${file.name} is larger than ${formatSize(MAX_ATTACHMENT_BYTES)} and was not attached`)
					continue
				}
				const duplicate = this.findDuplicate(file)
				if (duplicate) {
					this.flashAttachment(duplicate)
					continue
				}
				this.addAttachment(file)
			}
		},
		// Clicking the paperclip button opens the native file picker via
		// the hidden <input type="file">.
		openFileDialog () {
			if (this.disabled || !this.canAttachFiles) { return }
			this.$refs.fileInput?.click()
		},
		// Fires once the user picks file(s) from that dialog.
		handleFileInputChange (event) {
			this.handleFiles(event.target?.files)
			// Reset so selecting the same file again still fires "change".
			event.target.value = ""
		}
	},
	// Vue lifecycle hook — runs right before this component is removed from
	// the page. Without this, any pending setTimeout from flashAttachment
	// would still try to run later and touch a component that's gone.
	beforeUnmount () {
		for (const id in this.flashTimers) { clearTimeout(this.flashTimers[id]) }
	}
}
</script>
