<template lang="pug">
.murdr-markdown(@click="handleClick")
	//- Keyed by position: while a reply streams in, only the last block's HTML
	//- changes, so finished blocks keep their selection and scroll position.
	//- renderMarkdown escapes everything the agent wrote.
	div(
		v-for="(html, i) in rendered.blocks"
		:key="i"
		v-html="html"
	)
</template>

<script>
import { shallowRef } from "vue"
import "katex/dist/katex.min.css"
import { renderMarkdown } from "./markdown.js"

const COPIED_LABEL_MS = 1500

// KaTeX is large and formulas are rare, so it is loaded for the first reply
// that has one. Shared by all replies, which render again once it is here.
const katex = shallowRef(null)
let katexLoading = null

function loadKatex () {
	katexLoading ||= import("katex")
		.then(module => { katex.value = module.default })
		// Formulas stay as source; the next reply with one tries again.
		.catch(() => { katexLoading = null })
}

export default {
	props: {
		content: { type: String, default: "" },
		// Turns a sandbox path into a download URL.
		downloadHref: { type: Function, required: true }
	},
	computed: {
		rendered () {
			return renderMarkdown(this.content, { downloadHref: this.downloadHref, katex: katex.value })
		}
	},
	watch: {
		"rendered.hasMath": {
			immediate: true,
			handler (hasMath) {
				if (hasMath) { loadKatex() }
			}
		}
	},
	methods: {
		async handleClick (event) {
			const button = event.target.closest?.("[data-copy-code]")
			if (!button) { return }
			const code = button.closest(".md-code").querySelector("code").textContent
			try {
				await navigator.clipboard.writeText(code)
			} catch {
				// Browsers offer the clipboard only over https and on localhost.
				AlertManager.error("Could not copy the code")
				return
			}
			button.textContent = "Copied"
			setTimeout(() => { button.textContent = "Copy" }, COPIED_LABEL_MS)
		}
	}
}
</script>
