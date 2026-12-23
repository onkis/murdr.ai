// Renders agent replies (Markdown) to HTML for MessageMarkdown.vue.
//
// The text is written by a model and may repeat content from a web page or a
// file, so it is untrusted: raw HTML is escaped, only http(s) and mailto links
// are kept, and images are never loaded (see renderImage).

import MarkdownIt from "markdown-it"
import hljs from "highlight.js/lib/core"
import bash from "highlight.js/lib/languages/bash"
import c from "highlight.js/lib/languages/c"
import css from "highlight.js/lib/languages/css"
import diff from "highlight.js/lib/languages/diff"
import dockerfile from "highlight.js/lib/languages/dockerfile"
import go from "highlight.js/lib/languages/go"
import ini from "highlight.js/lib/languages/ini"
import javascript from "highlight.js/lib/languages/javascript"
import json from "highlight.js/lib/languages/json"
import nginx from "highlight.js/lib/languages/nginx"
import php from "highlight.js/lib/languages/php"
import python from "highlight.js/lib/languages/python"
import sql from "highlight.js/lib/languages/sql"
import swift from "highlight.js/lib/languages/swift"
import typescript from "highlight.js/lib/languages/typescript"
import xml from "highlight.js/lib/languages/xml"
import yaml from "highlight.js/lib/languages/yaml"
import { splitContentByPaths } from "./messageSegments.js"

const LANGUAGES = {
	bash,
	c,
	css,
	diff,
	dockerfile,
	go,
	ini,
	javascript,
	json,
	nginx,
	php,
	python,
	sql,
	swift,
	typescript,
	xml,
	yaml
}
for (const [name, definition] of Object.entries(LANGUAGES)) {
	hljs.registerLanguage(name, definition)
}
hljs.registerAliases(["shell", "console"], { languageName: "bash" })

// Code longer than this is shown without colors: highlighting it on every
// streamed update would make the page stutter.
const MAX_HIGHLIGHT_LENGTH = 50000

const DOWNLOAD_ICON = "<svg class=\"md-path-icon\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"currentColor\" stroke-width=\"2\" stroke-linecap=\"round\" stroke-linejoin=\"round\" aria-hidden=\"true\"><path d=\"M3 16.5v2.25A2.25 2.25 0 0 0 5.25 21h13.5A2.25 2.25 0 0 0 21 18.75V16.5M16.5 12 12 16.5m0 0L7.5 12m4.5 4.5V3\"/></svg>"

const md = new MarkdownIt({ html: false, breaks: true, linkify: false })
const { escapeHtml } = md.utils

// --- math ---

const MATH_DELIMITERS = [
	{ open: "\\(", close: "\\)", display: false },
	{ open: "\\[", close: "\\]", display: true },
	{ open: "$$", close: "$$", display: true }
]

function pushMath (state, type, { open, close, display }, tex) {
	const token = state.push(type, "math", 0)
	token.content = tex.trim()
	token.markup = open + tex + close
	token.meta = { display }
	state.env.hasMath = true
	return token
}

// A formula inside a line. Must run before the "escape" rule, which would drop
// the backslash. A lone opening delimiter (a formula still being streamed)
// stays as written.
function mathInline (state, silent) {
	const delimiter = MATH_DELIMITERS.find(d => state.src.startsWith(d.open, state.pos))
	if (!delimiter) { return false }
	const start = state.pos + delimiter.open.length
	const end = state.src.indexOf(delimiter.close, start)
	const isClosed = end !== -1 && end < state.posMax && state.src.slice(start, end).trim()
	if (!silent) {
		if (isClosed) {
			pushMath(state, "math_inline", delimiter, state.src.slice(start, end))
		} else {
			state.pending += delimiter.open
		}
	}
	state.pos = isClosed ? end + delimiter.close.length : start
	return true
}

