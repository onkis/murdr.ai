package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/tigaredis"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// newRolesTestApp mounts the role handlers behind a stub that injects the
// session locals RequiresUser would set. The admin gate itself is
// RequiresUserIsAdmin in router.go and is not under test here.
func newRolesTestApp(userID, orgID uuid.UUID) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			return h(c)
		}
	}
	app.Put("/role/:id/credit-limits", inject(handlers.UpdateRoleCreditLimits))
	app.Put("/roles/bulk-credit-limits", inject(handlers.BulkSetRoleCreditLimits))
	app.Put("/roles/bulk-clear-credit-limits", inject(handlers.BulkClearRoleCreditLimits))
	app.Post("/role/:id", inject(handlers.UpdateRole))
	app.Get("/users-roles", inject(handlers.ListUsersAndRoles))
	return app
}

func roleFor(t *testing.T, userID, orgID uuid.UUID) model.Role {
	t.Helper()
	role := model.Role{}
	require.NoError(t, database.DB.Where("user_id = ? AND org_id = ?", userID, orgID).First(&role).Error)
	return role
}

func putRoleCreditLimits(t *testing.T, app *fiber.App, roleID uuid.UUID, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("PUT", "/role/"+roleID.String()+"/credit-limits", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	return res
}

func listUsersAndRoles(t *testing.T, app *fiber.App) []handlers.UserAndRoleResponse {
	t.Helper()
	res, err := app.Test(httptest.NewRequest("GET", "/users-roles", nil))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var rows []handlers.UserAndRoleResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&rows))
	return rows
}

func TestUpdateRoleCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	admin := setup.Users[0]
	org := setup.Org
	app := newRolesTestApp(admin.ID, org.ID)
	target := roleFor(t, setup.Users[1].ID, org.ID)

	t.Run("persists limits", func(t *testing.T) {
		res := putRoleCreditLimits(t, app, target.ID, `{"daily_limit":500,"daily_limit_enabled":true,"weekly_limit":2000,"weekly_limit_enabled":true}`)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var got model.UserCreditLimitSettings
		require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
		want := model.UserCreditLimitSettings{DailyLimit: 500, DailyLimitEnabled: true, WeeklyLimit: 2000, WeeklyLimitEnabled: true}
		require.Equal(t, want, got)
		require.Equal(t, want, roleFor(t, setup.Users[1].ID, org.ID).CreditLimits)
	})

	t.Run("partial update keeps the other window", func(t *testing.T) {
		res := putRoleCreditLimits(t, app, target.ID, `{"weekly_limit":0,"weekly_limit_enabled":false}`)
		res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		got := roleFor(t, setup.Users[1].ID, org.ID).CreditLimits
		require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 500, DailyLimitEnabled: true}, got)
	})

	t.Run("limit without enabled flag is 400", func(t *testing.T) {
		res := putRoleCreditLimits(t, app, target.ID, `{"daily_limit":10}`)
		res.Body.Close()
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("negative limit is 400", func(t *testing.T) {
		res := putRoleCreditLimits(t, app, target.ID, `{"weekly_limit":-1,"weekly_limit_enabled":true}`)
		res.Body.Close()
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("role in another org is 404", func(t *testing.T) {
		other, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		foreign := roleFor(t, other.Users[0].ID, other.Org.ID)
		res := putRoleCreditLimits(t, app, foreign.ID, `{"daily_limit":10,"daily_limit_enabled":true}`)
		res.Body.Close()
		require.Equal(t, fiber.StatusNotFound, res.StatusCode)
		require.True(t, roleFor(t, other.Users[0].ID, other.Org.ID).CreditLimits.IsUnlimited())
	})

	t.Run("bad role id is 400", func(t *testing.T) {
		req := httptest.NewRequest("PUT", "/role/not-a-uuid/credit-limits", bytes.NewBufferString(`{}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("users-roles returns credit_limits", func(t *testing.T) {
		rows := listUsersAndRoles(t, app)
		found := map[string]model.UserCreditLimitSettings{}
		for _, r := range rows {
			found[r.UserId] = r.CreditLimits
		}
		require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 500, DailyLimitEnabled: true}, found[setup.Users[1].ID.String()])
		require.True(t, found[setup.Users[2].ID.String()].IsUnlimited())
	})

	t.Run("UpdateRole keeps credit_limits", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/role/"+target.ID.String(), bytes.NewBufferString(`{"permissions":{"is_agent_admin":true},"is_admin":false}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode, string(body))

		got := roleFor(t, setup.Users[1].ID, org.ID)
		require.True(t, got.Permissions.IsAgentAdmin)
		require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 500, DailyLimitEnabled: true}, got.CreditLimits)
	})
}

func TestListUsersAndRoles_CreditsSpent(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	app := newRolesTestApp(setup.Users[0].ID, setup.Org.ID)

	use := model.ApiUse{OrgId: setup.Org.ID, UserId: uuid.NullUUID{UUID: setup.Users[1].ID, Valid: true}, CreditsUsed: 42}
	require.NoError(t, database.DB.Create(&use).Error)

	byUser := map[string]handlers.UserAndRoleResponse{}
	for _, r := range listUsersAndRoles(t, app) {
		byUser[r.UserId] = r
	}
	require.Equal(t, int64(42), byUser[setup.Users[1].ID.String()].CreditsSpentDaily)
	require.Equal(t, int64(42), byUser[setup.Users[1].ID.String()].CreditsSpentWeekly)
	require.Zero(t, byUser[setup.Users[2].ID.String()].CreditsSpentDaily)
}

func TestUpdateRoleCreditLimits_ClearsUnderLimitCache(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	app := newRolesTestApp(setup.Users[0].ID, setup.Org.ID)
	target := roleFor(t, setup.Users[1].ID, setup.Org.ID)

	ctx := context.Background()
	key := tigaredis.UserIsUnderLimit(setup.Org.ID, setup.Users[1].ID)
	require.NoError(t, database.REDIS.Set(ctx, key, true, time.Minute).Err())

	res := putRoleCreditLimits(t, app, target.ID, `{"daily_limit":1,"daily_limit_enabled":true}`)
	res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	require.Equal(t, int64(0), database.REDIS.Exists(ctx, key).Val())
}

// setRoleCreditLimitsDuringPermissionSave makes the next permission handler
// run the real credit-limit PUT after reading the role and before saving it.
func setRoleCreditLimitsDuringPermissionSave(t *testing.T, limitsApp *fiber.App, roleID uuid.UUID, body string) {
	t.Helper()
	restore := handlers.SetAfterRoleLoadForUpdate(func() {
		res := putRoleCreditLimits(t, limitsApp, roleID, body)
		res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)
	})
	t.Cleanup(restore)
}

func TestUpdateRole_DoesNotClobberConcurrentCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	app := newRolesTestApp(setup.Users[0].ID, setup.Org.ID)
	target := roleFor(t, setup.Users[1].ID, setup.Org.ID)

	res := putRoleCreditLimits(t, app, target.ID, `{"daily_limit":100,"daily_limit_enabled":true}`)
	res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	// permission handler reads → credit-limit handler saves → permission handler saves
	setRoleCreditLimitsDuringPermissionSave(t, app, target.ID, `{"daily_limit":500,"daily_limit_enabled":true}`)
	req := httptest.NewRequest("POST", "/role/"+target.ID.String(), bytes.NewBufferString(`{"permissions":{"is_agent_admin":true},"is_admin":false}`))
	req.Header.Set("Content-Type", "application/json")
	res, err = app.Test(req)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	got := roleFor(t, setup.Users[1].ID, setup.Org.ID)
	require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 500, DailyLimitEnabled: true}, got.CreditLimits, "concurrent credit-limit save must survive")
	require.True(t, got.Permissions.IsAgentAdmin)
	require.False(t, got.IsAdmin)
}

