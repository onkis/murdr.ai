package model_test

import (
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedBoardGroup returns a group in a fresh org with one active lead agent.
func seedBoardGroup(t *testing.T) (orgId uuid.UUID, g *model.AgentWorkingGroup, lead model.AgentConfig) {
	t.Helper()
	orgId = uuid.New()
	g = seedWG(t, orgId, "Board Group")
	lead = seedWGAgent(t, orgId, "Lead Agent")
	m, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, lead.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, m.ID, nil, boolPtr(true))
	require.NoError(t, err)
	return orgId, g, lead
}

func TestCreateBoardPost_ValidatesKindAndBody(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	author := model.AgentAuthor(lead.ID)

	p, err := model.CreateBoardPost(database.DB, orgId, g.ID, author, model.BoardKindUpdate, "  Built list X  ")
	require.NoError(t, err)
	assert.Equal(t, "Built list X", p.Body)
	assert.Equal(t, "agent", p.AuthorKind)
	assert.Equal(t, "Lead Agent", p.AuthorName)

	_, err = model.CreateBoardPost(database.DB, orgId, g.ID, author, "rumor", "x")
	assert.ErrorIs(t, err, model.ErrInvalidBoardPostKind)
	_, err = model.CreateBoardPost(database.DB, orgId, g.ID, author, model.BoardKindUpdate, "   ")
	assert.ErrorIs(t, err, model.ErrBoardPostBodyInvalid)
	_, err = model.CreateBoardPost(database.DB, orgId, g.ID, author, model.BoardKindUpdate, strings.Repeat("é", model.BoardPostBodyMaxLen+1))
	assert.ErrorIs(t, err, model.ErrBoardPostBodyInvalid)
	_, err = model.CreateBoardPost(database.DB, orgId, g.ID, author, model.BoardKindUpdate, strings.Repeat("é", model.BoardPostBodyMaxLen))
	assert.NoError(t, err, "exactly the max is allowed")
}

func TestListBoardPosts_ScopedNewestFirstAndSearch(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	_, other, _ := seedBoardGroup(t)
	userId := uuid.New()
	_, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindUpdate, "first about Acme")
	require.NoError(t, err)
	_, err = model.CreateBoardPost(database.DB, orgId, g.ID, model.UserAuthor(userId), model.BoardKindWarning, "second")
	require.NoError(t, err)

	posts, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	require.Len(t, posts, 2)
	assert.Equal(t, "second", posts[0].Body)
	assert.Equal(t, "user", posts[0].AuthorKind)

	found, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{Query: "acme"})
	require.NoError(t, err)
	require.Len(t, found, 1)

	none, err := model.ListBoardPosts(database.DB, orgId, other.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	assert.Empty(t, none, "other org's group sees nothing")
	wrongOrg, err := model.ListBoardPosts(database.DB, uuid.New(), g.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	assert.Empty(t, wrongOrg)
}

func TestListBoardPosts_KeysetPagingWithTies(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	same := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		p := model.AgentGroupBoardPost{
			OrgId: orgId, GroupId: g.ID, AuthorAgentId: &lead.ID,
			Kind: model.BoardKindUpdate, Body: "tie", CreatedAt: same,
		}
		require.NoError(t, database.DB.Create(&p).Error)
	}
	seen := map[uuid.UUID]bool{}
	var before *uuid.UUID
	for page := 0; page < 5; page++ {
		posts, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{BeforeId: before, Limit: 2})
		require.NoError(t, err)
		if len(posts) == 0 {
			break
		}
		for _, p := range posts {
			assert.False(t, seen[p.ID], "post repeated across pages")
			seen[p.ID] = true
		}
		last := posts[len(posts)-1].ID
		before = &last
	}
	assert.Len(t, seen, 5, "every tied post appears exactly once")
}

func TestListBoardPosts_PinnedPagingFollowsPinOrder(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	base := time.Now().UTC().Truncate(time.Second)
	// Created A, B, C; pinned C, A, B — so pin order differs from creation order.
	created := map[string]time.Duration{"A": 0, "B": time.Minute, "C": 2 * time.Minute}
	pinnedAt := map[string]time.Duration{"C": 10 * time.Minute, "A": 11 * time.Minute, "B": 12 * time.Minute}
	ids := map[uuid.UUID]string{}
	for _, name := range []string{"A", "B", "C"} {
		pin := base.Add(pinnedAt[name])
		p := model.AgentGroupBoardPost{
			OrgId: orgId, GroupId: g.ID, AuthorAgentId: &lead.ID,
			Kind: model.BoardKindUpdate, Body: name, CreatedAt: base.Add(created[name]), PinnedAt: &pin,
		}
		require.NoError(t, database.DB.Create(&p).Error)
		ids[p.ID] = name
	}
	var got []string
	var before *uuid.UUID
	for page := 0; page < 5; page++ {
		posts, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{PinnedOnly: true, BeforeId: before, Limit: 1})
		require.NoError(t, err)
		if len(posts) == 0 {
			break
		}
		got = append(got, ids[posts[0].ID])
		before = &posts[0].ID
	}
	assert.Equal(t, []string{"B", "A", "C"}, got, "pages follow pin order with no gaps or repeats")
}

