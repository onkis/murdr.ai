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
// system prompt sections) available to agents within that org — the DB-backed
// counterpart to the hardcoded agentruntime.SystemPlugins() catalog.
type AgentContext struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	// OrgId is the multi-tenant boundary for this row (see CLAUDE.md's Org
	// scoping convention) and, together with Slug, forms the uniqueness key
	// below — two orgs may each have their own "outreach-skill".
	OrgId uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_agent_contexts_org_slug,priority:1" json:"org_id" validate:"required"`

	OwnerId uuid.UUID `gorm:"type:uuid;" json:"owner_id"` // admin user who created/owns this entry

	Name string `gorm:"type:text;" json:"name" validate:"required"`
	// Slug is the stable, filesystem-safe identifier this context is written
	// to disk under in an agent's sandbox (e.g. skills/<slug>/SKILL.md or a
	// system-prompt section file named <slug>.md) — mirrors AgentSkill.Slug's
	// role for the hardcoded skill catalog. Immutable after creation: renaming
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
// Pure DB query; agentruntime.CleanupOrphanedSkills does the actual sandbox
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
