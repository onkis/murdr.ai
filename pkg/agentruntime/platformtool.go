package agentruntime

import _ "embed"

// platformToolSource is written only for agents with platform access
// (AgentSettings.PlatformAccess; see prepareSandboxEnv). The extension
// registers the murdr_agent* and murdr_group* tools, which call
// /api/v1/agent/platform/*. The server checks the setting again on every
// request, so a stale file gives an agent nothing.
//
//go:embed assets/murdr_platform.ts
var platformToolSource string

//go:embed assets/agentsmd/platform.md
var agentsMDPlatform string