// A formula on lines of its own. As a block, its lines cannot be mistaken for
// Markdown (a line "= x" or "- y").
function mathBlock (state, startLine, endLine, silent) {
	const lineText = line => state.src.slice(state.bMarks[line] + state.tShift[line], state.eMarks[line]).trimEnd()
	const first = lineText(startLine)
	const delimiter = MATH_DELIMITERS.find(d => d.display && first.startsWith(d.open))
	if (!delimiter) { return false }

	const { open, close } = delimiter
	const lines = []
	for (let line = startLine; line < endLine; line++) {
		if (line > startLine && lineText(line) && state.sCount[line] < state.blkIndent) { return false }
		const text = line === startLine ? first.slice(open.length) : lineText(line)
		const at = text.indexOf(close)
		if (at === -1) {
			lines.push(text)
			continue
		}
		// Text after the formula: leave the paragraph to mathInline.
		if (at + close.length !== text.length) { return false }
		lines.push(text.slice(0, at))
		if (!lines.join("").trim()) { return false }
		if (silent) { return true }
		const token = pushMath(state, "math_block", delimiter, lines.join("\n"))
		token.block = true
		token.map = [startLine, line + 1]
		state.line = line + 1
		return true
	}
	return false
}

md.inline.ruler.before("escape", "math_inline", mathInline)
md.block.ruler.before("fence", "math_block", mathBlock, { alt: ["paragraph", "blockquote", "list"] })

// renderMath shows the source until KaTeX is loaded.
function renderMath (token, env) {
	const { display } = token.meta
	if (!env.katex) {
		return `<code class="md-math-source">${escapeHtml(token.markup)}</code>`
	}
	const html = env.katex.renderToString(token.content, {
		displayMode: display,
		throwOnError: false,
		trust: false,
		maxSize: 20
	})
	return display ? `<span class="md-math-block">${html}</span>` : html
}

md.renderer.rules.math_inline = (tokens, idx, options, env) => renderMath(tokens[idx], env)
md.renderer.rules.math_block = (tokens, idx, options, env) => `<div>${renderMath(tokens[idx], env)}</div>\n`

// --- links ---

// pathIn returns the resolved sandbox path when text is one path and nothing
// else, or null.
function pathIn (text) {
	const segments = splitContentByPaths(text)
	return segments.length === 1 && segments[0].type === "path" ? segments[0].resolved : null
}

// linkAttrs returns the attributes for a link target, or null for a target
// that should not be a link: a relative URL would lead into this app.
function linkAttrs (href, env) {
	if (/^https?:\/\//i.test(href)) {
		return [["href", href], ["target", "_blank"], ["rel", "noopener noreferrer"]]
	}
	if (/^mailto:/i.test(href)) { return [["href", href]] }
	let decoded = href
	try { decoded = decodeURI(href) } catch { /* not encoded; use it as it is */ }
	const path = pathIn(`"${decoded}"`) || pathIn(decoded)
	return path ? pathAttrs(path, env) : null
}

function pathAttrs (path, env) {
	return [["href", env.downloadHref(path)], ["download", path.split("/").pop()], ["class", "md-path"]]
}

function anchor (attrs, innerHtml) {
	const rendered = attrs.map(([name, value]) => ` ${name}="${escapeHtml(value)}"`).join("")
	return `<a${rendered}>${innerHtml}</a>`
}

md.renderer.rules.agent_link = (tokens, idx) => {
	const { attrs, content, meta } = tokens[idx]
	const text = escapeHtml(content)
	return anchor(attrs, (meta.isPath ? DOWNLOAD_ICON : "") + (meta.isCode ? `<code>${text}</code>` : text))
}

function agentLink (state, attrs, content, meta) {
	const token = new state.Token("agent_link", "a", 0)
	token.attrs = attrs
	token.content = content
	token.meta = meta
	return token
}

