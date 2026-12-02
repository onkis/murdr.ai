package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ScanAgentSkills reconciles the running agents of the caller's org and no
// others, and reports failures as a count.
func TestScanAgentSkills(t *testing.T) {
	orgID, otherOrgID := uuid.New(), uuid.New()
	seed := func(org uuid.UUID, status int) uuid.UUID {
		cfg := model.AgentConfig{Name: "scan " + uuid.NewString()[:8], OrgId: org, UserId: uuid.New(), Status: status}
		require.NoError(t, database.DB.Create(&cfg).Error)
		return cfg.ID
	}
	found := seed(orgID, model.OH_AGENT_STATUS_RUNNING)
	broken := seed(orgID, model.OH_AGENT_STATUS_RUNNING)
	noSandbox := seed(orgID, model.OH_AGENT_STATUS_RUNNING)
	seed(orgID, model.OH_AGENT_STATUS_DEACTIVATED)
	seed(otherOrgID, model.OH_AGENT_STATUS_RUNNING)

	var mu sync.Mutex
	var called []uuid.UUID
	prev := reconcileAgentSkills
	t.Cleanup(func() { reconcileAgentSkills = prev })
	reconcileAgentSkills = func(_ context.Context, id uuid.UUID) (agentruntime.SkillReconcileResult, error) {
		mu.Lock()
		called = append(called, id)
		mu.Unlock()
		switch id {
		case found:
			return agentruntime.SkillReconcileResult{Detected: 2, Removed: 1}, nil
		case broken:
			return agentruntime.SkillReconcileResult{}, errors.New("sandbox unreachable")
		}
		return agentruntime.SkillReconcileResult{}, agentruntime.ErrSessionNotRunning
	}

	scan := func(isAgentAdmin bool) (int, []byte) {
		app := fiber.New()
		app.Post("/scan", func(c fiber.Ctx) error {
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return ScanAgentSkills(c)
		})
		res, err := app.Test(httptest.NewRequest("POST", "/scan", nil))
		require.NoError(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		return res.StatusCode, body
	}

	code, _ := scan(false)
	assert.Equal(t, fiber.StatusBadRequest, code)
	assert.Empty(t, called, "a non-admin must not reach any sandbox")

	code, body := scan(true)
	require.Equal(t, fiber.StatusOK, code, string(body))
	got := map[string]int{}
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, map[string]int{"scanned": 1, "failed": 1, "detected": 2, "removed": 1}, got)
	assert.ElementsMatch(t, []uuid.UUID{found, broken, noSandbox}, called)
}

// Adding an agent's skill to the library first reads the sandbox once more,
// so that the library keeps the skill as it is now. If that reading shows the
// agent removed the skill, there is nothing left to add.
func TestPatchAgentContext_AddToLibraryReadsTheSandboxFirst(t *testing.T) {
	orgID := uuid.New()
	agent := model.AgentConfig{Name: "promote " + uuid.NewString()[:8], OrgId: orgID, UserId: uuid.New()}
	require.NoError(t, database.DB.Create(&agent).Error)
	seed := func(name string) model.AgentContext {
		agentID := agent.ID
		actx := model.AgentContext{
			OrgId: orgID, Name: name, Content: "old", Type: model.AgentContextTypeSkill,
			IsAgentOwned: true, SourceAgentConfigId: &agentID, SourcePath: "/root/.agents/skills/" + name,
		}
		require.NoError(t, database.DB.Create(&actx).Error)
		return actx
	}
	fresh, gone := seed("promote-fresh"), seed("promote-gone")

	var called []uuid.UUID
	prev := reconcileAgentSkills
	t.Cleanup(func() { reconcileAgentSkills = prev })
	reconcileAgentSkills = func(_ context.Context, id uuid.UUID) (agentruntime.SkillReconcileResult, error) {
		called = append(called, id)
		// What a reconcile does when the agent edited a skill (first call)
		// or removed one (second call).
		if len(called) == 1 {
			require.NoError(t, database.DB.Table("agent_contexts").Where("id = ?", fresh.ID).Update("content", "new").Error)
		} else {
			require.NoError(t, database.DB.Unscoped().Where("id = ?", gone.ID).Delete(&model.AgentContext{}).Error)
		}
		return agentruntime.SkillReconcileResult{}, nil
	}

	app := fiber.New()
	app.Patch("/agent-context/:id", func(c fiber.Ctx) error {
		c.Locals("org_id", orgID.String())
		c.Locals("is_agent_admin", true)
		return PatchAgentContext(c)
	})
	patch := func(id uuid.UUID) int {
		req := httptest.NewRequest("PATCH", "/agent-context/"+id.String(), strings.NewReader(`{"is_agent_owned":false}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		res.Body.Close()
		return res.StatusCode
	}

	assert.Equal(t, fiber.StatusOK, patch(fresh.ID))
	got := model.AgentContext{}
	require.NoError(t, database.DB.Where("id = ?", fresh.ID).First(&got).Error)
	assert.False(t, got.IsAgentOwned)
	assert.Equal(t, "new", got.Content, "the save must not put back what was loaded before the reading")

	assert.Equal(t, fiber.StatusNotFound, patch(gone.ID))
	assert.Equal(t, []uuid.UUID{agent.ID, agent.ID}, called)

	// Already in the library: no sandbox is read for an ordinary edit.
	assert.Equal(t, fiber.StatusOK, patch(fresh.ID))
	assert.Len(t, called, 2)
}
