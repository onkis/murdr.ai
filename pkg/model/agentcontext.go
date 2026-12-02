package model

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	AgentContextTypeSkill        = "skill"
	AgentContextTypeSystemPrompt = "system_prompt"
)

// agentContextSlugPattern is the filesystem/URL-safe shape a Slug must take:
// lowercase alphanumeric segments joined by single hyphens, no leading,
// trailing, or doubled hyphens.
var agentContextSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// agentContextSlugCollapse matches any run of characters outside [a-z0-9],
// used by SlugifyAgentContextName to fold them into a single hyphen.
var agentContextSlugCollapse = regexp.MustCompile(`[^a-z0-9]+`)

// AgentContext is an org-scoped library of reusable content blocks (skills,
// system prompt sections) available to agents within that org. It is the only
// place skills are managed; skills an agent installs by itself are added to it
// by agentruntime.ReconcileAgentSkills.
type AgentContext struct {
	ID uuid.UUID `gorm:"type:text;primaryKey" json:"id"`

	// OrgId is the multi-tenant boundary for this row (see CLAUDE.md's Org
	// scoping convention) and, together with Slug, forms the uniqueness key
	// below — two orgs may each have their own "outreach-skill".
	OrgId uuid.UUID `gorm:"type:text;uniqueIndex:idx_agent_contexts_org_slug,priority:1" json:"org_id" validate:"required"`

	OwnerId uuid.UUID `gorm:"type:text;" json:"owner_id"` // admin user who created/owns this entry

	Name string `gorm:"type:text;" json:"name" validate:"required"`
	// Slug is the stable, filesystem-safe identifier this context is written
	// to disk under in an agent's sandbox (e.g. skills/<slug>/SKILL.md or a
	// system-prompt section file named <slug>.md). Immutable after creation: renaming
	// it would orphan the file already on disk. Auto-derived from Name via
	// SlugifyAgentContextName when left blank on create. Unique per org, not
	// globally (see OrgId).
	Slug    string `gorm:"type:text;uniqueIndex:idx_agent_contexts_org_slug,priority:2" json:"slug" validate:"required,max=64"`
	Content string `gorm:"type:text;" json:"content"`
	Type    string `gorm:"type:text;" json:"type" validate:"required,oneof=skill system_prompt"`

	// IsAdminManageableOnly, when true, restricts attach/detach of this
	// context to agent admins — a non-admin owner of an AgentConfig cannot
	// add or remove it on their own agent. Agent admins can always
	// attach/detach any context regardless of this flag. Defaults to true so
	// existing rows keep today's admin-only behavior.
	IsAdminManageableOnly bool `gorm:"default:true" json:"is_admin_manageable_only"`

	// SourceAgentConfigId and SourcePath say where a skill came from when the
	// server found it in an agent's sandbox instead of an admin writing it
	// (agentruntime.ReconcileAgentSkills): the agent, and the skill's directory
	// there. In that agent's sandbox the skill stays in SourcePath; in every
	// other sandbox it is written under the slug like any other skill. Both
	// are set once, by the server, and never from a request.
	SourceAgentConfigId *uuid.UUID `gorm:"type:text;index" json:"source_agent_config_id"`
	SourcePath          string     `gorm:"type:text;" json:"source_path"`
	// IsAgentOwned is true while such a skill still belongs to the agent that
	// installed it: the sandbox file is the truth and Content follows it, the
	// row goes away when the agent removes the skill, and it cannot be edited
	// here or attached to other agents. An agent admin ends that by adding the
	// skill to the library (PatchAgentContext), after which Content is the
	// truth, as for a skill an admin wrote. The step is deliberate: without it
	// one agent could change what other agents are told to do.
	IsAgentOwned bool `gorm:"default:false" json:"is_agent_owned"`

	// FileCount is how many files the skill has besides its SKILL.md
	// (AgentContextFile). FilesTruncated says that its folder held more than
	// the server keeps (too many files, or too large): such a skill may not
	// work on another agent. FilesSignature identifies the folder listing the
	// files were last read from, so that an unchanged folder is not read again.
	// All three are written by the server together with the file rows.
	FileCount      int    `gorm:"default:0" json:"file_count"`
	FilesTruncated bool   `gorm:"default:false" json:"files_truncated"`
	FilesSignature string `gorm:"type:text;" json:"-"`

	CreatedAt time.Time      `gorm:"autoCreateTime;" json:"created_at"`
	UpdatedAt time.Time      `gorm:"autoUpdateTime;" json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at"`
}

