package agentruntime

import (
	"strings"
	"testing"

	"tiga-bot/pkg/model"
)

// The registry ships empty, so these tests install two example subagents: one on
// by default and one that waits for an opt-in.
const (
	testResearcherName = "test-researcher"
	testWriterName     = "test-writer"
)

func withTestSubagents(t *testing.T) {
	t.Helper()
	original := subagentRegistry
	subagentRegistry = []subagentDef{
		{
			Name: testResearcherName, Label: "Researcher", Description: "Researches things.",
			DefaultEnabled: true,
			Config: func() map[string]any {
				return map[string]any{"mode": "subagent", "prompt": "You research.", "permission": map[string]any{"task": "deny"}}
			},
			Routing: "## Research subagent\n\nDelegate research to \"" + testResearcherName + "\".",
		},
		{
			Name: testWriterName, Label: "Writer", Description: "Writes things.",
			DefaultEnabled: false,
			Config: func() map[string]any {
				return map[string]any{"mode": "subagent", "prompt": "You write.", "permission": map[string]any{"task": "deny"}}
			},
			Routing: "## Writing subagent\n\nDelegate writing to \"" + testWriterName + "\".",
		},
	}
	t.Cleanup(func() { subagentRegistry = original })
}

// subagentConfig returns one decoded subagent entry from an opencode.json document.
func subagentConfig(t *testing.T, doc map[string]any, name string) map[string]any {
	t.Helper()
	agents, ok := doc["agent"].(map[string]any)
	if !ok {
		t.Fatal("agent config missing")
	}
	agent, ok := agents[name].(map[string]any)
	if !ok {
		t.Fatalf("agent %q missing", name)
	}
	return agent
}

// cfgWithSubagents returns an agent configuration that sets every subagent to enabled.
func cfgWithSubagents(enabled bool) *model.AgentConfig {
	choices := map[string]bool{}
	for _, def := range subagentRegistry {
		choices[def.Name] = enabled
	}
	return &model.AgentConfig{Settings: model.AgentSettings{Subagents: choices}}
}

// TestSubagentRegistryShipsEmpty locks the open-source default: no product-specific
// specialist is defined for every agent.
func TestSubagentRegistryShipsEmpty(t *testing.T) {
	if len(subagentRegistry) != 0 {
		t.Errorf("subagent registry: got %d entries, want none", len(subagentRegistry))
	}
	if got := MergedSubagents(&model.AgentConfig{}); len(got) != 0 {
		t.Errorf("MergedSubagents: got %v, want none", got)
	}
}

// TestSubagentDefaultsApplyWithoutAChoice covers the agent that never opened the
// Customize tab.
func TestSubagentDefaultsApplyWithoutAChoice(t *testing.T) {
	withTestSubagents(t)
	got := map[string]bool{}
	for _, view := range MergedSubagents(&model.AgentConfig{}) {
		got[view.Name] = view.IsEnabled
	}
	if !got[testResearcherName] {
		t.Error("the default-on subagent is not enabled by default")
	}
	if got[testWriterName] {
		t.Error("the opt-in subagent is enabled by default")
	}
}

// TestSubagentChoiceReplacesDefault proves the toggle wins in both directions,
// so a stored false turns off a subagent whose DefaultEnabled is true.
func TestSubagentChoiceReplacesDefault(t *testing.T) {
	withTestSubagents(t)
	cfg := &model.AgentConfig{Settings: model.AgentSettings{Subagents: map[string]bool{
		testResearcherName: false,
		testWriterName:     true,
	}}}
	got := enabledSubagents(cfg)
	if len(got) != 1 || got[0].Name != testWriterName {
		t.Fatalf("enabled subagents: got %v, want only the writer", got)
	}
	routing := subagentRouting(cfg)
	if strings.Contains(routing, testResearcherName) {
		t.Error("the Routing section advertises the disabled subagent")
	}
	if !strings.Contains(routing, testWriterName) {
		t.Error("the Routing section omits the enabled subagent")
	}
}