func TestUpdateRole_PersistsAdminFalse(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	app := newRolesTestApp(setup.Users[0].ID, setup.Org.ID)
	target := roleFor(t, setup.Users[1].ID, setup.Org.ID)
	require.NoError(t, database.DB.Model(&model.Role{}).Where("id = ?", target.ID).Update("is_admin", true).Error)
	// The requester is an admin too, so the demotion leaves one live admin.
	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", setup.Users[0].ID, setup.Org.ID).Update("is_admin", true).Error)

	req := httptest.NewRequest("POST", "/role/"+target.ID.String(), bytes.NewBufferString(`{"permissions":{},"is_admin":false}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	require.False(t, roleFor(t, setup.Users[1].ID, setup.Org.ID).IsAdmin)
}

func putBulk(t *testing.T, app *fiber.App, path string, body any) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res, out
}

func TestBulkSetRoleCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	app := newRolesTestApp(setup.Users[0].ID, orgID)
	r1 := roleFor(t, setup.Users[1].ID, orgID)
	r2 := roleFor(t, setup.Users[2].ID, orgID)

	// r2 starts with only a weekly limit; the overwrite must replace it.
	res := putRoleCreditLimits(t, app, r2.ID, `{"weekly_limit":900,"weekly_limit_enabled":true}`)
	res.Body.Close()

	want := model.UserCreditLimitSettings{DailyLimit: 5000, DailyLimitEnabled: true, WeeklyLimit: 0, WeeklyLimitEnabled: false}
	full := map[string]any{"daily_limit": 5000, "daily_limit_enabled": true, "weekly_limit": 0, "weekly_limit_enabled": false}

	t.Run("overwrites both windows on every listed role", func(t *testing.T) {
		body := map[string]any{"role_ids": []uuid.UUID{r1.ID, r2.ID}}
		for k, v := range full {
			body[k] = v
		}
		res, out := putBulk(t, app, "/roles/bulk-credit-limits", body)
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		require.Equal(t, float64(2), out["updated"])
		require.Equal(t, want, roleFor(t, setup.Users[1].ID, orgID).CreditLimits)
		require.Equal(t, want, roleFor(t, setup.Users[2].ID, orgID).CreditLimits)
		require.True(t, roleFor(t, setup.Users[3].ID, orgID).CreditLimits.IsUnlimited())
	})

	t.Run("missing field is 400", func(t *testing.T) {
		res, _ := putBulk(t, app, "/roles/bulk-credit-limits", map[string]any{
			"role_ids": []uuid.UUID{r1.ID}, "daily_limit": 1, "daily_limit_enabled": true, "weekly_limit": 0,
		})
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("negative limit is 400", func(t *testing.T) {
		res, _ := putBulk(t, app, "/roles/bulk-credit-limits", map[string]any{
			"role_ids": []uuid.UUID{r1.ID}, "daily_limit": -1, "daily_limit_enabled": true, "weekly_limit": 0, "weekly_limit_enabled": false,
		})
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("empty role_ids is 400", func(t *testing.T) {
		body := map[string]any{"role_ids": []uuid.UUID{}}
		for k, v := range full {
			body[k] = v
		}
		res, _ := putBulk(t, app, "/roles/bulk-credit-limits", body)
		require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("other org and disabled roles are skipped", func(t *testing.T) {
		other, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		foreign := roleFor(t, other.Users[0].ID, other.Org.ID)
		disabled := roleFor(t, setup.Users[3].ID, orgID)
		require.NoError(t, database.DB.Delete(&model.Role{}, "id = ?", disabled.ID).Error)

		body := map[string]any{"role_ids": []uuid.UUID{r1.ID, foreign.ID, disabled.ID}}
		for k, v := range full {
			body[k] = v
		}
		res, out := putBulk(t, app, "/roles/bulk-credit-limits", body)
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		require.Equal(t, float64(1), out["updated"])
		require.True(t, roleFor(t, other.Users[0].ID, other.Org.ID).CreditLimits.IsUnlimited())
		var disabledRow model.Role
		require.NoError(t, database.DB.Unscoped().Where("id = ?", disabled.ID).First(&disabledRow).Error)
		require.True(t, disabledRow.CreditLimits.IsUnlimited())
	})

	t.Run("clears each user's under-limit cache", func(t *testing.T) {
		ctx := context.Background()
		key := tigaredis.UserIsUnderLimit(orgID, setup.Users[1].ID)
		require.NoError(t, database.REDIS.Set(ctx, key, true, time.Minute).Err())
		body := map[string]any{"role_ids": []uuid.UUID{r1.ID}}
		for k, v := range full {
			body[k] = v
		}
		res, _ := putBulk(t, app, "/roles/bulk-credit-limits", body)
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		require.Equal(t, int64(0), database.REDIS.Exists(ctx, key).Val())
	})
}

func TestBulkClearRoleCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	app := newRolesTestApp(setup.Users[0].ID, orgID)
	r1 := roleFor(t, setup.Users[1].ID, orgID)
	r2 := roleFor(t, setup.Users[2].ID, orgID)
	for _, r := range []model.Role{r1, r2} {
		res := putRoleCreditLimits(t, app, r.ID, `{"daily_limit":5000,"daily_limit_enabled":true,"weekly_limit":20000,"weekly_limit_enabled":true}`)
		res.Body.Close()
	}

	ctx := context.Background()
	key := tigaredis.UserIsUnderLimit(orgID, setup.Users[1].ID)
	require.NoError(t, database.REDIS.Set(ctx, key, true, time.Minute).Err())

	res, out := putBulk(t, app, "/roles/bulk-clear-credit-limits", map[string]any{"role_ids": []uuid.UUID{r1.ID}})
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	require.Equal(t, float64(1), out["updated"])

	cleared := roleFor(t, setup.Users[1].ID, orgID).CreditLimits
	require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 5000, WeeklyLimit: 20000}, cleared, "flags off, numbers kept")
	require.True(t, cleared.IsUnlimited())
	require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 5000, DailyLimitEnabled: true, WeeklyLimit: 20000, WeeklyLimitEnabled: true},
		roleFor(t, setup.Users[2].ID, orgID).CreditLimits, "unlisted role untouched")
	require.Equal(t, int64(0), database.REDIS.Exists(ctx, key).Val())

	res, _ = putBulk(t, app, "/roles/bulk-clear-credit-limits", map[string]any{"role_ids": []uuid.UUID{}})
	require.Equal(t, fiber.StatusBadRequest, res.StatusCode)
}
