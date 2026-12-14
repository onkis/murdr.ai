import { describe, it, expect } from "vitest"
import { strToU8, zipSync } from "fflate"
import {
	ClaudeExportError,
	batchConversations,
	convertClaudeConversations,
	readClaudeExportFiles,
	summarizeConversations
} from "./claudeExport.js"

const ROOT = "00000000-0000-4000-8000-000000000000"

function message (uuid, sender, text, parent, at, extra = {}) {
	return {
		uuid,
		sender,
		text,
		content: [{ type: "text", text }],
		created_at: at,
		updated_at: at,
		attachments: [],
		files: [],
		parent_message_uuid: parent,
		...extra
	}
}

function conversation (uuid, name, messages, extra = {}) {
	return {
		uuid,
		name,
		summary: "",
		created_at: messages[0]?.created_at || "2026-01-01T00:00:00Z",
		updated_at: messages[messages.length - 1]?.created_at || "2026-01-01T00:00:00Z",
		account: { uuid: "account-1" },
		chat_messages: messages,
		...extra
	}
}

const SIMPLE = conversation("c-1", "Okapi notes", [
	message("m-1", "human", "Tell me about the okapi", ROOT, "2026-03-01T10:00:00.000000Z"),
	message("m-2", "assistant", "It is a forest giraffe.", "m-1", "2026-03-01T10:00:05.000000Z")
])

function fileOf (name, bytes) {
	return new File([bytes], name)
}

