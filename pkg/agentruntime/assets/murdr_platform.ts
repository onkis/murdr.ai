import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { Type } from "typebox"

const REQUEST_TIMEOUT_MS = 60_000
const MAX_ERROR_BODY_CHARS = 800

type Agent = {
  id: string
  name: string
  model: string
  role_name: string
  role_description: string
  status: string
  is_self: boolean
  working_group: string
}

type Member = {
  id: string
  agent_config_id: string
  agent_name: string
  role_name: string
  role: string
  is_active: boolean
}

type Group = { id: string; name: string; description: string; members: Member[] }

// call sends one request to the platform API and returns the parsed body, or
// throws an Error whose message starts with "Error:" for the model to read.
async function call(method: string, path: string, body?: unknown): Promise<any> {
  const base = (process.env.MURDR_BASE ?? "").replace(/\/+$/, "")
  const key = process.env.MURDR_API_KEY ?? ""
  if (!base) throw new Error("Error: MURDR_BASE is not set in this sandbox")
  if (!key) throw new Error("Error: MURDR_API_KEY is not set in this sandbox")

  const headers: Record<string, string> = { "X-Murdr-Auth": key }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  const res = await fetch(`${base}/api/v1/agent/platform${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  })
  if (res.ok) return res.json()

  const raw = (await res.text()).slice(0, MAX_ERROR_BODY_CHARS)
  try {
    const parsed = JSON.parse(raw) as { error?: string; agent_id?: string }
    if (parsed.error) {
      const existing = parsed.agent_id ? ` (agent id ${parsed.agent_id})` : ""
      throw new Error(`Error: ${parsed.error}${existing}`)
    }
  } catch (e) {
    if (e instanceof Error && e.message.startsWith("Error:")) throw e
    // Not JSON; fall through to the raw body.
  }
  throw new Error(`Error: the request failed (HTTP ${res.status}): ${raw}`)
}

function agentLine(a: Agent): string {
  const parts = [`${a.name}${a.is_self ? " (you)" : ""}`, `id ${a.id}`, `model ${a.model || "unset"}`, a.status]
  if (a.role_name) parts.push(`role: ${a.role_name}`)
  if (a.working_group) parts.push(`group: ${a.working_group}`)
  return `- ${parts.join(" · ")}`
}

function groupText(g: Group): string {
  const head = `Working group "${g.name}" (id ${g.id})${g.description ? `: ${g.description}` : ""}`
  if (g.members.length === 0) return `${head}\n  no members`
  const members = g.members.map((m) => {
    const role = m.role_name ? `, role: ${m.role_name}` : ""
    return `  - ${m.agent_name} · ${m.role}${m.is_active ? "" : " (inactive)"}${role} · member id ${m.id} · agent id ${m.agent_config_id}`
  })
  return [head, ...members].join("\n")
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

const memberRole = Type.String({
  description: 'Either "lead" or "specialist". The lead delegates tasks; specialists receive them. A group has at most one lead.',
})

export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "murdr_agents_list",
    label: "List agents",
    description: "List the murdr.ai agents your owner can see, with their ids, models, roles and working groups. Call it before creating an agent or adding one to a group.",
    parameters: Type.Object({}),
    async execute() {
      return text(async () => {
        const agents = (await call("GET", "/agents")) as Agent[]
        return agents.length === 0 ? "No agents." : [`${agents.length} agents:`, ...agents.map(agentLine)].join("\n")
      })
    },
  })

  pi.registerTool({
    name: "murdr_agent_create",
    label: "Create agent",
    description: `Create a new murdr.ai agent with its own sandbox. It belongs to your owner and starts with no instructions and no memory of this conversation: to brief it, add it to a working group and delegate a task to it.

Only create an agent when the user asked for one in this conversation. An agent with the same name is not created twice; the error gives the existing agent's id.`,
    parameters: Type.Object({
      name: Type.String({ description: "The agent's name, at most 120 characters, unique among your owner's agents" }),
      model: Type.Optional(Type.String({ description: "Model id, e.g. the model of an agent in murdr_agents_list. Leave out to use your own model." })),
      role_name: Type.Optional(Type.String({ description: "Its specialty in a working group, e.g. Researcher, at most 60 characters" })),
      role_description: Type.Optional(Type.String({ description: "What the role covers, at most 1000 characters; the lead sees it when choosing whom to delegate to" })),
    }),
    async execute(_id, args: any) {
      return text(async () => {
        const a = (await call("POST", "/agents", args)) as Agent
        return `Created agent ${a.name} (id ${a.id}, model ${a.model}, ${a.status}). Its sandbox may take a minute to start.`
      })
    },
  })

  pi.registerTool({
    name: "murdr_groups_list",
    label: "List working groups",
    description: "List the working groups with their members, member ids and roles.",
    parameters: Type.Object({}),
    async execute() {
      return text(async () => {
        const groups = (await call("GET", "/working-groups")) as Group[]
        return groups.length === 0 ? "No working groups." : groups.map(groupText).join("\n\n")
      })
    },
  })

  pi.registerTool({
    name: "murdr_group_create",
    label: "Create working group",
    description: "Create an empty working group. Add members with murdr_group_add_member. Only create a group when the user asked for one in this conversation.",
    parameters: Type.Object({
      name: Type.String({ description: "The group's name, at most 120 characters, unique in the team" }),
      description: Type.Optional(Type.String({ description: "What the group is for" })),
    }),
    async execute(_id, args: any) {
      return text(async () => groupText((await call("POST", "/working-groups", args)) as Group))
    },
  })

  pi.registerTool({
    name: "murdr_group_add_member",
    label: "Add group member",
    description: "Add an agent to a working group as its lead or as a specialist. An agent can be in one group only. The member is active at once; a new lead gets the delegate tool from its next message, so if you add yourself as lead, delegate in your next turn.",
    parameters: Type.Object({
      group_id: Type.String({ description: "The working group's id" }),
      agent_id: Type.String({ description: "The agent's id (see murdr_agents_list); your own id to add yourself" }),
      role: memberRole,
    }),
    async execute(_id, args: any) {
      return text(async () =>
        groupText((await call("POST", `/working-groups/${encodeURIComponent(args.group_id)}/members`, { agent_id: args.agent_id, role: args.role })) as Group),
      )
    },
  })

  pi.registerTool({
    name: "murdr_group_update_member",
    label: "Update group member",
    description: "Change a working-group member's role, or switch it on or off. An inactive member stays listed but takes no part in the group.",
    parameters: Type.Object({
      group_id: Type.String({ description: "The working group's id" }),
      member_id: Type.String({ description: "The member id from murdr_groups_list (not the agent id)" }),
      role: Type.Optional(memberRole),
      is_active: Type.Optional(Type.Boolean({ description: "false switches the member off, true back on" })),
    }),
    async execute(_id, args: any) {
      return text(async () => {
        const body: Record<string, unknown> = {}
        if (args.role !== undefined) body.role = args.role
        if (args.is_active !== undefined) body.is_active = args.is_active
        const path = `/working-groups/${encodeURIComponent(args.group_id)}/members/${encodeURIComponent(args.member_id)}`
        return groupText((await call("PATCH", path, body)) as Group)
      })
    },
  })

  pi.registerTool({
    name: "murdr_group_remove_member",
    label: "Remove group member",
    description: "Remove a member from a working group. The agent itself is kept.",
    parameters: Type.Object({
      group_id: Type.String({ description: "The working group's id" }),
      member_id: Type.String({ description: "The member id from murdr_groups_list (not the agent id)" }),
    }),
    async execute(_id, args: any) {
      return text(async () => {
        const path = `/working-groups/${encodeURIComponent(args.group_id)}/members/${encodeURIComponent(args.member_id)}`
        return groupText((await call("DELETE", path)) as Group)
      })
    },
  })
}