// SlugifyAgentContextName lowercases name and collapses every run of
// characters outside [a-z0-9] into a single hyphen, trimming leading/
// trailing hyphens — e.g. "Outreach Skill!!" -> "outreach-skill".
func SlugifyAgentContextName(name string) string {
	lowered := strings.ToLower(name)
	collapsed := agentContextSlugCollapse.ReplaceAllString(lowered, "-")
	return strings.Trim(collapsed, "-")
}

// BeforeCreate - Set AgentContext.ID => UUID, derive Slug from Name when
// blank, and enforce Slug uniqueness within OrgId (it becomes an on-disk
// filename, so a collision would silently overwrite another context's file
// in an agent's sandbox).
func (k *AgentContext) BeforeCreate(tx *gorm.DB) (err error) {
	k.ID = uuid.New()

	if strings.TrimSpace(k.Slug) == "" {
		k.Slug = SlugifyAgentContextName(k.Name)
	} else {
		k.Slug = strings.ToLower(strings.TrimSpace(k.Slug))
	}
	if !agentContextSlugPattern.MatchString(k.Slug) {
		return errors.New("agent context slug must be lowercase alphanumeric segments separated by hyphens")
	}

	var count int64
	if err := tx.Model(&AgentContext{}).Where("org_id = ? AND slug = ?", k.OrgId, k.Slug).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return errors.New("agent context slug already exists for this org")
	}

	return k.Validate()
}

func (k *AgentContext) AfterSave(tx *gorm.DB) (err error) {
	return k.Validate()
}

// VALIDATE
func (k AgentContext) Validate() error {
	v := validator.New()
	return v.Struct(k)
}

// GetAdditionalCoreInstructions returns the Content of every "system_prompt"
// AgentContext attached to this agent (via agent_context_to_agent_configs),
// in the order they should be appended to the agent's rendered system
// prompt. Unlike "skill" contexts — which are written to the sandbox
// filesystem by AGENT_CONTEXT_SYNC — these are meant to be read fresh and
// appended every time the prompt is built, so there's nothing to sync or
// keep in sync here.
//
// db is passed explicitly (rather than this package importing
// tiga-bot/pkg/database) to match the existing convention for DB-touching
// instance methods on this model — see AgentSettings.TigaAPIKey and
// AgentConfig.CreditsSpentDailyAndWeekly in agentconfig.go.
func (c AgentConfig) GetAdditionalCoreInstructions(db *gorm.DB) ([]string, error) {
	var contents []string
	err := db.
		Table("agent_contexts").
		Joins("JOIN agent_context_to_agent_configs ON agent_context_to_agent_configs.agent_context_id = agent_contexts.id").
		Where("agent_context_to_agent_configs.agent_config_id = ?", c.ID).
		Where("agent_contexts.type = ?", AgentContextTypeSystemPrompt).
		Where("agent_contexts.deleted_at IS NULL").
		Order("agent_contexts.name ASC").
		Pluck("agent_contexts.content", &contents).Error
	return contents, err
}

// OrphanedSkillSlugs returns slugs in c.LoadedSkillSlugs no longer attached via
// agent_context_to_agent_configs — i.e. sandbox skills that should be removed.
// Pure DB query; agentruntime.ReconcileAgentSkills does the actual sandbox
// deletion (kept out of this package to avoid an import cycle).
func (c AgentConfig) OrphanedSkillSlugs(db *gorm.DB) ([]string, error) {
	if len(c.LoadedSkillSlugs) == 0 {
		return nil, nil
	}

	// Slugs this agent is still supposed to have, per the bridge table.
	var attachedSlugs []string
	err := db.
		Table("agent_contexts").
		Joins("JOIN agent_context_to_agent_configs ON agent_context_to_agent_configs.agent_context_id = agent_contexts.id").
		Where("agent_context_to_agent_configs.agent_config_id = ?", c.ID).
		Where("agent_contexts.type = ?", AgentContextTypeSkill).
		Where("agent_contexts.deleted_at IS NULL").
		Pluck("agent_contexts.slug", &attachedSlugs).Error
	if err != nil {
		return nil, err
	}

	// Set for quick lookups below.
	attached := make(map[string]bool, len(attachedSlugs))
	for _, slug := range attachedSlugs {
		attached[slug] = true
	}

	// Anything loaded but not attached is orphaned.
	var orphaned []string
	for _, slug := range c.LoadedSkillSlugs {
		if !attached[slug] {
			orphaned = append(orphaned, slug)
		}
	}
	return orphaned, nil
}
