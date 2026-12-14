// Reading a claude.ai data export in the browser, for importing its
// conversations into an agent as threads.
//
// The export (claude.ai → Settings → Privacy → Export data) is a set of
// zips; conversations-000.zip holds conversations.json, an array of
//   { uuid, name, created_at, updated_at, chat_messages: [
//       { uuid, sender: "human" | "assistant", text, content: [blocks],
//         created_at, parent_message_uuid, attachments, files } ] }
// This file turns that into the shape the server's import endpoint takes,
//   { external_id, title, created_at, updated_at,
//     messages: [{ role: "user" | "assistant", content, created_at }] }
// so the server knows nothing about the export format.
import { strFromU8, unzipSync } from "fflate"

export const IMPORT_SOURCE_CLAUDE = "claude"

// One request holds at most this much. The server refuses more than 50
// conversations or 5000 messages, and any body over 10 MiB.
export const IMPORT_BATCH_MAX_CONVERSATIONS = 20
export const IMPORT_BATCH_MAX_MESSAGES = 2000
export const IMPORT_BATCH_MAX_CHARS = 1000000

// ClaudeExportError is a problem with the chosen file; its message is
// written for the user.
export class ClaudeExportError extends Error {}

const ROLES = { human: "user", assistant: "assistant" }

function isZip (bytes) {
	return bytes.length > 3 && bytes[0] === 0x50 && bytes[1] === 0x4b && bytes[2] === 0x03 && bytes[3] === 0x04
}

function parseConversationsJson (bytes, fileName) {
	let parsed
	try {
		parsed = JSON.parse(strFromU8(bytes))
	} catch {
		throw new ClaudeExportError(`${fileName} is not a Claude export: it could not be read as JSON.`)
	}
	if (!Array.isArray(parsed) || parsed.some(c => !c || !Array.isArray(c.chat_messages))) {
		throw new ClaudeExportError(`${fileName} is not a Claude export: it holds no conversations.`)
	}
	return parsed
}

// readClaudeExportFiles reads the chosen files (the export's
// conversations-*.zip, or a conversations.json taken out of one) and returns
// the conversations as the export has them, each once.
export async function readClaudeExportFiles (files) {
	const byId = new Map()
	for (const file of files) {
		const bytes = new Uint8Array(await file.arrayBuffer())
		let lists
		if (isZip(bytes)) {
			let entries
			try {
				// Only conversations.json is unpacked, whatever else is there.
				entries = unzipSync(bytes, { filter: entry => /(^|\/)conversations\.json$/.test(entry.name) })
			} catch {
				throw new ClaudeExportError(`${file.name} could not be opened as a zip.`)
			}
			lists = Object.values(entries).map(entry => parseConversationsJson(entry, file.name))
			if (!lists.length) {
				throw new ClaudeExportError(`${file.name} has no conversations.json. Choose the export's conversations zip.`)
			}
		} else {
			lists = [parseConversationsJson(bytes, file.name)]
		}
		for (const list of lists) {
			for (const conversation of list) {
				byId.set(conversation.uuid, conversation)
			}
		}
	}
	return [...byId.values()]
}

// liveBranch returns the messages of the branch the conversation ended on.
// Editing a prompt or regenerating a reply leaves the old messages in the
// export as a side branch: messages form a tree through
// parent_message_uuid. The live branch runs from the newest message back to
// the first.
function liveBranch (messages) {
	if (!messages.length) { return [] }
	const byId = new Map(messages.map(m => [m.uuid, m]))
	let leaf = messages[0]
	for (const m of messages) {
		if (String(m.created_at) >= String(leaf.created_at)) { leaf = m }
	}
	const branch = []
	const seen = new Set()
	for (let m = leaf; m && !seen.has(m.uuid); m = byId.get(m.parent_message_uuid)) {
		seen.add(m.uuid)
		branch.push(m)
	}
	return branch.reverse()
}

// messageContent is what the message says: its text blocks. The `text`
// field is used only for a message with no blocks at all, because for a
// reply it also holds stand-ins for tool calls and thinking, which are not
// imported. Attached files are named, not included.
function messageContent (message) {
	const blocks = Array.isArray(message.content) ? message.content : []
	const texts = blocks
		.filter(block => block?.type === "text" && typeof block.text === "string" && block.text.trim())
		.map(block => block.text.trim())
	let content = blocks.length ? texts.join("\n\n") : String(message.text || "").trim()

	const names = [...(message.attachments || []), ...(message.files || [])]
		.map(file => file?.file_name)
		.filter(Boolean)
	if (names.length) {
		content = [content, `[Attached: ${[...new Set(names)].join(", ")}]`].filter(Boolean).join("\n\n")
	}
	return content
}

// convertClaudeConversations turns the export's conversations into the
// import endpoint's shape. Conversations with nothing to import are left out.
export function convertClaudeConversations (rawConversations) {
	const converted = []
	for (const raw of rawConversations) {
		const messages = []
		for (const message of liveBranch(raw.chat_messages || [])) {
			const role = ROLES[message.sender]
			const content = messageContent(message)
			if (!role || !content || !message.created_at) { continue }
			messages.push({ role, content, created_at: message.created_at })
		}
		if (!raw.uuid || !messages.length) { continue }
		converted.push({
			external_id: raw.uuid,
			title: String(raw.name || "").trim(),
			created_at: raw.created_at || messages[0].created_at,
			updated_at: raw.updated_at || messages[messages.length - 1].created_at,
			messages
		})
	}
	return converted
}

// summarizeConversations describes what is about to be imported.
export function summarizeConversations (conversations) {
	let messages = 0
	let from = null
	let to = null
	for (const c of conversations) {
		messages += c.messages.length
		if (!from || c.created_at < from) { from = c.created_at }
		if (!to || c.updated_at > to) { to = c.updated_at }
	}
	return { conversations: conversations.length, messages, from, to }
}

// batchConversations splits the conversations into requests, in order. A
// conversation larger than a batch goes alone.
export function batchConversations (conversations, {
	maxConversations = IMPORT_BATCH_MAX_CONVERSATIONS,
	maxMessages = IMPORT_BATCH_MAX_MESSAGES,
	maxChars = IMPORT_BATCH_MAX_CHARS
} = {}) {
	const batches = []
	let batch = []
	let messages = 0
	let chars = 0
	for (const conversation of conversations) {
		const size = JSON.stringify(conversation).length
		const full = batch.length >= maxConversations ||
			messages + conversation.messages.length > maxMessages ||
			chars + size > maxChars
		if (batch.length && full) {
			batches.push(batch)
			batch = []
			messages = 0
			chars = 0
		}
		batch.push(conversation)
		messages += conversation.messages.length
		chars += size
	}
	if (batch.length) { batches.push(batch) }
	return batches
}
