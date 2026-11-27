import { tool } from "@opencode-ai/plugin"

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
  const base = (process.env.TIGA_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.TIGA_API_KEY ?? ""
  if (!base) return "Error: TIGA_BASE is not set in this sandbox"
  if (!key) return "Error: TIGA_API_KEY is not set in this sandbox"

  const params = new URLSearchParams()
  if (args.before) params.set("before", args.before)
  if (args.limit) params.set("limit", String(args.limit))
  if (args.q) params.set("q", args.q)
  const qs = params.toString()
  const res = await fetch(`${base}/api/v1/agent/board${qs ? `?${qs}` : ""}`, {
    headers: { "X-Tiga-Auth": key },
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
  if (data.next_before) out.push(`Older posts exist: call tiga_board_read with before="${data.next_before}".`)
  return out.join("\n")
}

export default tool({
  description: `Read your working group's shared board, newest first. Recent posts are already in your instructions; use this for older posts or to search (for example, everything mentioning an account before you contact it).`,
  args: {
    before: tool.schema.string().optional().describe("Return posts older than this post id (from a previous call)"),
    limit: tool.schema.number().int().min(1).max(50).optional().describe("Number of posts, 1-50 (default 20)"),
    q: tool.schema.string().optional().describe("Only posts whose text contains this"),
  },
  async execute(args) {
    try {
      return await read(args)
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e)
      return msg.startsWith("Error:") ? msg : `Error: ${msg}`
    }
  },
})
