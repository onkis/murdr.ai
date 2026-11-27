package agentruntime

import (
	_ "embed"
	"fmt"
	"strings"

	"tiga-bot/pkg/model"
)

//go:embed assets/agentsmd/memory.md
var agentsMDMemory string

//go:embed assets/agentsmd/main.md
var agentsMDMain string

//go:embed assets/agentsmd/websearch.md
var agentsMDWebSearch string

// buildAgentsDotMD builds the root OpenCode instructions for an agent.
//
// coreInstructions are appended after every other section — see
// model.AgentConfig.GetAdditionalCoreInstructions, which the caller uses to
// load the Content of every attached "system_prompt" AgentContext. Passing
// nil (no attached contexts, or the lookup failed) changes nothing: this
// function stays a pure function of its arguments and the environment, so
// it's cheap to unit test without a database.
//
// The Web search section appears only when webSearchEnabled, so the agent is
// never told about a tool that prepareSandboxEnv did not give it.
//
// board, when non-nil, adds the Working group section after memory (see
// boardSection); nil for non-members. The Secrets section (secretsSection)
// follows it when the agent has secrets. The Routing section covers the
// subagents that this agent runs, and it is empty when the agent runs none.
func buildAgentsDotMD(cfg model.AgentConfig, coreInstructions []string, board *model.BoardDigestData) string {
	webSearch := ""
	if webSearchEnabled() {
		webSearch = agentsMDWebSearch
	}
	leading := board != nil && board.MemberRole == model.WorkingGroupRoleLead
	sections := []string{
		fmt.Sprintf(agentsMDMain, sandboxTigaBase()),
		webSearch,
		agentsMDMemory,
		boardSection(board),
		secretsSection(&cfg),
		subagentRoutingFor(&cfg, leading),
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
