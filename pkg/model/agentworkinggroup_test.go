package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func seedWGAgent(t *testing.T, orgId uuid.UUID, name string) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{OrgId: orgId, UserId: uuid.New(), Name: name}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func seedWG(t *testing.T, orgId uuid.UUID, name string) *model.AgentWorkingGroup {
	t.Helper()
	g, err := model.CreateWorkingGroup(database.DB, orgId, uuid.New(), name, "desc")
	require.NoError(t, err)
	return g
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestCreateWorkingGroup_TrimsAndRejectsDuplicate(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "  Research Squad  ")
	assert.Equal(t, "Research Squad", g.Name)

	_, err := model.CreateWorkingGroup(database.DB, orgId, uuid.New(), "Research Squad ", "")
	assert.ErrorIs(t, err, model.ErrWorkingGroupNameTaken)

	_, err = model.CreateWorkingGroup(database.DB, uuid.New(), uuid.New(), "Research Squad", "")
	assert.NoError(t, err, "same name in another org is allowed")

	_, err = model.CreateWorkingGroup(database.DB, orgId, uuid.New(), "   ", "")
	assert.ErrorIs(t, err, model.ErrWorkingGroupNameInvalid)
}

func TestAddWorkingGroupMember_OneGroupPerAgentAndOneLead(t *testing.T) {
	orgId := uuid.New()
	g1 := seedWG(t, orgId, "G1")
	g2 := seedWG(t, orgId, "G2")
	lead := seedWGAgent(t, orgId, "Lead")
	other := seedWGAgent(t, orgId, "Other")

	m, err := model.AddWorkingGroupMember(database.DB, orgId, g1.ID, lead.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	assert.False(t, m.IsActive, "new members start off")

	_, err = model.AddWorkingGroupMember(database.DB, orgId, g2.ID, lead.ID, model.WorkingGroupRoleSpecialist)
	assert.ErrorIs(t, err, model.ErrAgentAlreadyInWorkingGroup)

	_, err = model.AddWorkingGroupMember(database.DB, orgId, g1.ID, other.ID, model.WorkingGroupRoleLead)
	assert.ErrorIs(t, err, model.ErrWorkingGroupHasLead)

	_, err = model.AddWorkingGroupMember(database.DB, orgId, g1.ID, other.ID, "boss")
	assert.ErrorIs(t, err, model.ErrInvalidWorkingGroupRole)
}

func TestAddWorkingGroupMember_RejectsForeignAndDeletedAgents(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	foreign := seedWGAgent(t, uuid.New(), "Foreign")
	deleted := seedWGAgent(t, orgId, "Deleted")
	require.NoError(t, database.DB.Delete(&deleted).Error)

	_, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, foreign.ID, model.WorkingGroupRoleSpecialist)
	assert.ErrorIs(t, err, model.ErrWorkingGroupAgentNotFound)
	_, err = model.AddWorkingGroupMember(database.DB, orgId, g.ID, deleted.ID, model.WorkingGroupRoleSpecialist)
	assert.ErrorIs(t, err, model.ErrWorkingGroupAgentNotFound)

	_, err = model.AddWorkingGroupMember(database.DB, uuid.New(), g.ID, foreign.ID, model.WorkingGroupRoleSpecialist)
	assert.ErrorIs(t, err, model.ErrWorkingGroupNotFound, "group from another org")
}

func TestUpdateWorkingGroupMember_PromoteBlockedByExistingLead(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	lead := seedWGAgent(t, orgId, "Lead")
	spec := seedWGAgent(t, orgId, "Spec")
	leadM, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, lead.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	specM, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, spec.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)

	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, specM.ID, strPtr(model.WorkingGroupRoleLead), nil)
	assert.ErrorIs(t, err, model.ErrWorkingGroupHasLead)

	// Demote the lead, then promotion succeeds.
	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, leadM.ID, strPtr(model.WorkingGroupRoleSpecialist), nil)
	require.NoError(t, err)
	got, err := model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, specM.ID, strPtr(model.WorkingGroupRoleLead), boolPtr(true))
	require.NoError(t, err)
	assert.Equal(t, model.WorkingGroupRoleLead, got.Role)
	assert.True(t, got.IsActive)
}

func TestUpdateWorkingGroupMember_WrongGroup(t *testing.T) {
	orgId := uuid.New()
	g1 := seedWG(t, orgId, "G1")
	g2 := seedWG(t, orgId, "G2")
	a := seedWGAgent(t, orgId, "A")
	m, err := model.AddWorkingGroupMember(database.DB, orgId, g1.ID, a.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)

	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g2.ID, m.ID, nil, boolPtr(true))
	assert.ErrorIs(t, err, model.ErrWorkingGroupMemberNotFound)
	err = model.RemoveWorkingGroupMember(database.DB, orgId, g2.ID, m.ID)
	assert.ErrorIs(t, err, model.ErrWorkingGroupMemberNotFound)
}

func TestDeleteWorkingGroup_RemovesMembersOnly(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	a := seedWGAgent(t, orgId, "A")
	_, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, a.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)

	assert.ErrorIs(t, model.DeleteWorkingGroup(database.DB, uuid.New(), g.ID), model.ErrWorkingGroupNotFound)
	require.NoError(t, model.DeleteWorkingGroup(database.DB, orgId, g.ID))

	var count int64
	database.DB.Model(&model.AgentWorkingGroupMember{}).Where("group_id = ?", g.ID).Count(&count)
	assert.Zero(t, count)
	var cfg model.AgentConfig
	assert.NoError(t, database.DB.First(&cfg, "id = ?", a.ID).Error, "agent is untouched")
}