func TestClampBoardLimit(t *testing.T) {
	assert.Equal(t, 20, model.ClampBoardLimit(0))
	assert.Equal(t, 1, model.ClampBoardLimit(1))
	assert.Equal(t, 50, model.ClampBoardLimit(500))
	assert.Equal(t, 20, model.ClampBoardLimit(-3))
}

func TestSetBoardPostPinnedAndDelete(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	userId := uuid.New()
	p, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindDecision, "Never email Acme")
	require.NoError(t, err)

	pinned, err := model.SetBoardPostPinned(database.DB, orgId, g.ID, p.ID, userId, true)
	require.NoError(t, err)
	require.NotNil(t, pinned.PinnedAt)
	onlyPinned, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{PinnedOnly: true})
	require.NoError(t, err)
	assert.Len(t, onlyPinned, 1)
	unpinnedOnly, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{ExcludePinned: true})
	require.NoError(t, err)
	assert.Empty(t, unpinnedOnly)

	unpinned, err := model.SetBoardPostPinned(database.DB, orgId, g.ID, p.ID, userId, false)
	require.NoError(t, err)
	assert.Nil(t, unpinned.PinnedAt)

	_, err = model.SetBoardPostPinned(database.DB, uuid.New(), g.ID, p.ID, userId, true)
	assert.ErrorIs(t, err, model.ErrBoardPostNotFound, "other org")

	assert.ErrorIs(t, model.DeleteBoardPost(database.DB, uuid.New(), g.ID, p.ID), model.ErrBoardPostNotFound)
	require.NoError(t, model.DeleteBoardPost(database.DB, orgId, g.ID, p.ID))
	left, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	assert.Empty(t, left)
	assert.ErrorIs(t, model.DeleteBoardPost(database.DB, orgId, g.ID, p.ID), model.ErrBoardPostNotFound, "already deleted")
}

func TestListBoardPosts_DeletedAgentAuthorStillNamed(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	_, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindClaim, "I own Acme")
	require.NoError(t, err)
	require.NoError(t, database.DB.Delete(&lead).Error)

	posts, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	require.Len(t, posts, 1)
	assert.Equal(t, "Lead Agent", posts[0].AuthorName)
}

func TestDeleteWorkingGroup_RemovesBoardPosts(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	_, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindUpdate, "x")
	require.NoError(t, err)
	require.NoError(t, model.DeleteWorkingGroup(database.DB, orgId, g.ID))
	posts, err := model.ListBoardPosts(database.DB, orgId, g.ID, model.ListBoardPostsOpts{})
	require.NoError(t, err)
	assert.Empty(t, posts)
}

func TestUserOwnsGroupMemberAgent(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	owns, err := model.UserOwnsGroupMemberAgent(database.DB, orgId, g.ID, lead.UserId)
	require.NoError(t, err)
	assert.True(t, owns)
	owns, err = model.UserOwnsGroupMemberAgent(database.DB, orgId, g.ID, uuid.New())
	require.NoError(t, err)
	assert.False(t, owns)
	owns, err = model.UserOwnsGroupMemberAgent(database.DB, uuid.New(), g.ID, lead.UserId)
	require.NoError(t, err)
	assert.False(t, owns, "other org")
}

func TestLoadBoardDigestForAgent(t *testing.T) {
	orgId, g, lead := seedBoardGroup(t)
	require.NoError(t, model.SetAgentRole(database.DB, orgId, lead.ID, "Orchestrator", ""))
	spec := seedWGAgent(t, orgId, "Spec Agent")
	specM, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, spec.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)

	for i := 0; i < model.BoardDigestRecentMax+3; i++ {
		_, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindUpdate, "recent")
		require.NoError(t, err)
	}
	for i := 0; i < model.BoardDigestPinnedMax+2; i++ {
		p, err := model.CreateBoardPost(database.DB, orgId, g.ID, model.AgentAuthor(lead.ID), model.BoardKindWarning, "pinned")
		require.NoError(t, err)
		_, err = model.SetBoardPostPinned(database.DB, orgId, g.ID, p.ID, uuid.New(), true)
		require.NoError(t, err)
	}

	d, err := model.LoadBoardDigestForAgent(database.DB, lead.ID)
	require.NoError(t, err)
	require.NotNil(t, d)
	assert.Equal(t, "Board Group", d.GroupName)
	assert.Equal(t, model.WorkingGroupRoleLead, d.MemberRole)
	assert.Equal(t, "Orchestrator", d.RoleName)
	assert.Len(t, d.ActiveMembers, 1, "inactive specialist is not listed")
	assert.Len(t, d.Pinned, model.BoardDigestPinnedMax)
	assert.Len(t, d.Recent, model.BoardDigestRecentMax)
	for _, p := range d.Recent {
		assert.Nil(t, p.PinnedAt, "recent excludes pinned")
	}

	none, err := model.LoadBoardDigestForAgent(database.DB, spec.ID)
	require.NoError(t, err)
	assert.Nil(t, none, "inactive member gets no digest")
	_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, specM.ID, nil, boolPtr(true))
	require.NoError(t, err)
	d2, err := model.LoadBoardDigestForAgent(database.DB, spec.ID)
	require.NoError(t, err)
	require.NotNil(t, d2)
	assert.Equal(t, model.WorkingGroupRoleSpecialist, d2.MemberRole)

	loner, err := model.LoadBoardDigestForAgent(database.DB, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, loner)
}
