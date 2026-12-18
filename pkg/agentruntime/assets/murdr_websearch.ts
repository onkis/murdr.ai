// This websearch tool for pi runs a web search through the murdr.ai API
// (POST /api/v1/web-search), which records the credit use for the agent.
// writePiFiles (pirun.go) deploys it to the sandbox.
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { StringEnum } from "@earendil-works/pi-ai"
import { Type } from "typebox"

const REQUEST_TIMEOUT_MS = 60_000
const MAX_ERROR_BODY_CHARS = 500
const DEFAULT_NUM_RESULTS = 10

type OrganicResult = {
  title?: string
  url?: string
  displayed_url?: string
  description?: string
  position?: number
  date?: unknown
}

type NewsResult = {
  title?: string
  link?: string
  source?: string
  date?: string
  snippet?: string
  position?: number
}

type QuestionItem = {
  text?: string
  answer?: string
}

type SearchResponse = {
  organic_results?: OrganicResult[]
  news_results?: NewsResult[]
  questions?: QuestionItem[]
}

function clean(s: unknown): string {
  return typeof s === "string" ? s.replace(/\s+/g, " ").trim() : ""
}

function formatOrganic(results: OrganicResult[]): string[] {
  return results.map((r, i) => {
    const title = clean(r.title) || "(untitled)"
    const url = clean(r.url) || clean(r.displayed_url)
    const lines = [`${i + 1}. ${title} — ${url}`]
    const description = clean(r.description)
    if (description) lines.push(`   ${description}`)
    const date = clean(r.date)
    if (date) lines.push(`   Date: ${date}`)
    return lines.join("\n")
  })
}

function formatNews(results: NewsResult[]): string[] {
  return results.map((r, i) => {
    const title = clean(r.title) || "(untitled)"
    const lines = [`${i + 1}. ${title} — ${clean(r.link)}`]
    const meta = [clean(r.source), clean(r.date)].filter(Boolean).join(", ")
    if (meta) lines.push(`   ${meta}`)
    const snippet = clean(r.snippet)
    if (snippet) lines.push(`   ${snippet}`)
    return lines.join("\n")
  })
}

function formatQuestions(questions: QuestionItem[]): string[] {
  const out: string[] = []
  for (const q of questions) {
    const text = clean(q.text)
    if (!text) continue
    const answer = clean(q.answer)
    out.push(answer ? `- ${text}\n  ${answer}` : `- ${text}`)
  }
  return out
}

function formatResponse(query: string, searchType: string, body: SearchResponse): string {
  const organic = Array.isArray(body.organic_results) ? body.organic_results : []
  const news = Array.isArray(body.news_results) ? body.news_results : []
  const questions = Array.isArray(body.questions) ? body.questions : []

  const sections: string[] = []
  if (searchType === "news") {
    if (news.length === 0) return `No news results for "${query}".`
    sections.push(`News results for "${query}":\n\n${formatNews(news).join("\n")}`)
    return sections.join("\n\n")
  }

  if (organic.length === 0 && news.length === 0) {
    return `No results for "${query}".`
  }
  if (organic.length > 0) {
    sections.push(`Results for "${query}":\n\n${formatOrganic(organic).join("\n")}`)
  }
  if (news.length > 0) {
    sections.push(`Related news:\n\n${formatNews(news).join("\n")}`)
  }
  const qa = formatQuestions(questions)
  if (qa.length > 0) {
    sections.push(`People also ask:\n${qa.join("\n")}`)
  }
  return sections.join("\n\n")
}

async function search(args: {
  query: string
  search_type?: "search" | "news" | "maps"
  num_results?: number
  page?: number
}): Promise<string> {
  const base = (process.env.MURDR_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.MURDR_API_KEY ?? ""
  if (!base) return "Error: MURDR_BASE is not set in this sandbox"
  if (!key) return "Error: MURDR_API_KEY is not set in this sandbox"

  const query = clean(args.query)
  if (!query) return "Error: `query` is required"
  const searchType = args.search_type ?? "search"

  const res = await fetch(`${base}/api/v1/web-search`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Murdr-Auth": key,
    },
    body: JSON.stringify({
      query,
      search_type: searchType,
      num_results: args.num_results ?? DEFAULT_NUM_RESULTS,
      page: args.page ?? 1,
    }),
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })

  if (res.status === 402) {
    return "Error: web search failed: the credit limit for this agent or org is reached. Ask the user to add credits."
  }
  if (!res.ok) {
    const text = (await res.text()).slice(0, MAX_ERROR_BODY_CHARS)
    return `Error: web search failed (HTTP ${res.status}): ${text}`
  }
  const body = (await res.json()) as SearchResponse
  return formatResponse(query, searchType, body)
}


// text wraps a tool reply in the result shape pi expects. A reply that starts
// with "Error:" is still a normal result: the model reads it and recovers.
async function text(run: () => Promise<string> | string) {
  let out: string
  try {
    out = await run()
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e)
    out = msg.startsWith("Error:") ? msg : `Error: ${msg}`
  }
  return { content: [{ type: "text" as const, text: out }], details: {} }
}

export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "murdr_websearch",
    label: "Web search",
    description: `Search the web and return the top results (title, URL, snippet).

Each call uses murdr.ai credits, so write one specific query instead of several vague ones, and keep num_results small. Use search_type "news" for recent news and "maps" for local businesses. To read a result page, fetch its URL with curl in the bash tool.`,
    parameters: Type.Object({
      query: Type.String({ description: "The search query" }),
      search_type: Type.Optional(StringEnum(["search", "news", "maps"], { description: 'Kind of search: "search" (default), "news", or "maps"' })),
      num_results: Type.Optional(Type.Integer({ minimum: 1, maximum: 20, description: `Number of results to return, 1-20 (default ${DEFAULT_NUM_RESULTS})` })),
      page: Type.Optional(Type.Integer({ minimum: 1, description: "Results page, starting at 1" })),
    }),
    async execute(_id, args: any) {
      return text(() => search(args))
    },
  })
}
