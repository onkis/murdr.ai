package agentruntime

import _ "embed"

// memoryToolSource is an opencode custom tool that gives sandboxed agents Claude-style persistent memory.
// It is a faithful copy of the Anthropic memory_20250818 tool and uses /root/.config/opencode/memory in the sandbox.
// Before each run, prepareSandboxEnv writes it to opencodeMemoryToolPath.
// Thus, each asset change becomes available automatically.
//
//go:embed assets/memory.ts
var memoryToolSource string