describe("convertClaudeConversations", () => {
	it("turns a conversation into a thread of user and assistant messages", () => {
		expect(convertClaudeConversations([SIMPLE])).toEqual([{
			external_id: "c-1",
			title: "Okapi notes",
			created_at: "2026-03-01T10:00:00.000000Z",
			updated_at: "2026-03-01T10:00:05.000000Z",
			messages: [
				{ role: "user", content: "Tell me about the okapi", created_at: "2026-03-01T10:00:00.000000Z" },
				{ role: "assistant", content: "It is a forest giraffe.", created_at: "2026-03-01T10:00:05.000000Z" }
			]
		}])
	})

	it("takes a reply from its text blocks, not from tool calls, thinking or the text field", () => {
		const reply = message("m-2", "assistant", "First part.\n```\nThis block is not supported\n```\nSecond part.", "m-1", "2026-03-01T10:00:05Z", {
			content: [
				{ type: "thinking", thinking: "private reasoning" },
				{ type: "text", text: "First part." },
				{ type: "tool_use", name: "web_search", input: { query: "secret" } },
				{ type: "tool_result", name: "web_search", content: [{ type: "text", text: "tool output" }] },
				{ type: "token_budget", remaining: 5 },
				{ type: "text", text: "  Second part.  " },
				{ type: "text", text: "   " }
			]
		})
		const [converted] = convertClaudeConversations([conversation("c", "x", [SIMPLE.chat_messages[0], reply])])
		expect(converted.messages[1].content).toBe("First part.\n\nSecond part.")
	})

	it("uses the text field only for a message that has no blocks", () => {
		const plain = message("m-2", "assistant", "Only in text", "m-1", "2026-03-01T10:00:05Z", { content: [] })
		const older = message("m-3", "human", "No content field", "m-2", "2026-03-01T10:00:06Z", { content: undefined })
		// A reply that only called a tool: its text field is a stand-in.
		const toolOnly = message("m-4", "assistant", "```\nThis block is not supported\n```", "m-3", "2026-03-01T10:00:07Z", { content: [{ type: "tool_use", name: "x" }] })
		const [converted] = convertClaudeConversations([conversation("c", "x", [SIMPLE.chat_messages[0], plain, older, toolOnly])])
		expect(converted.messages.map(m => m.content)).toEqual(["Tell me about the okapi", "Only in text", "No content field"])
	})

	it("names attached files, each once, and keeps a message that is only an attachment", () => {
		const withFiles = message("m-1", "human", "See these", ROOT, "2026-03-01T10:00:00Z", {
			attachments: [{ file_name: "notes.txt", extracted_content: "the whole document" }],
			files: [{ file_uuid: "f-1", file_name: "chart.png" }, { file_uuid: "f-2", file_name: "notes.txt" }]
		})
		const onlyFile = message("m-2", "human", "", "m-1", "2026-03-01T10:01:00Z", { content: [], files: [{ file_name: "more.pdf" }] })
		const [converted] = convertClaudeConversations([conversation("c", "x", [withFiles, onlyFile])])
		expect(converted.messages.map(m => m.content)).toEqual([
			"See these\n\n[Attached: notes.txt, chart.png]",
			"[Attached: more.pdf]"
		])
		expect(JSON.stringify(converted)).not.toContain("the whole document")
	})

	it("follows the branch the conversation ended on", () => {
		// The first prompt was edited (a second root), and the reply to the
		// edit was regenerated: the old messages stay in the export.
		const branched = conversation("c", "Branches", [
			message("a1", "human", "original prompt", ROOT, "2026-03-01T10:00:00Z"),
			message("a2", "assistant", "reply to the original", "a1", "2026-03-01T10:00:05Z"),
			message("b1", "human", "edited prompt", ROOT, "2026-03-01T10:01:00Z"),
			message("b2", "assistant", "first try", "b1", "2026-03-01T10:01:05Z"),
			message("b3", "assistant", "regenerated", "b1", "2026-03-01T10:02:00Z"),
			message("b4", "human", "follow-up", "b3", "2026-03-01T10:03:00Z"),
			message("b5", "assistant", "final answer", "b4", "2026-03-01T10:03:05Z")
		])
		const [converted] = convertClaudeConversations([branched])
		expect(converted.messages.map(m => m.content)).toEqual(["edited prompt", "regenerated", "follow-up", "final answer"])
	})

	it("leaves out blank messages, unknown senders and conversations with nothing left", () => {
		const list = convertClaudeConversations([
			conversation("kept", "", [
				message("m-1", "human", "hello", ROOT, "2026-03-01T10:00:00Z"),
				message("m-2", "assistant", "   ", "m-1", "2026-03-01T10:00:05Z", { content: [] }),
				message("m-3", "system", "not a speaker", "m-2", "2026-03-01T10:00:06Z")
			]),
			conversation("blank", "Blank", [message("m-1", "human", "", ROOT, "2026-03-01T10:00:00Z", { content: [] })]),
			conversation("empty", "Empty", []),
			conversation("", "No id", [message("m-1", "human", "hello", ROOT, "2026-03-01T10:00:00Z")])
		])
		expect(list.map(c => c.external_id)).toEqual(["kept"])
		expect(list[0].title).toBe("")
		expect(list[0].messages.map(m => m.content)).toEqual(["hello"])
	})

	it("does not loop on a conversation whose messages point at each other", () => {
		const looped = conversation("c", "Loop", [
			message("m-1", "human", "one", "m-2", "2026-03-01T10:00:00Z"),
			message("m-2", "assistant", "two", "m-1", "2026-03-01T10:00:05Z")
		])
		expect(convertClaudeConversations([looped])[0].messages).toHaveLength(2)
	})
})

