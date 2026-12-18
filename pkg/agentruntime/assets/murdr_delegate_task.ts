import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { Type } from "typebox"

const REQUEST_TIMEOUT_MS = 30_000
const MAX_ERROR_BODY_CHARS = 800

async function delegate(args: { agent: string; task: string; expected_output?: string }): Promise<string> {
  const base = (process.env.MURDR_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.MURDR_API_KEY ?? ""
  const threadId = process.env.MURDR_THREAD_ID ?? ""
  if (!base) return "Error: MURDR_BASE is not set in this sandbox"
  if (!key) return "Error: MURDR_API_KEY is not set in this sandbox"
  if (!threadId) return "Error: MURDR_THREAD_ID is not set in this sandbox"

  const res = await fetch(`${base}/api/v1/agent/delegations`, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Murdr-Auth": key },
    body: JSON.stringify({
      agent: args.agent,
      task: args.task,
      expected_output: args.expected_output ?? "",
      thread_id: threadId,
    }),
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (!res.ok) {
    const text = (await res.text()).slice(0, MAX_ERROR_BODY_CHARS)
    try {
      const parsed = JSON.parse(text) as { error?: string }
      if (parsed.error) return `Error: ${parsed.error}`
    } catch {
      // Not JSON; fall through to the raw body.
    }
    return `Error: delegation failed (HTTP ${res.status}): ${text}`
  }
  const d = (await res.json()) as { task_id: string; specialist: { name: string; role_name: string } }
  const who = d.specialist.role_name ? `${d.specialist.name} (${d.specialist.role_name})` : d.specialist.name
  return `Delegated to ${who}: task ${d.task_id.slice(0, 8)} is queued. The result will arrive later as a new message in this conversation; you don't need to wait or poll. You can delegate other independent tasks now, or end your turn.`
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
    name: "murdr_delegate_task",
    label: "Delegate task",
    description: `Hand a task to a specialist in your working group. The specialist works on it in its own sandbox with its own tools; the result comes back to you later as a new message in this conversation.

Write the task so it stands on its own: the specialist can't see this conversation (it does remember earlier tasks you gave it). Include names, numbers, file paths and what "done" looks like. Delegate independent tasks to different specialists to run them in parallel; tasks to the same specialist run in order.`,
    parameters: Type.Object({
      agent: Type.String({ description: "The specialist's agent name or role name (see the active members of your working group)" }),
      task: Type.String({ description: "What the specialist should do, self-contained, at most 8000 characters" }),
      expected_output: Type.Optional(Type.String({ description: "What the result should contain, at most 2000 characters" })),
    }),
    async execute(_id, args: any) {
      return text(() => delegate(args))
    },
  })
}
