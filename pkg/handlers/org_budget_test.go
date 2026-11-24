package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newOrgUpdateApp mounts PUT /api/org/:id behind the same admin middleware
// the router uses, with the caller's session locals already set.
func newOrgUpdateApp(orgId, userId uuid.UUID, isAdmin bool) *fiber.App {
	app := fiber.New()
	app.Put("/api/org/:id", func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("user_id", userId.String())
		c.Locals("is_admin", isAdmin)
		return c.Next()
	}, middleware.RequiresUserIsAdmin, handlers.UpdateOrgForUser)
	return app
}

func putOrgBody(t *testing.T, app *fiber.App, orgId uuid.UUID, body string) int {
	t.Helper()
	req := httptest.NewRequest("PUT", "/api/org/"+orgId.String(), bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return res.StatusCode
}

func orgBudget(t *testing.T, orgId uuid.UUID) int64 {
	t.Helper()
	org := model.Org{}
	require.NoError(t, database.DB.Where("id = ?", orgId).First(&org).Error)
	return org.MaxCreditBudget
}

func setOrgBudget(t *testing.T, orgId uuid.UUID, budget int64) {
	t.Helper()
	require.NoError(t, database.DB.Model(&model.Org{}).Where("id = ?", orgId).
		Update("max_credit_budget", budget).Error)
}

func clearOrgLimitCache(t *testing.T, orgId uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	key := util.OrgSpendingLimitRedisKey(orgId)
	require.NoError(t, database.REDIS.Del(ctx, key).Err())
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })
}

func TestOrgBudget_RaiseUnblocks(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	clearOrgLimitCache(t, orgId)
	setOrgBudget(t, orgId, 100)
	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 120}).Error)

	ctx := context.Background()
	reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	require.True(t, reached, "120 of 100 spent")

	status := putOrgBody(t, newOrgUpdateApp(orgId, setup.Users[0].ID, true), orgId, `{"max_credit_budget": 200}`)
	require.Equal(t, fiber.StatusOK, status)
	assert.EqualValues(t, 200, orgBudget(t, orgId))

	reached, err = util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.False(t, reached, "raising the budget must unblock immediately")

	// Lowering it below spend blocks again immediately too.
	status = putOrgBody(t, newOrgUpdateApp(orgId, setup.Users[0].ID, true), orgId, `{"max_credit_budget": 50}`)
	require.Equal(t, fiber.StatusOK, status)
	reached, err = util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.True(t, reached)
}

func TestUpdateOrgBudget_NonAdmin403(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	setOrgBudget(t, orgId, 100)

	status := putOrgBody(t, newOrgUpdateApp(orgId, setup.Users[0].ID, false), orgId, `{"max_credit_budget": 5000}`)
	assert.Equal(t, fiber.StatusForbidden, status)
	assert.EqualValues(t, 100, orgBudget(t, orgId))
}

func TestUpdateOrgBudget_Negative400(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	setOrgBudget(t, orgId, 100)
	app := newOrgUpdateApp(orgId, setup.Users[0].ID, true)

	for _, body := range []string{
		`{"max_credit_budget": -1}`,
		`{"max_credit_budget": 1.5}`,
		`{"max_credit_budget": "100"}`,
		`{"max_credit_budget": null}`,
	} {
		assert.Equal(t, fiber.StatusBadRequest, putOrgBody(t, app, orgId, body), body)
	}
	assert.EqualValues(t, 100, orgBudget(t, orgId))
}

func TestUpdateOrgBudget_ZeroClearsCap(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	setOrgBudget(t, orgId, 100)

	status := putOrgBody(t, newOrgUpdateApp(orgId, setup.Users[0].ID, true), orgId, `{"max_credit_budget": 0}`)
	require.Equal(t, fiber.StatusOK, status)
	assert.EqualValues(t, 0, orgBudget(t, orgId))
}

func TestGetCreditUsageForOrg_SpentAndBudget(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	clearOrgLimitCache(t, orgId)
	setOrgBudget(t, orgId, 100)
	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 40}).Error)

	got := getCreditUsage(t, setup.Users[0].ID, orgId)
	assert.EqualValues(t, 40, got.Spent)
	assert.EqualValues(t, 100, got.MaxCreditBudget)
	assert.False(t, got.BudgetReached)

	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 60}).Error)
	got = getCreditUsage(t, setup.Users[0].ID, orgId)
	assert.EqualValues(t, 100, got.Spent)
	assert.True(t, got.BudgetReached)

	// Raw JSON field names are the contract the UI reads.
	raw := map[string]any{}
	b, err := json.Marshal(got)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(b, &raw))
	for _, k := range []string{"spent", "max_credit_budget", "budget_reached", "user_limit_status"} {
		assert.Contains(t, raw, k)
	}
	for _, k := range []string{"spending_limit", "plan_tier", "trial_expired", "rollover_credits", "is_trial", "contract_start_date"} {
		assert.NotContains(t, raw, k)
	}
}
