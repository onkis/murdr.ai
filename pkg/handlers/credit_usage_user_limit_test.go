package handlers_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func getCreditUsage(t *testing.T, userId, orgId uuid.UUID) handlers.OrgCreditUsageRes {
	t.Helper()
	app := fiber.New()
	app.Get("/org/:id/credit-usage", func(c fiber.Ctx) error {
		c.Locals("user_id", userId.String())
		c.Locals("org_id", orgId.String())
		return c.Next()
	}, handlers.GetCreditUsageForOrg)

	res, err := app.Test(httptest.NewRequest("GET", "/org/"+orgId.String()+"/credit-usage", nil))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var got handlers.OrgCreditUsageRes
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	return got
}

func TestGetCreditUsageForOrg_UserLimitStatus(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	limited := setup.Users[0].ID
	unlimited := setup.Users[1].ID

	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", limited, orgId).
		Update("credit_limits", model.UserCreditLimitSettings{DailyLimit: 10, DailyLimitEnabled: true}).Error)
	for _, u := range []uuid.UUID{limited, unlimited} {
		use := model.ApiUse{OrgId: orgId, UserId: uuid.NullUUID{UUID: u, Valid: true}, CreditsUsed: 20}
		require.NoError(t, database.DB.Create(&use).Error)
	}

	got := getCreditUsage(t, limited, orgId)
	require.NotNil(t, got.UserLimitStatus)
	require.True(t, got.UserLimitStatus.IsDailyLimitExceeded)
	require.False(t, got.UserLimitStatus.IsWeeklyLimitExceeded)
	require.False(t, got.UserLimitStatus.DailyResetsAt.IsZero())
	require.False(t, got.UserLimitStatus.WeeklyResetsAt.IsZero())

	got = getCreditUsage(t, unlimited, orgId)
	require.NotNil(t, got.UserLimitStatus)
	require.False(t, got.UserLimitStatus.IsDailyLimitExceeded)
	require.False(t, got.UserLimitStatus.IsWeeklyLimitExceeded)
}