func TestSetSubagentEnabled(t *testing.T) {
	withTestSubagents(t)
	cfg := &model.AgentConfig{}
	if !SetSubagentEnabled(cfg, testWriterName, true) {
		t.Fatal("a registered subagent was rejected")
	}
	if !cfg.Settings.Subagents[testWriterName] {
		t.Error("the choice was not recorded")
	}
	if _, recorded := cfg.Settings.Subagents[testResearcherName]; recorded {
		t.Error("a choice was recorded for a subagent the caller did not name")
	}
	if SetSubagentEnabled(cfg, "no-such-agent", true) {
		t.Error("an unknown name was accepted")
	}
	if len(cfg.Settings.Subagents) != 1 {
		t.Errorf("an unknown name changed the settings: %v", cfg.Settings.Subagents)
	}
}

func TestEnabledSubagentsKeepsRegistryOrder(t *testing.T) {
	withTestSubagents(t)
	got := enabledSubagents(cfgWithSubagents(true))
	if len(got) != len(subagentRegistry) {
		t.Fatalf("enabled subagents: got %d, want %d", len(got), len(subagentRegistry))
	}
	for i, def := range got {
		if def.Name != subagentRegistry[i].Name {
			t.Errorf("position %d: got %q, want %q", i, def.Name, subagentRegistry[i].Name)
		}
	}
}

// TestSubagentRoutingRendersEveryBlock proves that a subagent added to the
// registry reaches AGENTS.md without a change to agentsdotmdbuilder.go.
func TestSubagentRoutingRendersEveryBlock(t *testing.T) {
	withTestSubagents(t)
	t.Setenv("HOST", "https://agents.example.com")
	cfg := cfgWithSubagents(true)
	routing := subagentRouting(cfg)
	agentsMD := buildAgentsDotMD(*cfg, nil, nil)
	for _, def := range subagentRegistry {
		if !strings.Contains(routing, strings.TrimSpace(def.Routing)) {
			t.Errorf("Routing section omits the block of subagent %q", def.Name)
		}
		if !strings.Contains(agentsMD, def.Name) {
			t.Errorf("enabled AGENTS.md never names subagent %q", def.Name)
		}
	}
	if !strings.HasSuffix(routing, "\n") {
		t.Error("Routing section does not end with a newline")
	}
}

// TestSubagentRoutingIsEmptyWithoutSubagents covers the agent that turned every
// subagent off. AGENTS.md must then carry no Routing section and no run of blank
// lines where that section was.
func TestSubagentRoutingIsEmptyWithoutSubagents(t *testing.T) {
	withTestSubagents(t)
	t.Setenv("HOST", "https://agents.example.com")
	cfg := cfgWithSubagents(false)
	if routing := subagentRouting(cfg); routing != "" {
		t.Errorf("routing of an agent with no subagent: got %q", routing)
	}
	agentsMD := buildAgentsDotMD(*cfg, nil, nil)
	for _, def := range subagentRegistry {
		if strings.Contains(agentsMD, def.Name) {
			t.Errorf("AGENTS.md names subagent %q while the agent runs none", def.Name)
		}
	}
	if strings.Contains(agentsMD, "\n\n\n") {
		t.Errorf("AGENTS.md has a run of blank lines: %q", agentsMD)
	}
}

// TestOpencodeConfigOmitsAgentKeyWithoutSubagents keeps opencode.json free of an
// empty agent object, which would define no subagent but still change the file.
func TestOpencodeConfigOmitsAgentKeyWithoutSubagents(t *testing.T) {
	doc := buildOpencodeConfig("anthropic", nil, nil, opencodeToolFlags{})
	if _, ok := doc["agent"]; ok {
		t.Error("opencode.json defines an agent key while the agent runs no subagent")
	}
}

func TestBuildOpencodeConfigDefinesEveryEnabledSubagent(t *testing.T) {
	withTestSubagents(t)
	doc := buildOpencodeConfig("anthropic", map[string]any{"apiKey": "secret"},
		enabledSubagents(cfgWithSubagents(true)), opencodeToolFlags{})
	for _, def := range subagentRegistry {
		subagentConfig(t, doc, def.Name) // Fails the test when the entry is absent.
	}
}
