package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlugifyAgentContextName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "already a slug", in: "outreach-skill", want: "outreach-skill"},
		{name: "spaces and punctuation", in: "Outreach Skill!!", want: "outreach-skill"},
		{name: "collapses repeated separators", in: "Foo   Bar--Baz", want: "foo-bar-baz"},
		{name: "trims leading/trailing junk", in: "  -Foo Bar-  ", want: "foo-bar"},
		{name: "all symbols yields empty", in: "!!!", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, model.SlugifyAgentContextName(tt.in))
		})
	}
}

func TestAgentContextBeforeCreate_DerivesSlug(t *testing.T) {
	ctx := model.AgentContext{
		OrgId: uuid.New(),
		Name:  "My Cool Skill",
		Type:  model.AgentContextTypeSkill,
	}
	require.NoError(t, database.DB.Create(&ctx).Error)
	assert.Equal(t, "my-cool-skill", ctx.Slug)
}

func TestAgentContextBeforeCreate_NormalizesExplicitSlug(t *testing.T) {
	ctx := model.AgentContext{
		OrgId: uuid.New(),
		Name:  "Explicit Slug Case",
		Slug:  "  Explicit-Slug  ",
		Type:  model.AgentContextTypeSkill,
	}
	require.NoError(t, database.DB.Create(&ctx).Error)
	assert.Equal(t, "explicit-slug", ctx.Slug)
}

func TestAgentContextBeforeCreate_RejectsDuplicateSlug(t *testing.T) {
	orgId := uuid.New()

	first := model.AgentContext{OrgId: orgId, Name: "Dup Slug A", Slug: "dup-slug-case", Type: model.AgentContextTypeSkill}
	require.NoError(t, database.DB.Create(&first).Error)

	second := model.AgentContext{OrgId: orgId, Name: "Dup Slug B", Slug: "dup-slug-case", Type: model.AgentContextTypeSkill}
	err := database.DB.Create(&second).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "slug already exists")
}

func TestAgentContextBeforeCreate_AllowsSameSlugInDifferentOrgs(t *testing.T) {
	first := model.AgentContext{OrgId: uuid.New(), Name: "Shared Slug Org A", Slug: "shared-slug-case", Type: model.AgentContextTypeSkill}
	require.NoError(t, database.DB.Create(&first).Error)

	second := model.AgentContext{OrgId: uuid.New(), Name: "Shared Slug Org B", Slug: "shared-slug-case", Type: model.AgentContextTypeSkill}
	require.NoError(t, database.DB.Create(&second).Error)
}

func TestAgentContextBeforeCreate_RejectsUnslugifiableName(t *testing.T) {
	ctx := model.AgentContext{
		OrgId: uuid.New(),
		Name:  "!!!",
		Type:  model.AgentContextTypeSkill,
	}
	err := database.DB.Create(&ctx).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "slug")
}

func TestAgentContextBeforeCreate_RejectsInvalidExplicitSlug(t *testing.T) {
	ctx := model.AgentContext{
		OrgId: uuid.New(),
		Name:  "Bad Slug Case",
		Slug:  "not a slug!",
		Type:  model.AgentContextTypeSkill,
	}
	err := database.DB.Create(&ctx).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "slug")
}

func TestAgentContextBeforeCreate_RejectsMissingOrgId(t *testing.T) {
	ctx := model.AgentContext{
		Name: "No Org Case",
		Type: model.AgentContextTypeSkill,
	}
	err := database.DB.Create(&ctx).Error
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OrgId")
}

func TestGetAdditionalCoreInstructions(t *testing.T) {
	orgId := uuid.New()
	cfg := model.AgentConfig{OrgId: orgId, Name: "Core Instructions Test Agent"}
	require.NoError(t, database.DB.Create(&cfg).Error)

	skill := model.AgentContext{OrgId: orgId, Name: "GACI Attached Skill", Type: model.AgentContextTypeSkill, Content: "skill content"}
	require.NoError(t, database.DB.Create(&skill).Error)

	attachedPromptB := model.AgentContext{OrgId: orgId, Name: "GACI Prompt B", Type: model.AgentContextTypeSystemPrompt, Content: "prompt B content"}
	require.NoError(t, database.DB.Create(&attachedPromptB).Error)
	attachedPromptA := model.AgentContext{OrgId: orgId, Name: "GACI Prompt A", Type: model.AgentContextTypeSystemPrompt, Content: "prompt A content"}
	require.NoError(t, database.DB.Create(&attachedPromptA).Error)

	unattachedPrompt := model.AgentContext{OrgId: orgId, Name: "GACI Unattached Prompt", Type: model.AgentContextTypeSystemPrompt, Content: "should not appear"}
	require.NoError(t, database.DB.Create(&unattachedPrompt).Error)

	for _, contextId := range []uuid.UUID{skill.ID, attachedPromptB.ID, attachedPromptA.ID} {
		require.NoError(t, database.DB.Create(&model.AgentContextToAgentConfig{
			AgentContextId: contextId,
			AgentConfigId:  cfg.ID,
		}).Error)
	}

	got, err := cfg.GetAdditionalCoreInstructions(database.DB)
	require.NoError(t, err)
	// Alphabetical by Name ("Prompt A" before "Prompt B"), skill excluded,
	// unattached system_prompt excluded.
	assert.Equal(t, []string{"prompt A content", "prompt B content"}, got)
}

func TestGetAdditionalCoreInstructions_NoneAttached(t *testing.T) {
	cfg := model.AgentConfig{Name: "No Core Instructions Test Agent"}
	require.NoError(t, database.DB.Create(&cfg).Error)

	got, err := cfg.GetAdditionalCoreInstructions(database.DB)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestOrphanedSkillSlugs(t *testing.T) {
	orgId := uuid.New()

	attached := model.AgentContext{OrgId: orgId, Name: "OSS Attached Skill", Type: model.AgentContextTypeSkill, Content: "attached content"}
	require.NoError(t, database.DB.Create(&attached).Error)

	deleted := model.AgentContext{OrgId: orgId, Name: "OSS Soft-Deleted Skill", Type: model.AgentContextTypeSkill, Content: "deleted content"}
	require.NoError(t, database.DB.Create(&deleted).Error)
	require.NoError(t, database.DB.Delete(&deleted).Error)

	cfg := model.AgentConfig{
		OrgId:            orgId,
		Name:             "Orphaned Skill Slugs Test Agent",
		LoadedSkillSlugs: model.AgentSkillSlugSet{attached.Slug, deleted.Slug, "never-attached-skill"},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)

	for _, contextId := range []uuid.UUID{attached.ID, deleted.ID} {
		require.NoError(t, database.DB.Create(&model.AgentContextToAgentConfig{
			AgentContextId: contextId,
			AgentConfigId:  cfg.ID,
		}).Error)
	}

	got, err := cfg.OrphanedSkillSlugs(database.DB)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{deleted.Slug, "never-attached-skill"}, got)
}

func TestOrphanedSkillSlugs_NoneLoaded(t *testing.T) {
	cfg := model.AgentConfig{Name: "No Loaded Skills Test Agent"}
	require.NoError(t, database.DB.Create(&cfg).Error)

	got, err := cfg.OrphanedSkillSlugs(database.DB)
	require.NoError(t, err)
	assert.Empty(t, got)
}
