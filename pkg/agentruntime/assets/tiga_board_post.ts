import { tool } from "@opencode-ai/plugin"

const REQUEST_TIMEOUT_MS = 30_000
const MAX_ERROR_BODY_CHARS = 500
const MAX_BODY_CHARS = 2000

type Kind = "update" | "decision" | "claim" | "warning"

async function post(args: { kind: Kind; body: string }): Promise<string> {
  const base = (process.env.TIGA_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.TIGA_API_KEY ?? ""
  if (!base) return "Error: TIGA_BASE is not set in this sandbox"
  if (!key) return "Error: TIGA_API_KEY is not set in this sandbox"
  const body = (args.body ?? "").trim()
  if (!body) return "Error: `body` is required"
  if (body.length > MAX_BODY_CHARS) return `Error: \`body\` must be at most ${MAX_BODY_CHARS} characters`

  const res = await fetch(`${base}/api/v1/agent/board`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Tiga-Auth": key },
    body: JSON.stringify({ kind: args.kind, body }),
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (res.status === 403) {
    return "Error: this agent is not an active member of a working group, so it has no board."
  }
  if (!res.ok) {
    const text = (await res.text()).slice(0, MAX_ERROR_BODY_CHARS)
    return `Error: posting to the board failed (HTTP ${res.status}): ${text}`
  }
  const created = (await res.json()) as { id: string; kind: string }
  return `Posted to the working group board (${created.kind}, id ${created.id}).`
}

export default tool({
  description: `Post a short update to your working group's shared board. Every member sees recent posts at the start of each run.

Post when you finish meaningful work, make a decision, claim a piece of work, or find something others must avoid. Keep it to one or two specific sentences with names and numbers.
- update: progress or results ("Compared 3 vector databases; summary in report.md")
- decision: a choice the group should follow ("Use Postgres with pgvector, not a separate vector database")
- claim: you own something so others don't duplicate it ("I'm reviewing the auth module and its tests")
- warning: something to avoid ("The staging database is shared; do not reset it")`,
  args: {
    kind: tool.schema.enum(["update", "decision", "claim", "warning"]).describe("The kind of post"),
    body: tool.schema.string().describe(`The post text, at most ${MAX_BODY_CHARS} characters`),
  },
  async execute(args) {
    try {
      return await post(args)
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      return msg.startsWith("Error:") ? msg : `Error: ${msg}`
    }
  },
})
