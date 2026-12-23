import { describe, it, expect } from "vitest"
import katex from "katex"
import { renderMarkdown } from "./markdown.js"

const downloadHref = path => `/files?path=${encodeURIComponent(path)}`

function render (content, options = {}) {
	const { blocks, hasMath } = renderMarkdown(content, { downloadHref, ...options })
	const el = document.createElement("div")
	el.innerHTML = blocks.join("")
	return { el, blocks, hasMath }
}

describe("renderMarkdown", () => {
	it("renders headings, emphasis, lists, quotes and rules, one entry per block", () => {
		const { el, blocks } = render("## Title\n\nSome **bold** text\n\n1. one\n   - nested\n2. two\n\n> quote\n\n---")
		expect(blocks).toHaveLength(5)
		expect(el.querySelector("h2").textContent).toBe("Title")
		expect(el.querySelector("strong").textContent).toBe("bold")
		expect(el.querySelector("ol > li > ul > li").textContent).toBe("nested")
		expect(el.querySelector("blockquote").textContent.trim()).toBe("quote")
		expect(el.querySelector("hr")).not.toBeNull()
	})

	it("keeps single line breaks", () => {
		expect(render("one\ntwo").el.querySelectorAll("br")).toHaveLength(1)
	})

	it("renders tables in a scroll container", () => {
		const { el } = render("| a | b |\n|---|--:|\n| 1 |  |")
		expect(el.querySelectorAll(".md-table th")).toHaveLength(2)
		expect(el.querySelectorAll(".md-table td")).toHaveLength(2)
	})

	it("returns nothing for empty content", () => {
		expect(render("").blocks).toEqual([])
		expect(render(null).blocks).toEqual([])
	})

	describe("code", () => {
		it("highlights a labelled fence and names its language", () => {
			const { el } = render("```python\nfor x in y:\n    pass\n```")
			expect(el.querySelector(".md-code-head span").textContent).toBe("python")
			expect(el.querySelector(".hljs-keyword").textContent).toBe("for")
			expect(el.querySelector("code").textContent).toBe("for x in y:\n    pass\n")
		})

		it.each(["sh", "shell", "js", "ts", "html", "yml"])("knows the alias %s", lang => {
			expect(render("```" + lang + "\necho \"a\" <b c=\"d\">\n```").el.querySelector("[class^=hljs-]")).not.toBeNull()
		})

		it.each(["", "nosuchlang"])("shows a fence labelled %j as plain escaped text", lang => {
			const { el } = render("```" + lang + "\nif <b>x</b>\n```")
			expect(el.querySelector("code").children).toHaveLength(0)
			expect(el.querySelector("code").textContent).toBe("if <b>x</b>\n")
		})

		it("renders a fence that is still streaming", () => {
			expect(render("```go\nfunc a() {").el.querySelector(".hljs-keyword").textContent).toBe("func")
		})

		it("makes no links inside fences", () => {
			expect(render("```\n/tmp/a.csv https://example.com\n```").el.querySelector("a")).toBeNull()
		})
	})

	describe("links", () => {
		it("links bare URLs without the trailing period", () => {
			const a = render("See https://example.com/a_b_c.").el.querySelector("a")
			expect(a.getAttribute("href")).toBe("https://example.com/a_b_c")
			expect(a.getAttribute("target")).toBe("_blank")
			expect(a.getAttribute("rel")).toBe("noopener noreferrer")
		})

		it("makes file paths in text and inline code downloads", () => {
			const links = render("wrote uploads/my_new_file.csv and `/tmp/my file.csv`").el.querySelectorAll("a[download]")
			expect([...links].map(a => a.getAttribute("href"))).toEqual([
				downloadHref("/home/workspace/uploads/my_new_file.csv"),
				downloadHref("/tmp/my file.csv")
			])
			expect(links[1].getAttribute("download")).toBe("my file.csv")
			expect(links[1].querySelector("code").textContent).toBe("/tmp/my file.csv")
		})

		it("leaves other inline code alone", () => {
			const { el } = render("run `ls /tmp`")
			expect(el.querySelector("a")).toBeNull()
			expect(el.querySelector("code").textContent).toBe("ls /tmp")
		})

		it("does not take a slash between words for a path", () => {
			const { el } = render("the `deb`/`deb-src` lines, `a`/b, and/or this / that")
			expect(el.querySelector("a")).toBeNull()
			expect(el.textContent.trim()).toBe("the deb/deb-src lines, a/b, and/or this / that")
		})

		it("resolves Markdown links to files and does not nest links", () => {
			const { el } = render("[report](uploads/r.csv) [https://a.com](https://b.com)")
			const links = el.querySelectorAll("a")
			expect(links).toHaveLength(2)
			expect(links[0].getAttribute("href")).toBe(downloadHref("/home/workspace/uploads/r.csv"))
			expect(links[1].getAttribute("href")).toBe("https://b.com")
		})

		it("drops a link to a relative page but keeps its text", () => {
			const { el } = render("[settings](settings) and [top](#top)")
			expect(el.querySelector("a")).toBeNull()
			expect(el.textContent.trim()).toBe("settings and top")
		})
	})

	describe("untrusted content", () => {
		it("escapes raw HTML", () => {
			const { el } = render("<img src=x onerror=alert(1)>\n\nhi <script>alert(1)</script>")
			expect(el.querySelector("img, script")).toBeNull()
			expect(el.textContent).toContain("<script>")
		})

		it.each([
			"[x](javascript:alert(1))",
			"[x](data:text/html,hi)",
			"[x](vbscript:a)"
		])("makes no link of %s", content => {
			expect(render(content).el.querySelector("a")).toBeNull()
		})

		it("escapes a language name and a path", () => {
			const { el } = render("```\"><img/src=x>\na\n```\n\n`/tmp/\"><img src=x>`")
			expect(el.querySelector("img")).toBeNull()
		})

		it("never loads an image", () => {
			const { el } = render("![chart](https://evil.example/?q=secret) [![a](https://e.com/i.png)](https://b.com)")
			expect(el.querySelector("img")).toBeNull()
			const links = el.querySelectorAll("a")
			expect(links).toHaveLength(2)
			expect(links[0].textContent).toBe("chart")
			expect(links[1].textContent).toBe("a")
		})
	})

	describe("math", () => {
		const inline = "weights \\( \\theta_i \\) and \\(a_b\\)"
		const block = "1. evaluate:\n   \\[\n   R_i\n   = R(\\theta)\n   \\]\n2. next"

		it("shows the source until KaTeX is loaded", () => {
			const { el, hasMath } = render(inline)
			expect(hasMath).toBe(true)
			expect(el.textContent.trim()).toBe(inline)
			expect(el.querySelector("em")).toBeNull()
		})

		it("typesets inline and display formulas", () => {
			expect(render(inline, { katex }).el.querySelectorAll(".katex")).toHaveLength(2)
			const { el } = render(block, { katex })
			expect(el.querySelectorAll("ol > li")).toHaveLength(2)
			expect(el.querySelector("li .katex-display")).not.toBeNull()
			expect(el.querySelector("h1")).toBeNull()
			expect(render("$$x^2$$", { katex }).el.querySelector(".katex-display")).not.toBeNull()
			expect(render("so \\[x\\] holds", { katex }).el.querySelector(".katex-display")).not.toBeNull()
		})

		it("leaves prices, code and unfinished formulas alone", () => {
			for (const content of ["from $5 to $10", "`\\(x\\)`", "so \\( \\theta", "so\n\\[\nx"]) {
				const { el, hasMath } = render(content, { katex })
				expect(hasMath).toBe(false)
				expect(el.querySelector(".katex")).toBeNull()
			}
			expect(render("so \\( x").el.textContent.trim()).toBe("so \\( x")
		})

		it("survives invalid LaTeX and refuses links in it", () => {
			expect(render("\\(\\frac{\\)", { katex }).el.textContent).toContain("\\frac{")
			expect(render("\\(\\href{javascript:alert(1)}{x}\\)", { katex }).el.querySelector("a")).toBeNull()
		})
	})
})
