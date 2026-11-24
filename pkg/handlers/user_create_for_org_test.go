package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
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

/* adminId is the user making the request (the invite names them; DisableUser checks it) */
func newCreateUserForOrgApp(orgId uuid.UUID, adminId uuid.UUID) *fiber.App {
	app := fiber.New()
	app.Post("/api/user", func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("user_id", adminId.String())
		return handlers.CreateUserForOrg(c)
	})
	app.Delete("/api/user/:id", func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("user_id", adminId.String())
		return handlers.DisableUser(c)
	})
	return app
}

type createUserForOrgResponse struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email"`
}

func postCreateUserForOrg(t *testing.T, app *fiber.App, name string, email string) (int, createUserForOrgResponse) {
	t.Helper()

	body, err := json.Marshal(map[string]string{"name": name, "email": email})
	require.NoError(t, err)

	req := httptest.NewRequest("POST", "/api/user", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	res, err := app.Test(req)
	require.NoError(t, err)

	parsed := createUserForOrgResponse{}
	if res.StatusCode == fiber.StatusOK {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&parsed))
	}
	return res.StatusCode, parsed
}

func countUsersByEmail(t *testing.T, email string) int64 {
	t.Helper()

	var n int64
	require.NoError(t, database.DB.Model(&model.User{}).
		Where("LOWER(email) = ?", strings.ToLower(email)).
		Count(&n).Error)
	return n
}

/* scoped => deleted_at IS NULL */
func countLiveRoles(t *testing.T, userId uuid.UUID, orgId uuid.UUID) int64 {
	t.Helper()

	var n int64
	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", userId, orgId).
		Count(&n).Error)
	return n
}

/* "existing-abc123@voyager.trek" -> "Existing-abc123@Voyager.trek" */
func mixedCase(email string) string {
	at := strings.Index(email, "@")
	local := strings.ToUpper(email[:1]) + email[1:at]
	domain := strings.ToUpper(email[at+1:at+2]) + email[at+2:]
	return local + "@" + domain
}

func TestCreateUserForOrgLinksExistingUserCaseInsensitively(t *testing.T) {
	stubEmailSend(t, func() error { return nil })
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	db := database.DB
	admin := setupResult.Users[0]

	email := "existing-" + uuid.NewString()[:8] + "@voyager.trek"
	existing, err := model.CreateOrgUser(db, setupResult.Org.ID, "Existing Member", email)
	require.NoError(t, err)

	cases := []struct {
		name  string
		input string
	}{
		{"uppercase", strings.ToUpper(email)},
		{"mixed case with surrounding whitespace", "  " + mixedCase(email) + " "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			org2, err := model.CreateOrg(db, "USS Enterprise | <TestCreateUserForOrg>")
			require.NoError(t, err)

			status, resp := postCreateUserForOrg(t, newCreateUserForOrgApp(org2.ID, admin.ID), "Existing Member", tc.input)
			assert.Equal(t, fiber.StatusOK, status)
			assert.Equal(t, existing.ID, resp.ID)

			assert.EqualValues(t, 1, countUsersByEmail(t, email), "must not create a second user row")
			assert.EqualValues(t, 1, countLiveRoles(t, existing.ID, org2.ID), "must link the existing user to the org via a role")
		})
	}
}

func TestCreateUserForOrgCreatesNewUserOnceWithLowercasedEmail(t *testing.T) {
	stubEmailSend(t, func() error { return nil })
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	admin := setupResult.Users[0]

	lower := "newbie-" + uuid.NewString()[:8] + "@voyager.trek"
	mixed := "  " + mixedCase(lower) + " "
	app := newCreateUserForOrgApp(setupResult.Org.ID, admin.ID)

	status, first := postCreateUserForOrg(t, app, "New Member", mixed)
	require.Equal(t, fiber.StatusOK, status)
	assert.Equal(t, lower, first.Email)
	assert.EqualValues(t, 1, countUsersByEmail(t, lower))
	assert.EqualValues(t, 1, countLiveRoles(t, first.ID, setupResult.Org.ID))

	/* Same email again: already a member, so 409 and still one user, one role */
	status, _ = postCreateUserForOrg(t, app, "New Member", mixed)
	require.Equal(t, fiber.StatusConflict, status)
	assert.EqualValues(t, 1, countUsersByEmail(t, lower))
	assert.EqualValues(t, 1, countLiveRoles(t, first.ID, setupResult.Org.ID))
}

func TestCreateUserForOrgReactivatesDisabledUser(t *testing.T) {
	stubEmailSend(t, func() error { return nil })
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	db := database.DB
	org := setupResult.Org
	admin := setupResult.Users[0]
	app := newCreateUserForOrgApp(org.ID, admin.ID)

	email := "disabled-" + uuid.NewString()[:8] + "@voyager.trek"
	status, created := postCreateUserForOrg(t, app, "Disabled Member", email)
	require.Equal(t, fiber.StatusOK, status)

	/* Disable through the real handler (soft-deletes the role) */
	res, err := app.Test(httptest.NewRequest("DELETE", "/api/user/"+created.ID.String(), nil))
	require.NoError(t, err)
	require.Equal(t, fiber.StatusNoContent, res.StatusCode)
	require.EqualValues(t, 0, countLiveRoles(t, created.ID, org.ID))

	/* Re-add via the form */
	status, readded := postCreateUserForOrg(t, app, "Disabled Member", email)
	require.Equal(t, fiber.StatusOK, status)
	assert.Equal(t, created.ID, readded.ID)
	assert.EqualValues(t, 1, countUsersByEmail(t, email))

	/* Exactly one role row exists for this membership, and it is live */
	roles := []model.Role{}
	require.NoError(t, db.Unscoped().
		Where("user_id = ? AND org_id = ?", created.ID, org.ID).
		Find(&roles).Error)
	require.Len(t, roles, 1, "re-adding a disabled user must reactivate the role, not insert a second one")
	assert.False(t, roles[0].DeletedAt.Valid, "reactivated role must not be soft-deleted")
}
