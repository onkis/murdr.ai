// Finds URLs and sandbox file paths in agent message text, so the transcript
// can turn them into links (see markdown.js).

// The sandbox always runs with HOME=/root and CWD=/home/workspace, so
// resolving `~`/`./`/`../`/bare-relative references is a deterministic string
// transformation — no per-agent lookup needed. Kept as exported constants so
// tests pin the assumption.
export const OPENHANDS_HOME = "/root"
export const OPENHANDS_CWD = "/home/workspace"

// DOWNLOADABLE_EXTS anchors the bare-relative alternation of FILE_PATH_RE.
// Longer overlapping extensions first so leftmost-first alternation picks the whole
// extension (html before htm, xlsx before xls, jpeg before jpg).
export const DOWNLOADABLE_EXTS = [
	"csv", "tsv", "txt", "md", "json", "pdf",
	"html", "htm", "xlsx", "xls", "docx", "doc",
	"zip", "png", "jpeg", "jpg", "gif", "svg",
	"mp4", "webm", "mov"
]

// FILE_PATH_RE detects file paths in agent message text. Five alternations:
//
//   1. backtick-delimited:  `…`        (allows spaces inside)
//   2. double-quoted:       "…"
//   3. single-quoted:       '…'
//   4. bare token:          /…, ~…, ~/…, ./…, ../…
//   5. bare relative:       uploads/report.csv  (allows spaces inside)
//
// Alternations 1–4 require the path body to begin with one of: `/`, `~`, `./`,
// `../`. Bare tokens additionally require a left boundary (start-of-string or
// after whitespace/open-bracket) to avoid matching mid-word substrings like
// the `/foo` in `users/foo`. Bare tokens stop at whitespace and common
// terminator punctuation so prose like `wrote /tmp/foo.csv.` excludes the
// trailing sentence period (stripped post-match).
//
// Alternation 5 handles the common case of the agent naming a file relative to
// its CWD — `uploads/NY Trimmed - founders.csv`. It has no leading anchor to
// key off, so instead of stopping at whitespace it stops at a known
// downloadable extension (DOWNLOADABLE_EXTS); that extension is what
// disambiguates where the filename ends, and it is the same trick the server
// uses in outboundFileRegex. It must come last so a leading `/`, `~`, or `./`
// is always claimed by the stricter alternations above.
//
// Alternation 5 requires at least one `/` — a bare `report.csv` with no
// directory is left as text, because unlike the server (which stats a list of
// candidate directories) the client has no way to guess where it lives.
//
// Known limitation: because the span before the extension may contain spaces,
// prose can be over-captured — `see uploads/foo and also bar.csv` matches the
// whole run. The interior class excludes quotes, brackets and sentence
// punctuation to bound this, but it cannot be eliminated; a wrong match
// degrades to a link that 404s, not to lost text.
//
// The regex uses lookbehind (`(?<=…)`) which is supported in all modern
// browsers (Chrome/Edge/Safari/Firefox) and in the V8 jsdom used by vitest.
// The `i` flag exists only for alternation 5's extension list — alternations
// 1–4 contain no letters, so it is inert for them.
// Exported for unit tests.
export const FILE_PATH_RE = new RegExp(
	"`((?:/|~(?=/|`)|\\.\\.?/)[^`]*)`" +
	"|" +
	"\"((?:/|~(?=/|\")|\\.\\.?/)[^\"]*)\"" +
	"|" +
	"'((?:/|~(?=/|')|\\.\\.?/)[^']*)'" +
	"|" +
	"(?<=^|[\\s(\\[{<>])(?:/|~(?:/|(?=$|[\\s)\\]}'\"`,;:!?]))|\\.\\.?/)[^\\s`'\"<>(),;:!?\\[\\]{}]*" +
	"|" +
	"(?<=^|[\\s(\\[{<>])[A-Za-z0-9_+=@-][A-Za-z0-9._+=@-]*" +
	"/[^\\n`'\"<>()\\[\\]{};:!?]*?" +
	"\\.(?:" + DOWNLOADABLE_EXTS.join("|") + ")" +
	"(?=$|[\\s)\\]}'\"`,;:!?.])",
	"gi"
)

// resolvePath turns a detected path (which may be relative, tilde-prefixed,
// or already absolute) into a canonical absolute path the backend will
// accept. The backend's strict "must be absolute, must be canonical"
// invariant is preserved by doing this conversion client-side.
export function resolvePath (raw) {
	if (raw == null) { return raw }
	let abs
	if (raw === "~") {
		abs = OPENHANDS_HOME
	} else if (raw.startsWith("~/")) {
		abs = OPENHANDS_HOME + raw.slice(1)
	} else if (raw.startsWith("./")) {
		abs = joinAbs(OPENHANDS_CWD, raw.slice(2))
	} else if (raw.startsWith("../")) {
		abs = joinAbs(OPENHANDS_CWD, raw)
	} else if (raw.startsWith("/")) {
		abs = raw
	} else {
		// Bare relative ref (alternation 5) — same rule the server applies in
		// resolveOutboundRef: join it onto the agent CWD.
		abs = joinAbs(OPENHANDS_CWD, raw)
	}
	return normalizePath(abs)
}

