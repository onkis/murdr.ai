package handlers_test

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApiAgentDelegations(t *testing.T) {
	original := agentruntime.ThreadRunnerKicker
	agentruntime.ThreadRunnerKicker = func(uuid.UUID) {}
	t.Cleanup(func() { agentruntime.ThreadRunnerKicker = original })

	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]
	mk := func(name string) (model.AgentConfig, model.ApiKey) {
		cfg := model.AgentConfig{OrgId: setup.Org.ID, UserId: user.ID, Name: name, Status: model.OH_AGENT_STATUS_RUNNING,
			Settings: model.AgentSettings{SandboxName: "sb-" + uuid.NewString()[:8]}}
		require.NoError(t, database.DB.Create(&cfg).Error)
		key := model.ApiKey{OrgId: setup.Org.ID, UserId: user.ID, AgentId: cfg.ID}
		require.NoError(t, database.DB.Create(&key).Error)
		return cfg, key
	}
	lead, leadKey := mk("API Lead")
	spec, specKey := mk("API Spec")
	g, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, user.ID, "API Deleg Group", "")
	require.NoError(t, err)
	on := true
	for _, x := range []struct {
		id   uuid.UUID
		role string
	}{{lead.ID, model.WorkingGroupRoleLead}, {spec.ID, model.WorkingGroupRoleSpecialist}} {
		m, err := model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, x.id, x.role)
		require.NoError(t, err)
		_, err = model.UpdateWorkingGroupMember(database.DB, setup.Org.ID, g.ID, m.ID, nil, &on)
		require.NoError(t, err)
	}
	thread := model.AgentConvoThread{AgentConfigId: lead.ID, Title: "t"}
	require.NoError(t, database.DB.Create(&thread).Error)

	base := "/api/v1/agent/delegations"
	testhelper.AssertRequiresApiKey(t, setup.App, "POST", base)
	call := func(key string, body any) (int, []byte) {
		b, _ := json.Marshal(body)
		resp, err := testhelper.MakeApiRequest(setup.App, "POST", base, key, bytes.NewReader(b))
		require.NoError(t, err)
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, out
	}

	code, body := call(leadKey.Key, map[string]string{"agent": "API Spec", "task": "Build it", "thread_id": thread.ID.String()})
	require.Equal(t, 200, code, string(body))
	var created agentruntime.DelegationCreated
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, "queued", created.Status)
	assert.Equal(t, "API Spec", created.Specialist.Name)

	code, body = call(specKey.Key, map[string]string{"agent": "API Lead", "task": "x", "thread_id": thread.ID.String()})
	assert.Equal(t, 403, code)
	assert.Contains(t, string(body), `"error"`)

	code, _ = call(leadKey.Key, map[string]string{"agent": "API Spec", "task": "x", "thread_id": "not-a-uuid"})
	assert.Equal(t, 400, code)

	code, _ = call(setup.ApiKey.Key, map[string]string{"agent": "API Spec", "task": "x", "thread_id": thread.ID.String()})
	assert.Equal(t, 401, code, "RequireApiKey rejects a key not bound to an agent")
}
