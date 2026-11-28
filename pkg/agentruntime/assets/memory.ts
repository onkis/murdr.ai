// This Claude-style memory tool for pi matches Anthropic's
// memory_20250818 tool (https://platform.claude.com/docs/en/agents-and-tools/tool-use/memory-tool).
// The `memory` tool uses a `command` field to select an operation. It uses a virtual
// /memories directory that maps to MEMORY_ROOT in the sandbox. Its return
// strings match Anthropic's specification. Thus, this match makes models use the tool
// in the same way. writePiFiles (pirun.go) deploys it to the sandbox.
// MEMORY_ROOT must equal MemoryRoot in memory.go, which the Memory tab reads.
// Its name is historical; existing sandboxes keep their memory there.
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent"
import { StringEnum } from "@earendil-works/pi-ai"
import { Type } from "typebox"
import fs from "node:fs"
import path from "node:path"

const MEMORY_ROOT = "/root/.config/opencode/memory"
const VIRTUAL_ROOT = "/memories"
const MAX_VIEW_CHARS = 16000

// toReal maps a virtual /memories path to MEMORY_ROOT. It throws an error for a path
// that is not strictly inside the memory directory. Invalid paths include traversal paths, absolute
// escapes, and foreign prefixes. Every command sends each path through this function.
function toReal(p: unknown, label = "path"): string {
  if (typeof p !== "string" || p.trim() === "") {
    throw new Error(`Error: \`${label}\` is required for this command`)
  }
  const virt = p.trim()
  if (virt !== VIRTUAL_ROOT && !virt.startsWith(VIRTUAL_ROOT + "/")) {
    throw new Error(`Error: ${label} must be within the ${VIRTUAL_ROOT} directory`)
  }
  const rel = virt === VIRTUAL_ROOT ? "" : virt.slice(VIRTUAL_ROOT.length + 1)
  const real = path.resolve(MEMORY_ROOT, rel)
  if (real !== MEMORY_ROOT && !real.startsWith(MEMORY_ROOT + path.sep)) {
    throw new Error(`Error: ${label} must be within the ${VIRTUAL_ROOT} directory`)
  }
  return real
}

function toVirtual(real: string): string {
  return VIRTUAL_ROOT + real.slice(MEMORY_ROOT.length)
}

function humanSize(bytes: number): string {
  if (bytes < 1024) return `${bytes}B`
  const units = ["K", "M", "G", "T"]
  let v = bytes
  for (const u of units) {
    v /= 1024
    if (v < 1024) return `${v.toFixed(1)}${u}`
  }
  return `${v.toFixed(1)}T`
}

function numberLines(lines: string[], startLine: number): string {
  return lines
    .map((l, i) => `${String(startLine + i).padStart(6, " ")}\t${l}`)
    .join("\n")
}

function splitLines(content: string): string[] {
  return content.replace(/\n$/, "").split("\n")
}

function requireString(v: unknown, name: string): string {
  if (typeof v !== "string") {
    throw new Error(`Error: \`${name}\` is required for this command`)
  }
  return v
}

// listEntries collects visible entries up to 2 levels below dir. It sorts each
// level and excludes hidden items and node_modules.
function listEntries(dir: string): string[] {
  const out: string[] = []
  const level1 = fs
    .readdirSync(dir)
    .filter((n) => !n.startsWith(".") && n !== "node_modules")
    .sort()
  for (const name of level1) {
    const full = path.join(dir, name)
    const st = fs.statSync(full)
    out.push(`${humanSize(st.size)}\t${toVirtual(full)}`)
    if (st.isDirectory()) {
      const level2 = fs
        .readdirSync(full)
        .filter((n) => !n.startsWith(".") && n !== "node_modules")
        .sort()
      for (const sub of level2) {
        const subFull = path.join(full, sub)
        const subSt = fs.statSync(subFull)
        out.push(`${humanSize(subSt.size)}\t${toVirtual(subFull)}`)
      }
    }
  }
  return out
}

