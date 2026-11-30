package handlers_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/awsemail"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newInviteApp mounts POST /api/user behind the same admin middleware the
// router uses, with the caller's session locals already set.
func newInviteApp(orgId, userId uuid.UUID, isAdmin bool) *fiber.App {
	app := fiber.New()
	app.Post("/api/user", func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("user_id", userId.String())
		c.Locals("is_admin", isAdmin)
		return c.Next()
	}, middleware.RequiresUserIsAdmin, handlers.CreateUserForOrg)
	return app
}

func postInvite(t *testing.T, app *fiber.App, name, email string) int {
	t.Helper()
	body, err := json.Marshal(map[string]string{"name": name, "email": email})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/api/user", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return res.StatusCode
}

func TestInviteUser_NonAdmin403(t *testing.T) {
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	sent := stubEmailSend(t, func() error { return nil })

	email := "nonadmin-" + uuid.NewString()[:8] + "@x.com"
	status := postInvite(t, newInviteApp(setupResult.Org.ID, setupResult.Users[0].ID, false), "Bob", email)

	assert.Equal(t, fiber.StatusForbidden, status)
	assert.EqualValues(t, 0, countUsersByEmail(t, email))
	assert.Empty(t, *sent)
}

func TestInviteUser_DuplicateCaseInsensitive409(t *testing.T) {
	db := useEmptyInstance(t)
	org, err := model.CreateOrg(db, "Acme")
	require.NoError(t, err)
	admin, err := model.CreateOrgUser(db, org.ID, "Ada Admin", "ada@x.com")
	require.NoError(t, err)
	_, err = model.CreateOrgUser(db, org.ID, "Bob", "bob@x.com")
	require.NoError(t, err)
	sent := stubEmailSend(t, func() error { return nil })

	status := postInvite(t, newInviteApp(org.ID, admin.ID, true), "Bob", " Bob@X.com ")

	assert.Equal(t, fiber.StatusConflict, status)
	assert.EqualValues(t, 1, countUsersByEmail(t, "bob@x.com"))
	assert.Empty(t, *sent)
}

func TestInviteUser_SendsInvite(t *testing.T) {
	t.Setenv("HOST", "https://bot.example.com")
	db := useEmptyInstance(t)
	org, err := model.CreateOrg(db, "Acme")
	require.NoError(t, err)
	admin, err := model.CreateOrgUser(db, org.ID, "Ada Admin", "ada@x.com")
	require.NoError(t, err)
	sent := stubEmailSend(t, func() error { return nil })

	status := postInvite(t, newInviteApp(org.ID, admin.ID, true), "Bob", " Bob@X.com ")
	require.Equal(t, fiber.StatusOK, status)

	invited, err := model.FindUserByEmail(db, "bob@x.com")
	require.NoError(t, err)
	assert.Equal(t, "Bob", invited.Name)

	roles := []model.Role{}
	require.NoError(t, db.Where("user_id = ?", invited.ID).Find(&roles).Error)
	require.Len(t, roles, 1)
	assert.Equal(t, org.ID, roles[0].OrgId, "member role must be in the single org")
	assert.False(t, roles[0].IsAdmin, "an invited user is a member, not an admin")
	assert.False(t, roles[0].Permissions.IsAgentAdmin)

	require.Len(t, *sent, 1)
	assert.Equal(t, "bob@x.com", (*sent)[0].to)
	assert.Equal(t, "You're invited to tiga-bot", (*sent)[0].subject)
	assert.Equal(t, awsemail.InviteEmailBody("Ada Admin", "https://bot.example.com/login"), (*sent)[0].html)
}

func TestInviteUser_SendFailureRollsBack(t *testing.T) {
	db := useEmptyInstance(t)
	org, err := model.CreateOrg(db, "Acme")
	require.NoError(t, err)
	admin, err := model.CreateOrgUser(db, org.ID, "Ada Admin", "ada@x.com")
	require.NoError(t, err)
	stubEmailSend(t, func() error { return errors.New("MessageRejected") })

	status := postInvite(t, newInviteApp(org.ID, admin.ID, true), "Bob", "bob@x.com")

	assert.Equal(t, fiber.StatusBadGateway, status)
	_, err = model.FindUserByEmail(database.DB, "bob@x.com")
	assert.Error(t, err, "a failed invite must not leave the user behind, so the admin can retry")
}

// The email is sent after the add commits. If another org adds the same new
// user in that moment and the send then fails, undoing our add must leave the
// user for the other org.
func TestInviteUser_SendFailureKeepsAUserAnotherOrgNowUses(t *testing.T) {
	db := useEmptyInstance(t)
	org, err := model.CreateOrg(db, "Acme")
	require.NoError(t, err)
	admin, err := model.CreateOrgUser(db, org.ID, "Ada Admin", "ada@x.com")
	require.NoError(t, err)
	otherOrgID := uuid.New()
	stubEmailSend(t, func() error {
		bob, findErr := model.FindUserByEmail(database.DB, "bob@x.com")
		require.NoError(t, findErr, "the add is committed before the email is sent")
		require.NoError(t, database.DB.Create(&model.Role{UserId: bob.ID, OrgId: otherOrgID}).Error)
		return errors.New("MessageRejected")
	})

	status := postInvite(t, newInviteApp(org.ID, admin.ID, true), "Bob", "bob@x.com")

	assert.Equal(t, fiber.StatusBadGateway, status)
	bob, err := model.FindUserByEmail(database.DB, "bob@x.com")
	require.NoError(t, err, "the other org's member must still exist")
	roles := []model.Role{}
	require.NoError(t, database.DB.Where("user_id = ?", bob.ID).Find(&roles).Error)
	require.Len(t, roles, 1, "our role is undone, theirs stays")
	assert.Equal(t, otherOrgID, roles[0].OrgId)
}
