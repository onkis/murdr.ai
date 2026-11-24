package handlers_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getSpendSummary(t *testing.T, orgId uuid.UUID, isAgentAdmin bool) (int, map[string]any) {
	t.Helper()
	app := fiber.New()
	app.Get("/api/openhands/admin/agents/spend-summary", func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("is_agent_admin", isAgentAdmin)
		return c.Next()
	}, handlers.AdminAgentsSpendSummary)

	res, err := app.Test(httptest.NewRequest("GET", "/api/openhands/admin/agents/spend-summary", nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	if res.StatusCode != 200 {
		return res.StatusCode, nil
	}
	got := map[string]any{}
	require.NoError(t, json.Unmarshal(body, &got))
	return res.StatusCode, got
}

func TestAdminAgentsSpendSummary_BudgetNaming(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	setOrgBudget(t, orgId, 500)
	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 120}).Error)

	status, got := getSpendSummary(t, orgId, true)
	require.Equal(t, 200, status)

	assert.EqualValues(t, 500, got["max_credit_budget"])
	assert.EqualValues(t, 380, got["remaining_budget"])
	for _, old := range []string{"plan_credits", "available_credits"} {
		_, present := got[old]
		assert.False(t, present, "old key %q must be gone", old)
	}
	for _, k := range []string{"today_spend", "today_cap", "lifetime_agent_spend"} {
		_, present := got[k]
		assert.True(t, present, "key %q kept", k)
	}
}

func TestAdminAgentsSpendSummary_NoBudgetAndOverspend(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 120}).Error)

	setOrgBudget(t, orgId, 0)
	_, got := getSpendSummary(t, orgId, true)
	assert.EqualValues(t, 0, got["max_credit_budget"])
	assert.EqualValues(t, 0, got["remaining_budget"], "no cap reports 0 remaining")

	setOrgBudget(t, orgId, 100)
	_, got = getSpendSummary(t, orgId, true)
	assert.EqualValues(t, 0, got["remaining_budget"], "overspend clamps to 0")
}

func TestAdminAgentsSpendSummary_NonAgentAdmin403(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	status, _ := getSpendSummary(t, setup.Org.ID, false)
	assert.Equal(t, 403, status)
}