function joinAbs (base, rel) {
	if (base === "/") { return "/" + rel }
	return base + "/" + rel
}

function normalizePath (p) {
	if (!p.startsWith("/")) { return p }
	const parts = p.split("/")
	const out = []
	for (const part of parts) {
		if (part === "" || part === ".") { continue }
		if (part === "..") { out.pop(); continue }
		out.push(part)
	}
	return "/" + out.join("/")
}

// URL_RE finds absolute http(s) URLs in agent message text. It stops at
// whitespace and at the delimiters that usually wrap a URL in prose; trailing
// sentence punctuation is trimmed afterwards by trimUrlTail. Exported for
// unit tests.
export const URL_RE = /https?:\/\/[^\s<>"'`]+/g

// trimUrlTail drops sentence punctuation from the end of a URL match, and a
// closing bracket only when the URL did not open it — so "…/Foo_(bar)" keeps
// its parenthesis while "(https://…)" loses the wrapping one.
function trimUrlTail (url) {
	let end = url.length
	while (end > 0) {
		const ch = url[end - 1]
		if (".,;:!?".includes(ch)) { end--; continue }
		const open = { ")": "(", "]": "[", "}": "{" }[ch]
		if (open) {
			const head = url.slice(0, end)
			if (head.split(ch).length > head.split(open).length) { end--; continue }
		}
		break
	}
	return url.slice(0, end)
}

// splitContentByPaths walks the message body and splits it into an array of
// segments — text, url, or path — so the assistant bubble can render URLs as
// links and paths as download anchors while keeping surrounding prose verbatim.
//
// URLs are extracted first so FILE_PATH_RE never sees one; each run of text
// between URLs then goes through splitTextByPaths.
//
// URL segments: { type: "url", value, href } — value is the trimmed match.
// Path segments include three fields:
//   - type:     "path"
//   - value:    the literal matched text, including any backticks/quotes
//               (so the rendered bubble preserves the agent's formatting)
//   - resolved: the canonical absolute path used to construct the download
//               URL and the suggested basename
export function splitContentByPaths (content) {
	if (!content) { return [] }
	const out = []
	const re = new RegExp(URL_RE.source, URL_RE.flags)
	let lastIndex = 0
	let match
	while ((match = re.exec(content)) !== null) {
		const href = trimUrlTail(match[0])
		if (match.index > lastIndex) {
			out.push(...splitTextByPaths(content.slice(lastIndex, match.index)))
		}
		out.push({ type: "url", value: href, href })
		lastIndex = match.index + href.length
		re.lastIndex = lastIndex
	}
	if (lastIndex < content.length) {
		out.push(...splitTextByPaths(content.slice(lastIndex)))
	}
	return out
}

// splitTextByPaths splits a URL-free run of text into text and path segments.
function splitTextByPaths (content) {
	if (!content) { return [] }
	const out = []
	// Clone so this call owns its own lastIndex — FILE_PATH_RE is global and
	// the template re-invokes this on every render. Flags are carried over so
	// the extension list stays case-insensitive.
	const re = new RegExp(FILE_PATH_RE.source, FILE_PATH_RE.flags)
	let lastIndex = 0
	let match
	while ((match = re.exec(content)) !== null) {
		// One of groups 1/2/3 is set for delimited matches; otherwise it's
		// a bare match and we strip a trailing sentence period.
		const inner = match[1] ?? match[2] ?? match[3]
		let raw, value, consumed
		if (inner != null) {
			raw = inner
			value = match[0]
			consumed = match[0].length
		} else {
			raw = match[0]
			if (raw.length > 1 && raw.endsWith(".")) {
				raw = raw.slice(0, -1)
			}
			value = raw
			consumed = raw.length
		}
		if (match.index > lastIndex) {
			out.push({ type: "text", value: content.slice(lastIndex, match.index) })
		}
		out.push({ type: "path", value, resolved: resolvePath(raw) })
		lastIndex = match.index + consumed
		// Keep the regex engine in sync when we shortened the match.
		if (consumed !== match[0].length) {
			re.lastIndex = lastIndex
		}
	}
	if (lastIndex < content.length) {
		out.push({ type: "text", value: content.slice(lastIndex) })
	}
	return out
}