func TestListWorkingGroups_OrgScopedLeadFirstHidesDeletedAgents(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	seedWG(t, uuid.New(), "Other org group")
	spec := seedWGAgent(t, orgId, "Alpha Spec")
	lead := seedWGAgent(t, orgId, "Zulu Lead")
	gone := seedWGAgent(t, orgId, "Gone")
	for _, x := range []struct {
		id   uuid.UUID
		role string
	}{{spec.ID, model.WorkingGroupRoleSpecialist}, {lead.ID, model.WorkingGroupRoleLead}, {gone.ID, model.WorkingGroupRoleSpecialist}} {
		_, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, x.id, x.role)
		require.NoError(t, err)
	}
	require.NoError(t, database.DB.Delete(&gone).Error)

	groups, err := model.ListWorkingGroups(database.DB, orgId)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Members, 2)
	assert.Equal(t, "Zulu Lead", groups[0].Members[0].AgentName, "lead sorts first")
	assert.Equal(t, "Alpha Spec", groups[0].Members[1].AgentName)
}

func TestGetWorkingGroupForAgent_ActiveMembersOnly(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	lead := seedWGAgent(t, orgId, "Lead")
	on := seedWGAgent(t, orgId, "On")
	off := seedWGAgent(t, orgId, "Off")
	leadM, _ := model.AddWorkingGroupMember(database.DB, orgId, g.ID, lead.ID, model.WorkingGroupRoleLead)
	onM, _ := model.AddWorkingGroupMember(database.DB, orgId, g.ID, on.ID, model.WorkingGroupRoleSpecialist)
	_, _ = model.AddWorkingGroupMember(database.DB, orgId, g.ID, off.ID, model.WorkingGroupRoleSpecialist)
	_, err := model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, leadM.ID, nil, boolPtr(true))
	require.NoError(t, err)
	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, onM.ID, nil, boolPtr(true))
	require.NoError(t, err)

	ms, err := model.GetWorkingGroupForAgent(database.DB, off.ID)
	require.NoError(t, err)
	assert.Equal(t, g.ID, ms.Group.ID)
	assert.False(t, ms.Member.IsActive)
	require.Len(t, ms.ActiveMembers, 2)

	_, err = model.GetWorkingGroupForAgent(database.DB, uuid.New())
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	sum, err := model.GetWorkingGroupSummaryForAgent(database.DB, lead.ID)
	require.NoError(t, err)
	require.NotNil(t, sum)
	assert.Equal(t, "G", sum.Name)
	assert.Equal(t, model.WorkingGroupRoleLead, sum.MemberRole)
	assert.True(t, sum.IsActive)

	none, err := model.GetWorkingGroupSummaryForAgent(database.DB, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, none)

	require.NoError(t, model.DeleteWorkingGroupMembershipForAgent(database.DB, lead.ID))
	none, err = model.GetWorkingGroupSummaryForAgent(database.DB, lead.ID)
	require.NoError(t, err)
	assert.Nil(t, none)
}

func TestSetAgentRole(t *testing.T) {
	orgId := uuid.New()
	a := seedWGAgent(t, orgId, "A")

	require.NoError(t, model.SetAgentRole(database.DB, orgId, a.ID, "  Researcher ", " Builds lists "))
	var got model.AgentConfig
	require.NoError(t, database.DB.First(&got, "id = ?", a.ID).Error)
	assert.Equal(t, "Researcher", got.RoleName)
	assert.Equal(t, "Builds lists", got.RoleDescription)

	long := make([]rune, model.AgentRoleNameMaxLen+1)
	for i := range long {
		long[i] = 'é'
	}
	assert.ErrorIs(t, model.SetAgentRole(database.DB, orgId, a.ID, string(long), ""), model.ErrAgentRoleTooLong)
	assert.ErrorIs(t, model.SetAgentRole(database.DB, uuid.New(), a.ID, "x", ""), model.ErrWorkingGroupAgentNotFound)
}

// A lead membership whose agent was soft-deleted without the cascade (e.g.
// racing an add) must not block a new lead; the group lists as having none.
func TestUpdateWorkingGroupMember_OrphanedLeadDoesNotBlockPromotion(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	ghost := seedWGAgent(t, orgId, "Ghost Lead")
	spec := seedWGAgent(t, orgId, "Spec")
	newcomer := seedWGAgent(t, orgId, "Newcomer")
	_, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, ghost.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	specM, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, spec.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)
	require.NoError(t, database.DB.Delete(&ghost).Error) // soft delete, membership row left behind

	got, err := model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, specM.ID, strPtr(model.WorkingGroupRoleLead), nil)
	require.NoError(t, err)
	assert.Equal(t, model.WorkingGroupRoleLead, got.Role)

	// Adding as lead is blocked by the live lead now, not the ghost.
	_, err = model.AddWorkingGroupMember(database.DB, orgId, g.ID, newcomer.ID, model.WorkingGroupRoleLead)
	assert.ErrorIs(t, err, model.ErrWorkingGroupHasLead)
}

func TestAddWorkingGroupMember_OrphanedLeadDoesNotBlockNewLead(t *testing.T) {
	orgId := uuid.New()
	g := seedWG(t, orgId, "G")
	ghost := seedWGAgent(t, orgId, "Ghost Lead")
	fresh := seedWGAgent(t, orgId, "Fresh Lead")
	_, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, ghost.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	require.NoError(t, database.DB.Delete(&ghost).Error)

	_, err = model.AddWorkingGroupMember(database.DB, orgId, g.ID, fresh.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
}