function view(args: Record<string, unknown>): string {
  const real = toReal(args.path)
  const virt = toVirtual(real)
  if (!fs.existsSync(real)) {
    return `The path ${virt} does not exist. Please provide a valid path.`
  }
  if (fs.statSync(real).isDirectory()) {
    const header =
      `Here're the files and directories up to 2 levels deep in ${virt}, ` +
      `excluding hidden items and node_modules:`
    const rootLine = `${humanSize(fs.statSync(real).size)}\t${virt}`
    return [header, rootLine, ...listEntries(real)].join("\n")
  }
  let content = fs.readFileSync(real, "utf8")
  let lines = splitLines(content)
  if (lines.length > 999999) {
    return `Error: File ${virt} exceeds maximum line limit of 999,999 lines.`
  }
  let startLine = 1
  const range = args.view_range as number[] | undefined
  if (Array.isArray(range) && range.length === 2) {
    const [start, end] = range
    if (start < 1 || start > lines.length) {
      return `Error: Invalid \`view_range\` parameter: [${start}, ${end}]. Its first element should be within the range of lines of the file: [1, ${lines.length}]`
    }
    lines = end === -1 ? lines.slice(start - 1) : lines.slice(start - 1, end)
    startLine = start
  } else if (content.length > MAX_VIEW_CHARS) {
    let used = 0
    const kept: string[] = []
    for (const l of lines) {
      if (used + l.length + 1 > MAX_VIEW_CHARS) break
      kept.push(l)
      used += l.length + 1
    }
    lines = kept
    return (
      `Here's the content of ${virt} with line numbers (truncated at ${MAX_VIEW_CHARS} characters, use view_range to see more):\n` +
      numberLines(lines, startLine)
    )
  }
  return `Here's the content of ${virt} with line numbers:\n` + numberLines(lines, startLine)
}

function create(args: Record<string, unknown>): string {
  const real = toReal(args.path)
  const fileText = requireString(args.file_text, "file_text")
  if (fs.existsSync(real) && fs.statSync(real).isDirectory()) {
    return `Error: The path ${toVirtual(real)} is a directory`
  }
  fs.mkdirSync(path.dirname(real), { recursive: true })
  fs.writeFileSync(real, fileText)
  return `File created successfully at: ${toVirtual(real)}`
}

function strReplace(args: Record<string, unknown>): string {
  const real = toReal(args.path)
  const virt = toVirtual(real)
  const oldStr = requireString(args.old_str, "old_str")
  const newStr = typeof args.new_str === "string" ? args.new_str : ""
  if (!fs.existsSync(real) || fs.statSync(real).isDirectory()) {
    return `Error: The path ${virt} does not exist. Please provide a valid path.`
  }
  const content = fs.readFileSync(real, "utf8")
  const occurrences: number[] = []
  for (let idx = content.indexOf(oldStr); idx !== -1; idx = content.indexOf(oldStr, idx + 1)) {
    occurrences.push(idx)
  }
  if (occurrences.length === 0) {
    return `No replacement was performed, old_str \`${oldStr}\` did not appear verbatim in ${virt}.`
  }
  if (occurrences.length > 1) {
    const lineNums = occurrences
      .map((i) => content.slice(0, i).split("\n").length)
      .join(", ")
    return `No replacement was performed. Multiple occurrences of old_str \`${oldStr}\` in lines: ${lineNums}. Please ensure it is unique`
  }
  const updated =
    content.slice(0, occurrences[0]) + newStr + content.slice(occurrences[0] + oldStr.length)
  fs.writeFileSync(real, updated)
  // This snippet shows the edited region. The model uses it to make sure that the change is present.
  const editLine = updated.slice(0, occurrences[0]).split("\n").length
  const lines = splitLines(updated)
  const from = Math.max(1, editLine - 2)
  const to = Math.min(lines.length, editLine + splitLines(newStr).length + 1)
  return (
    `The memory file has been edited.\n` + numberLines(lines.slice(from - 1, to), from)
  )
}

function insert(args: Record<string, unknown>): string {
  const real = toReal(args.path)
  const virt = toVirtual(real)
  const insertText = requireString(args.insert_text, "insert_text")
  const insertLine = args.insert_line
  if (typeof insertLine !== "number" || !Number.isInteger(insertLine)) {
    return "Error: `insert_line` is required for this command"
  }
  if (!fs.existsSync(real) || fs.statSync(real).isDirectory()) {
    return `Error: The path ${virt} does not exist`
  }
  const lines = fs.readFileSync(real, "utf8").split("\n")
  if (insertLine < 0 || insertLine > lines.length) {
    return `Error: Invalid \`insert_line\` parameter: ${insertLine}. It should be within the range of lines of the file: [0, ${lines.length}]`
  }
  lines.splice(insertLine, 0, insertText.replace(/\n$/, ""))
  fs.writeFileSync(real, lines.join("\n"))
  return `The file ${virt} has been edited.`
}

