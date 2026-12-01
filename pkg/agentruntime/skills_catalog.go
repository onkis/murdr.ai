package agentruntime

import (
	"tiga-bot/pkg/model"
)

// SystemPlugins returns the catalog of built-in skill plugins for all agents.
// The catalog ships empty: every plugin is a user upload (Settings.Skills).
// Settings.Skills records only the user choices and user-uploaded plugins.
// To add a system plugin, add an entry here. A migration is not necessary because
// MergedSkills combines the catalog with each agent during a read.
//
// InstallPlugin reads a plugin's zip from the server's skill store by slug
// (pkg/skillstore), which today holds user uploads only and accepts only UUID
// slugs: a system plugin also needs a way to ship its zip.
func SystemPlugins() []model.AgentSkill {
	return []model.AgentSkill{}
}

// SkillView is the plugin row for one agent that the API returns to the UI.
// It contains the plugin record, its current active state, and its system plugin status.
// A user can change the active state of a system plugin but cannot delete it.
type SkillView struct {
	model.AgentSkill
	IsSystem bool `json:"is_system"`
}

// systemPluginBySlug returns the catalog entry for a slug. It returns false if the catalog does not contain the slug.
func systemPluginBySlug(slug string) (model.AgentSkill, bool) {
	for _, p := range SystemPlugins() {
		if p.Slug == slug {
			return p, true
		}
	}
	return model.AgentSkill{}, false
}

// MergedSkills returns the plugin list for the UI.
// The list contains all system plugins and applies each saved agent state over the catalog default.
// User-uploaded plugins from the agent follow the system plugins.
func MergedSkills(cfg *model.AgentConfig) []SkillView {
	// Index the saved agent choices by slug before the function applies them.
	saved := map[string]model.AgentSkill{}
	for _, s := range cfg.Settings.Skills {
		if s.Slug != "" {
			saved[s.Slug] = s
		}
	}

	system := SystemPlugins()
	out := make([]SkillView, 0, len(system)+len(cfg.Settings.Skills))
	for _, p := range system {
		if s, ok := saved[p.Slug]; ok {
			p.IsEnabled = s.IsEnabled // The user choice replaces the catalog default.
		}
		out = append(out, SkillView{AgentSkill: p, IsSystem: true})
	}

	// Add user uploads that have slugs outside the catalog.
	for _, s := range cfg.Settings.Skills {
		if _, isSystem := systemPluginBySlug(s.Slug); isSystem {
			continue
		}
		out = append(out, SkillView{AgentSkill: s, IsSystem: false})
	}
	return out
}

// ResolvePlugin returns the complete plugin record for a slug.
// It returns the catalog entry for a system plugin or the saved agent record for a user-uploaded plugin.
// ResolvePlugin returns false if the agent does not have the slug.
func ResolvePlugin(cfg *model.AgentConfig, slug string) (model.AgentSkill, bool) {
	if p, ok := systemPluginBySlug(slug); ok {
		return p, true
	}
	for _, s := range cfg.Settings.Skills {
		if s.Slug == slug {
			return s, true
		}
	}
	return model.AgentSkill{}, false
}
