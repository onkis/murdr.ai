package agentruntime

// This file holds the opencode subagents the application registers at run time.
// opencoderun.go writes them into opencode.json, and agentsdotmdbuilder.go renders
// their routing blocks into the Routing section of AGENTS.md. Keep the definitions
// here so that opencoderun.go covers only the run itself.
//
// To add a subagent, add one subagentDef to subagentRegistry.

import (
	"strings"

	"tiga-bot/pkg/model"
)

// subagentDef is one opencode subagent.
// Config gives the opencode.json entry, and Routing gives the AGENTS.md block
// that tells the primary agent when to delegate to the subagent.
// Label and Description name the subagent in the Customize tab.
// DefaultEnabled applies to an agent that has recorded no choice for this subagent.
type subagentDef struct {
	Name           string
	Label          string
	Description    string
	DefaultEnabled bool
	Config         func() map[string]any
	Routing        string
}

// subagentRegistry lists each known subagent. It ships empty; an entry adds an
// opencode subagent with its own prompt and permissions to every agent that
// enables it. buildOpencodeConfig and the Routing section of AGENTS.md keep this order.
//
// The user controls each subagent from the Customize tab. Settings.Subagents
// records only the explicit choices, so a new entry reaches every agent with
// the DefaultEnabled value below and needs no migration.
var subagentRegistry = []subagentDef{}

// SubagentView is one subagent row for the Customize tab.
type SubagentView struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	IsEnabled   bool   `json:"is_enabled"`
}

// subagentEnabled reports whether this agent runs the subagent.
// The choice of the user replaces the default of the registry.
func subagentEnabled(cfg *model.AgentConfig, def subagentDef) bool {
	if enabled, ok := cfg.Settings.Subagents[def.Name]; ok {
		return enabled
	}
	return def.DefaultEnabled
}

// MergedSubagents returns every registered subagent for the UI, in registry order.
func MergedSubagents(cfg *model.AgentConfig) []SubagentView {
	out := make([]SubagentView, 0, len(subagentRegistry))
	for _, def := range subagentRegistry {
		out = append(out, SubagentView{
			Name:        def.Name,
			Label:       def.Label,
			Description: def.Description,
			IsEnabled:   subagentEnabled(cfg, def),
		})
	}
	return out
}

// SetSubagentEnabled records an explicit choice for one subagent.
// It returns false when the registry does not contain the name.
func SetSubagentEnabled(cfg *model.AgentConfig, name string, enabled bool) bool {
	for _, def := range subagentRegistry {
		if def.Name != name {
			continue
		}
		if cfg.Settings.Subagents == nil {
			cfg.Settings.Subagents = map[string]bool{}
		}
		cfg.Settings.Subagents[name] = enabled
		return true
	}
	return false
}

// enabledSubagents returns the subagents that this agent runs.
// It keeps the order of subagentRegistry.
func enabledSubagents(cfg *model.AgentConfig) []subagentDef {
	var out []subagentDef
	for _, def := range subagentRegistry {
		if subagentEnabled(cfg, def) {
			out = append(out, def)
		}
	}
	return out
}

// subagentRouting returns the Routing section of AGENTS.md for one agent.
// It covers the enabled subagents only, so the primary agent never reads about
// a specialist that opencode.json does not define.
// It returns an empty string when the agent runs no subagent.
func subagentRouting(cfg *model.AgentConfig) string {
	return subagentRoutingFor(cfg, false)
}

// groupSpecialistDeferral closes each routing section for an active
// working-group lead. It sits after the section's absolute rules ("do not
// write the copy yourself") so the model reads the exception last.
const groupSpecialistDeferral = `If a group specialist's role covers this work, delegate it to that group specialist with tiga_delegate_task instead (see "How to lead this group"); the rules in this section then don't apply.`

// subagentRoutingFor renders the routing sections; deferToGroup appends the
// group-specialist exception to each one.
func subagentRoutingFor(cfg *model.AgentConfig, deferToGroup bool) string {
	defs := enabledSubagents(cfg)
	if len(defs) == 0 {
		return ""
	}
	blocks := make([]string, 0, len(defs))
	for _, def := range defs {
		block := strings.TrimSpace(def.Routing)
		if deferToGroup {
			block += "\n\n" + groupSpecialistDeferral
		}
		blocks = append(blocks, block)
	}
	return strings.Join(blocks, "\n\n") + "\n"
}
