import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { Type } from "typebox"

const REQUEST_TIMEOUT_MS = 30_000
const MAX_ERROR_BODY_CHARS = 500

type Post = {
  id: string
  kind: string
  body: string
  created_at: string
  pinned_at: string | null
  author_kind: string
  author_name: string
  author_role_name: string
}

function line(p: Post): string {
  const when = p.created_at.slice(0, 16).replace("T", " ")
  const who = p.author_kind === "user"
    ? `${p.author_name} (user)`
    : p.author_role_name ? `${p.author_name} (${p.author_role_name})` : p.author_name
  const pin = p.pinned_at ? " [pinned]" : ""
  return `- [${p.kind}]${pin} ${when} · ${who}: ${p.body.replace(/\s+/g, " ").trim()}`
}

async function read(args: { before?: string; limit?: number; q?: string }): Promise<string> {
  const base = (process.env.MURDR_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.MURDR_API_KEY ?? ""
  if (!base) return "Error: MURDR_BASE is not set in this sandbox"
  if (!key) return "Error: MURDR_API_KEY is not set in this sandbox"

  const params = new URLSearchParams()
  if (args.before) params.set("before", args.before)
  if (args.limit) params.set("limit", String(args.limit))
  if (args.q) params.set("q", args.q)
  const qs = params.toString()
  const res = await fetch(`${base}/api/v1/agent/board${qs ? `?${qs}` : ""}`, {
    headers: { "X-Murdr-Auth": key },
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (res.status === 403) {
    return "Error: this agent is not an active member of a working group, so it has no board."
  }
  if (!res.ok) {
    const text = (await res.text()).slice(0, MAX_ERROR_BODY_CHARS)
    return `Error: reading the board failed (HTTP ${res.status}): ${text}`
  }
  const data = (await res.json()) as { posts: Post[]; next_before: string | null }
  if (data.posts.length === 0) return args.q ? `No board posts match "${args.q}".` : "No board posts."
  const out = [`${data.posts.length} board posts, newest first:`, ...data.posts.map(line)]
  if (data.next_before) out.push(`Older posts exist: call murdr_board_read with before="${data.next_before}".`)
  return out.join("\n")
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
    name: "murdr_board_read",
    label: "Board read",
    description: `Read your working group's shared board, newest first. Recent posts are already in your instructions; use this for older posts or to search (for example, everything mentioning an account before you contact it).`,
    parameters: Type.Object({
      before: Type.Optional(Type.String({ description: "Return posts older than this post id (from a previous call)" })),
      limit: Type.Optional(Type.Integer({ minimum: 1, maximum: 50, description: "Number of posts, 1-50 (default 20)" })),
      q: Type.Optional(Type.String({ description: "Only posts whose text contains this" })),
    }),
    async execute(_id, args: any) {
      return text(() => read(args))
    },
  })
}
