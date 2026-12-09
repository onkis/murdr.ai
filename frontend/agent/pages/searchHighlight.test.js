import { describe, it, expect } from "vitest"
import { splitHighlights } from "./searchHighlight.js"

describe("splitHighlights", () => {
	it("marks each place a term appears, whatever its case", () => {
		expect(splitHighlights("Deploy the deploy.log", "DEPLOY")).toEqual([
			{ text: "Deploy", match: true },
			{ text: " the ", match: false },
			{ text: "deploy", match: true },
			{ text: ".log", match: false }
		])
	})

	it("marks every term of the query", () => {
		const parts = splitHighlights("restart the sandbox service", "  service   restart ")
		expect(parts.filter(p => p.match).map(p => p.text)).toEqual(["restart", "service"])
		expect(parts.map(p => p.text).join("")).toBe("restart the sandbox service")
	})

	it("prefers the longer of two terms that start alike", () => {
		const parts = splitHighlights("a sandboxd here", "sand sandboxd")
		expect(parts.filter(p => p.match).map(p => p.text)).toEqual(["sandboxd"])
	})

	it("reads the query as text, not as a pattern", () => {
		expect(splitHighlights("100% (a.b) [x]", ".").filter(p => p.match).map(p => p.text)).toEqual(["."])
		expect(splitHighlights("cost is $5 (est.)", "$5 (est.)").filter(p => p.match).map(p => p.text)).toEqual(["$5", "(est.)"])
	})

	it("returns the text unmarked when nothing matches or the query is blank", () => {
		expect(splitHighlights("hello", "zzz")).toEqual([{ text: "hello", match: false }])
		expect(splitHighlights("hello", "  ")).toEqual([{ text: "hello", match: false }])
		expect(splitHighlights("", "hello")).toEqual([])
	})
})
