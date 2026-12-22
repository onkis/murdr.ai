package agentruntime

import (
	_ "embed"
	"fmt"
	"strings"

	"murdr/pkg/model"
)

//go:embed assets/agentsmd/memory.md
var agentsMDMemory string

//go:embed assets/agentsmd/main.md
var agentsMDMain string

//go:embed assets/agentsmd/websearch.md
var agentsMDWebSearch string

// buildAgentsDotMD builds the global instructions (AGENTS.md) for an agent.
//
// coreInstructions are appended after every other section — see
// model.AgentConfig.GetAdditionalCoreInstructions, which the caller uses to
// load the Content of every attached "system_prompt" AgentContext. Passing
// nil (no attached contexts, or the lookup failed) changes nothing: this
// function stays a pure function of its arguments and the environment, so
// it's cheap to unit test without a database.
//
// webSearch adds the Web search section. prepareSandboxEnv passes the same
// value it uses for the tool file, so the agent is never told about a tool it
// was not given.
//
// board, when non-nil, adds the Working group section after memory (see
// boardSection); nil for non-members. The Secrets section (secretsSection)
// follows it when the agent has secrets.
func buildAgentsDotMD(cfg model.AgentConfig, coreInstructions []string, board *model.BoardDigestData, webSearch bool) string {
	webSearchSection := ""
	if webSearch {
		webSearchSection = agentsMDWebSearch
	}
	// Only an agent with platform access is told about the platform tools;
	// prepareSandboxEnv writes the tool file from the same setting.
	platformSection := ""
	if cfg.Settings.PlatformAccess {
		platformSection = agentsMDPlatform
	}
	sections := []string{
		fmt.Sprintf(agentsMDMain, sandboxMurdrBase()),
		webSearchSection,
		agentsMDMemory,
		boardSection(board),
		platformSection,
		secretsSection(&cfg),
	}
	return joinAgentsMDSections(append(sections, coreInstructions...)...)
}

// joinAgentsMDSections gives embedded and custom sections the same boundaries.
// It drops an empty section so that the result has no run of blank lines.
func joinAgentsMDSections(sections ...string) string {
	kept := make([]string, 0, len(sections))
	for _, section := range sections {
		if trimmed := strings.TrimSpace(section); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	return strings.Join(kept, "\n\n") + "\n"
}