// linkText splits a text token at its URLs and paths. isAfterCode says that the
// text directly follows inline code, where a leading "/" separates two words
// ("`a`/`b`") rather than starting a path. The root directory is no download.
function linkText (state, token, isAfterCode) {
	return splitContentByPaths(token.content).map((segment, i) => {
		if (segment.type === "path" && segment.resolved !== "/" && !(isAfterCode && i === 0)) {
			return agentLink(state, pathAttrs(segment.resolved, state.env), segment.value, { isPath: true })
		}
		if (segment.type === "url") {
			return agentLink(state, linkAttrs(segment.href, state.env), segment.value, {})
		}
		const text = new state.Token("text", "", 0)
		text.content = segment.value
		return text
	})
}

// Turns URLs and file paths in prose into links, and fixes the targets of
// Markdown links. Fenced code is not inline content, so it is left alone.
md.core.ruler.push("agent_links", state => {
	for (const block of state.tokens) {
		if (block.type !== "inline") { continue }
		const out = []
		const openLinks = []
		let isAfterCode = false
		for (const token of block.children) {
			if (token.type === "link_open") {
				const attrs = linkAttrs(token.attrGet("href") || "", state.env)
				token.attrs = attrs
				token.hidden = !attrs
				openLinks.push(token)
				out.push(token)
			} else if (token.type === "link_close") {
				token.hidden = !!openLinks.pop()?.hidden
				out.push(token)
			} else if (openLinks.length) {
				if (token.type === "image") { token.meta = { isInLink: true } }
				out.push(token)
			} else if (token.type === "text") {
				out.push(...linkText(state, token, isAfterCode))
			} else if (token.type === "code_inline" && pathIn(`\`${token.content}\``)) {
				const path = pathIn(`\`${token.content}\``)
				out.push(agentLink(state, pathAttrs(path, state.env), token.content, { isPath: true, isCode: true }))
			} else {
				out.push(token)
			}
			isAfterCode = token.type === "code_inline"
		}
		block.children = out
	}
})

// An image becomes a link to it. Loading it would send a request to an address
// the agent chose, which can carry data out of the conversation without a click.
md.renderer.rules.image = function renderImage (tokens, idx, options, env, renderer) {
	const token = tokens[idx]
	const src = token.attrGet("src") || ""
	const alt = renderer.renderInlineAsText(token.children || [], options, env)
	const attrs = token.meta?.isInLink ? null : linkAttrs(src, env)
	return attrs ? anchor(attrs, escapeHtml(alt || src)) : escapeHtml(alt)
}

// --- code and tables ---

function highlight (code, language) {
	if (!language || !hljs.getLanguage(language) || code.length > MAX_HIGHLIGHT_LENGTH) {
		return escapeHtml(code)
	}
	return hljs.highlight(code, { language, ignoreIllegals: true }).value
}

function renderCode (tokens, idx) {
	const { content, info } = tokens[idx]
	const language = (info || "").trim().split(/[\s{:,]/)[0].toLowerCase()
	return "<div class=\"md-code\">" +
		`<div class="md-code-head"><span>${escapeHtml(language || "text")}</span>` +
		"<button type=\"button\" data-copy-code>Copy</button></div>" +
		`<pre class="thin-scrollbar" tabindex="0"><code>${highlight(content, language)}</code></pre></div>\n`
}
md.renderer.rules.fence = renderCode
md.renderer.rules.code_block = renderCode

md.renderer.rules.table_open = () => "<div class=\"md-table thin-scrollbar\"><table>\n"
md.renderer.rules.table_close = () => "</table></div>\n"

// renderMarkdown returns { blocks, hasMath }: the HTML of each top-level block
// in order, and whether any holds a formula. Blocks are separate so that text
// streaming in at the end leaves the finished ones untouched on the page.
//
// downloadHref turns a sandbox path into a download URL. katex is the KaTeX
// module, or null while it is not loaded.
export function renderMarkdown (content, { downloadHref, katex = null }) {
	const env = { downloadHref, katex, hasMath: false }
	const blocks = []
	let depth = 0
	let current = []
	for (const token of md.parse(content || "", env)) {
		current.push(token)
		depth += token.nesting
		if (depth === 0) {
			blocks.push(md.renderer.render(current, md.options, env))
			current = []
		}
	}
	return { blocks, hasMath: env.hasMath }
}
