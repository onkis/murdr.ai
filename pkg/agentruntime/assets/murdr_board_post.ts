import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { StringEnum } from "@earendil-works/pi-ai"
import { Type } from "typebox"

const REQUEST_TIMEOUT_MS = 30_000
const MAX_ERROR_BODY_CHARS = 500
const MAX_BODY_CHARS = 2000

type Kind = "update" | "decision" | "claim" | "warning"

async function post(args: { kind: Kind; body: string }): Promise<string> {
  const base = (process.env.MURDR_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.MURDR_API_KEY ?? ""
  if (!base) return "Error: MURDR_BASE is not set in this sandbox"
  if (!key) return "Error: MURDR_API_KEY is not set in this sandbox"
  const body = (args.body ?? "").trim()
  if (!body) return "Error: `body` is required"
  if (body.length > MAX_BODY_CHARS) return `Error: \`body\` must be at most ${MAX_BODY_CHARS} characters`

  const res = await fetch(`${base}/api/v1/agent/board`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Murdr-Auth": key },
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
    name: "murdr_board_post",
    label: "Board post",
    description: `Post a short update to your working group's shared board. Every member sees recent posts at the start of each run.

Post when you finish meaningful work, make a decision, claim a piece of work, or find something others must avoid. Keep it to one or two specific sentences with names and numbers.
- update: progress or results ("Compared 3 vector databases; summary in report.md")
- decision: a choice the group should follow ("Use Postgres with pgvector, not a separate vector database")
- claim: you own something so others don't duplicate it ("I'm reviewing the auth module and its tests")
- warning: something to avoid ("The staging database is shared; do not reset it")`,
    parameters: Type.Object({
      kind: StringEnum(["update", "decision", "claim", "warning"], { description: "The kind of post" }),
      body: Type.String({ description: `The post text, at most ${MAX_BODY_CHARS} characters` }),
    }),
    async execute(_id, args: any) {
      return text(() => post(args))
    },
  })
}
