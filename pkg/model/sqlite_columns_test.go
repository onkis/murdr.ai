package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A name made only of digits must stay text. A column declared with a type
// SQLite does not know gets numeric affinity and would store "007" as 7.
func TestNumericLookingNamesStayText(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	require.NoError(t, database.DB.Table("orgs").Where("id = ?", setup.Org.ID).Update("name", "007").Error)
	require.NoError(t, database.DB.Table("users").Where("id = ?", setup.Users[0].ID).Update("name", "0123").Error)

	var org model.Org
	require.NoError(t, database.DB.First(&org, "id = ?", setup.Org.ID).Error)
	assert.Equal(t, "007", org.Name)
	var user model.User
	require.NoError(t, database.DB.First(&user, "id = ?", setup.Users[0].ID).Error)
	assert.Equal(t, "0123", user.Name)
}

func TestLoadedSkillSlugsRoundTrip(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	ac := newTestAgentConfig(t, setup.Org.ID, setup.Users[0].ID, model.AgentCreditLimitSettings{})

	load := func() model.AgentSkillSlugSet {
		var got model.AgentConfig
		require.NoError(t, database.DB.First(&got, "id = ?", ac.ID).Error)
		return got.LoadedSkillSlugs
	}
	assert.Empty(t, load(), "a new agent has no loaded skills")

	require.NoError(t, model.AddLoadedSkillSlug(database.DB, ac.ID, "alpha"))
	require.NoError(t, model.AddLoadedSkillSlug(database.DB, ac.ID, "beta"))
	require.NoError(t, model.AddLoadedSkillSlug(database.DB, ac.ID, "alpha"))
	assert.ElementsMatch(t, []string{"alpha", "beta"}, []string(load()), "adding twice keeps one entry")

	require.NoError(t, model.RemoveLoadedSkillSlug(database.DB, ac.ID, "alpha"))
	assert.Equal(t, []string{"beta"}, []string(load()))
	require.NoError(t, model.RemoveLoadedSkillSlug(database.DB, ac.ID, "beta"))
	assert.Empty(t, load())

	// Saving the whole row keeps the set.
	saved := model.AgentConfig{}
	require.NoError(t, database.DB.First(&saved, "id = ?", ac.ID).Error)
	saved.LoadedSkillSlugs = model.AgentSkillSlugSet{"one", "two"}
	require.NoError(t, database.DB.Save(&saved).Error)
	assert.Equal(t, []string{"one", "two"}, []string(load()))
}
