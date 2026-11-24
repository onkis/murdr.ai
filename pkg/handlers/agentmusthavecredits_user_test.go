package handlers_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAgentMustHaveCredits_OwnerOverUserLimit(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	ownerId := setup.Users[0].ID
	agent := model.AgentConfig{OrgId: orgId, UserId: ownerId, Name: "middleware limit agent"}
	require.NoError(t, database.DB.Create(&agent).Error)

	app := fiber.New()
	app.Get("/spend", func(c fiber.Ctx) error {
		c.Locals("user_id", ownerId.String())
		c.Locals("org_id", orgId.String())
		c.Locals("agent_id", agent.ID.String())
		return c.Next()
	}, middleware.AgentMustHaveCredits, func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	res, err := app.Test(httptest.NewRequest("GET", "/spend", nil))
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", ownerId, orgId).
		Update("credit_limits", model.UserCreditLimitSettings{DailyLimit: 10, DailyLimitEnabled: true}).Error)
	use := model.ApiUse{OrgId: orgId, UserId: uuid.NullUUID{UUID: ownerId, Valid: true}, CreditsUsed: 20}
	require.NoError(t, database.DB.Create(&use).Error)

	res, err = app.Test(httptest.NewRequest("GET", "/spend", nil))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusPaymentRequired, res.StatusCode)

	var body map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	require.Equal(t, true, body["is_user_limit_exceeded"])
	require.Equal(t, false, body["is_daily_limit_exceeded"], "agent's own limits are untouched")
	userStatus, ok := body["user_limit_status"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, userStatus["is_daily_limit_exceeded"])
}
