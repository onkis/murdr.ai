package handlers_test

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApiAgentBoard(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]

	mkAgent := func(name string) (model.AgentConfig, model.ApiKey) {
		cfg := model.AgentConfig{OrgId: setup.Org.ID, UserId: user.ID, Name: name}
		require.NoError(t, database.DB.Create(&cfg).Error)
		key := model.ApiKey{OrgId: setup.Org.ID, UserId: user.ID, AgentId: cfg.ID}
		require.NoError(t, database.DB.Create(&key).Error)
		return cfg, key
	}
	active, activeKey := mkAgent("Board Active")
	inactive, inactiveKey := mkAgent("Board Inactive")
	_, lonerKey := mkAgent("Board Loner")

	g, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, user.ID, "API Board Group", "")
	require.NoError(t, err)
	m, err := model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, active.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)
	on := true
	_, err = model.UpdateWorkingGroupMember(database.DB, setup.Org.ID, g.ID, m.ID, nil, &on)
	require.NoError(t, err)
	_, err = model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, inactive.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)

	base := "/api/v1/agent/board"
	testhelper.AssertRequiresApiKey(t, setup.App, "GET", base)

	call := func(method, path, key string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		resp, err := testhelper.MakeApiRequest(setup.App, method, path, key, rdr)
		require.NoError(t, err)
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, out
	}

	code, _ := call("GET", base, setup.ApiKey.Key, nil)
	assert.Equal(t, 401, code, "RequireApiKey rejects a key not bound to an agent")
	code, body := call("GET", base, lonerKey.Key, nil)
	assert.Equal(t, 403, code, "agent with no group")
	assert.Contains(t, string(body), "not an active working group member")
	code, _ = call("POST", base, inactiveKey.Key, map[string]string{"kind": "update", "body": "hi"})
	assert.Equal(t, 403, code, "inactive member")

	code, body = call("POST", base, activeKey.Key, map[string]string{"kind": "decision", "body": "Use Postgres for the cache"})
	require.Equal(t, 200, code, string(body))
	var post model.BoardPostView
	require.NoError(t, json.Unmarshal(body, &post))
	assert.Equal(t, "Board Active", post.AuthorName)

	code, _ = call("POST", base, activeKey.Key, map[string]string{"kind": "gossip", "body": "x"})
	assert.Equal(t, 400, code)

	code, body = call("GET", base+"?limit=1", activeKey.Key, nil)
	require.Equal(t, 200, code, string(body))
	var page struct {
		Posts      []model.BoardPostView `json:"posts"`
		NextBefore *string               `json:"next_before"`
	}
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Posts, 1)
	require.NotNil(t, page.NextBefore, "a full page offers a cursor")

	code, body = call("GET", base+"?before="+*page.NextBefore, activeKey.Key, nil)
	require.Equal(t, 200, code, string(body))
	require.NoError(t, json.Unmarshal(body, &page))
	assert.Empty(t, page.Posts)
	assert.Nil(t, page.NextBefore)

	code, _ = call("GET", base+"?before=not-a-uuid", activeKey.Key, nil)
	assert.Equal(t, 400, code)
}