function del(args: Record<string, unknown>): string {
  const real = toReal(args.path)
  const virt = toVirtual(real)
  if (real === MEMORY_ROOT) {
    return `Error: cannot delete the ${VIRTUAL_ROOT} directory itself`
  }
  if (!fs.existsSync(real)) {
    return `Error: The path ${virt} does not exist`
  }
  fs.rmSync(real, { recursive: true })
  return `Successfully deleted ${virt}`
}

function rename(args: Record<string, unknown>): string {
  const oldReal = toReal(args.old_path, "old_path")
  const newReal = toReal(args.new_path, "new_path")
  if (oldReal === MEMORY_ROOT) {
    return `Error: cannot rename the ${VIRTUAL_ROOT} directory itself`
  }
  if (!fs.existsSync(oldReal)) {
    return `Error: The path ${toVirtual(oldReal)} does not exist`
  }
  if (fs.existsSync(newReal)) {
    return `Error: The destination ${toVirtual(newReal)} already exists`
  }
  fs.mkdirSync(path.dirname(newReal), { recursive: true })
  fs.renameSync(oldReal, newReal)
  return `Successfully renamed ${toVirtual(oldReal)} to ${toVirtual(newReal)}`
}

export default function (pi: ExtensionAPI) {
  const O = (d: string) => Type.Optional(Type.String({ description: d }))
  pi.registerTool({
    name: "memory",
    label: "Memory",
    description: `Persistent memory across conversations, stored as files under the virtual ${VIRTUAL_ROOT} directory.

ALWAYS VIEW YOUR MEMORY DIRECTORY BEFORE DOING ANYTHING ELSE.
MEMORY PROTOCOL:
1. Use the \`view\` command on "${VIRTUAL_ROOT}" to check for earlier progress and relevant knowledge.
2. As you work, record status, progress, learnings, user preferences and decisions in your memory files.
ASSUME INTERRUPTION: your context window might be reset at any moment, so you risk losing any progress that is not recorded in your memory directory.

Commands:
- view: show a directory listing, or a file's contents with line numbers (optional view_range [start, end], end -1 = EOF)
- create: create or overwrite a file with file_text
- str_replace: replace a unique occurrence of old_str with new_str (omit new_str to delete the text)
- insert: insert insert_text after line insert_line (0 = start of file)
- delete: delete a file or directory (recursively); the ${VIRTUAL_ROOT} root cannot be deleted
- rename: move old_path to new_path; the destination must not exist

All paths must be within ${VIRTUAL_ROOT}. Keep the directory organized: keep contents up to date, coherent and tidy; rename or delete files that are no longer relevant; do not create new files unless necessary.`,
    parameters: Type.Object({
      command: StringEnum(["view", "create", "str_replace", "insert", "delete", "rename"], { description: "The memory operation to perform" }),
      path: O(`Path within ${VIRTUAL_ROOT}, e.g. ${VIRTUAL_ROOT}/notes.md (view, create, str_replace, insert, delete)`),
      file_text: O("Content to write (create)"),
      old_str: O("Exact text to replace; must appear exactly once (str_replace)"),
      new_str: O("Replacement text; omit to delete old_str (str_replace)"),
      insert_line: Type.Optional(Type.Integer({ description: "Line to insert after; 0 inserts at the start (insert)" })),
      insert_text: O("Text to insert (insert)"),
      old_path: O("Existing path to move (rename)"),
      new_path: O("Destination path (rename)"),
      view_range: Type.Optional(Type.Array(Type.Integer(), { minItems: 2, maxItems: 2, description: "[start_line, end_line] for file views; end_line -1 means end of file (view)" })),
    }),
    async execute(_id, args: any) {
      const run = (): string => {
        try {
          fs.mkdirSync(MEMORY_ROOT, { recursive: true })
          switch (args.command) {
            case "view": return view(args)
            case "create": return create(args)
            case "str_replace": return strReplace(args)
            case "insert": return insert(args)
            case "delete": return del(args)
            case "rename": return rename(args)
            default: return `Error: unknown command ${String(args.command)}`
          }
        } catch (e) {
          const msg = e instanceof Error ? e.message : String(e)
          return msg.startsWith("Error:") ? msg : `Error: ${msg}`
        }
      }
      return { content: [{ type: "text", text: run() }], details: {} }
    },
  })
}