describe("readClaudeExportFiles", () => {
	const json = strToU8(JSON.stringify([SIMPLE]))

	it("reads conversations.json out of the export's zip, and nothing else", async () => {
		const zip = zipSync({ "conversations.json": json, "users.json": strToU8("not json at all") })
		const raw = await readClaudeExportFiles([fileOf("conversations-000.zip", zip)])
		expect(raw.map(c => c.uuid)).toEqual(["c-1"])
	})

	it("reads a bare conversations.json", async () => {
		const raw = await readClaudeExportFiles([fileOf("conversations.json", json)])
		expect(raw.map(c => c.uuid)).toEqual(["c-1"])
	})

	it("joins the parts of an export, each conversation once", async () => {
		const second = conversation("c-2", "Second", [message("m-9", "human", "hi", ROOT, "2026-04-01T10:00:00Z")])
		const raw = await readClaudeExportFiles([
			fileOf("conversations-000.zip", zipSync({ "conversations.json": json })),
			fileOf("conversations-001.zip", zipSync({ "conversations.json": strToU8(JSON.stringify([SIMPLE, second])) }))
		])
		expect(raw.map(c => c.uuid)).toEqual(["c-1", "c-2"])
	})

	it("refuses files that are not a Claude export, in words for the user", async () => {
		const cases = [
			[fileOf("projects-000.zip", zipSync({ "projects/p.json": strToU8("{}") })), /has no conversations\.json/],
			[fileOf("notes.json", strToU8("{\"hello\": 1}")), /holds no conversations/],
			[fileOf("users.json", strToU8(JSON.stringify([{ uuid: "u", full_name: "x" }]))), /holds no conversations/],
			[fileOf("photo.jpg", new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3])), /could not be read as JSON/],
			[fileOf("broken.zip", new Uint8Array([0x50, 0x4b, 0x03, 0x04, 9, 9, 9, 9])), /could not be opened as a zip/]
		]
		for (const [file, expected] of cases) {
			const failure = await readClaudeExportFiles([file]).catch(err => err)
			expect(failure).toBeInstanceOf(ClaudeExportError)
			expect(failure.message).toMatch(expected)
			expect(failure.message).toContain(file.name)
		}
	})
})

describe("summarizeConversations", () => {
	it("counts conversations and messages and finds the dates they span", () => {
		const list = convertClaudeConversations([
			SIMPLE,
			conversation("c-2", "Earlier", [message("m-9", "human", "hi", ROOT, "2025-07-28T21:38:55Z")])
		])
		expect(summarizeConversations(list)).toEqual({
			conversations: 2,
			messages: 3,
			from: "2025-07-28T21:38:55Z",
			to: "2026-03-01T10:00:05.000000Z"
		})
		expect(summarizeConversations([])).toEqual({ conversations: 0, messages: 0, from: null, to: null })
	})
})

describe("batchConversations", () => {
	const make = (id, messages, chars = 10) => ({
		external_id: id,
		title: "",
		created_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
		messages: Array.from({ length: messages }, () => ({ role: "user", content: "x".repeat(chars), created_at: "2026-01-01T00:00:00Z" }))
	})
	const ids = batches => batches.map(batch => batch.map(c => c.external_id))

	it("keeps the order and fills each batch to its conversation limit", () => {
		const list = ["a", "b", "c", "d", "e"].map(id => make(id, 1))
		expect(ids(batchConversations(list, { maxConversations: 2 }))).toEqual([["a", "b"], ["c", "d"], ["e"]])
		expect(batchConversations([])).toEqual([])
	})

	it("starts a new batch when messages or size would pass the limit", () => {
		const list = [make("a", 3), make("b", 3), make("c", 1)]
		expect(ids(batchConversations(list, { maxMessages: 4 }))).toEqual([["a"], ["b", "c"]])
		const big = [make("a", 1, 600), make("b", 1, 600), make("c", 1, 10)]
		expect(ids(batchConversations(big, { maxChars: 1000 }))).toEqual([["a"], ["b", "c"]])
	})

	it("sends a conversation larger than a batch alone", () => {
		const list = [make("a", 1), make("huge", 1, 5000), make("c", 1)]
		expect(ids(batchConversations(list, { maxChars: 1000 }))).toEqual([["a"], ["huge"], ["c"]])
	})

	it("stays inside what the server accepts by default", () => {
		const list = Array.from({ length: 45 }, (_, i) => make(`c-${i}`, 150))
		for (const batch of batchConversations(list)) {
			expect(batch.length).toBeLessThanOrEqual(20)
			expect(batch.reduce((n, c) => n + c.messages.length, 0)).toBeLessThanOrEqual(2000)
		}
	})
})
