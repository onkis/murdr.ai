package handlers_test

import (
	"encoding/json"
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

func newBoardTestApp(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Get("/working-groups/:id/board", inject(handlers.ListAgentGroupBoard))
	app.Post("/working-groups/:id/board", inject(handlers.CreateAgentGroupBoardPost))
	app.Put("/working-groups/:id/board/:postId/pin", inject(handlers.PinAgentGroupBoardPost))
	app.Delete("/working-groups/:id/board/:postId/pin", inject(handlers.UnpinAgentGroupBoardPost))
	app.Delete("/working-groups/:id/board/:postId", inject(handlers.DeleteAgentGroupBoardPost))
	return app
}

type boardListResponse struct {
	Group struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"group"`
	CanModerate bool                  `json:"can_moderate"`
	Posts       []model.BoardPostView `json:"posts"`
	NextBefore  *uuid.UUID            `json:"next_before"`
}

func TestAgentGroupBoardHandlers_Access(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	admin := setup.Users[0]
	owner := setup.Users[1]
	stranger := uuid.New()

	g, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, admin.ID, "Access Board", "")
	require.NoError(t, err)
	other, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, admin.ID, "Other Board", "")
	require.NoError(t, err)
	agent := seedWGHandlerAgent(t, setup.Org.ID, owner.ID, "Owned Member")
	_, err = model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, agent.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)
	base := "/working-groups/" + g.ID.String() + "/board"

	ownerApp := newBoardTestApp(owner.ID, setup.Org.ID, false)
	_, code, body := doJSON(t, ownerApp, "POST", base, fiber.Map{"kind": "update", "body": "owner note"})
	require.Equal(t, fiber.StatusOK, code, string(body))
	var post model.BoardPostView
	require.NoError(t, json.Unmarshal(body, &post))
	assert.Equal(t, "user", post.AuthorKind)

	_, code, body = doJSON(t, ownerApp, "GET", base, nil)
	require.Equal(t, fiber.StatusOK, code, string(body))
	var list boardListResponse
	require.NoError(t, json.Unmarshal(body, &list))
	assert.Equal(t, "Access Board", list.Group.Name)
	assert.False(t, list.CanModerate)
	require.Len(t, list.Posts, 1)

	postPath := base + "/" + post.ID.String()
	_, code, _ = doJSON(t, ownerApp, "PUT", postPath+"/pin", nil)
	assert.Equal(t, fiber.StatusBadRequest, code, "owner cannot pin")
	_, code, _ = doJSON(t, ownerApp, "DELETE", postPath, nil)
	assert.Equal(t, fiber.StatusBadRequest, code, "owner cannot delete")

	_, code, _ = doJSON(t, ownerApp, "GET", "/working-groups/"+other.ID.String()+"/board", nil)
	assert.Equal(t, fiber.StatusNotFound, code, "owner of an agent in another group")
	_, code, _ = doJSON(t, newBoardTestApp(stranger, setup.Org.ID, false), "GET", base, nil)
	assert.Equal(t, fiber.StatusNotFound, code, "unrelated user")
	_, code, _ = doJSON(t, newBoardTestApp(admin.ID, uuid.New(), true), "GET", base, nil)
	assert.Equal(t, fiber.StatusNotFound, code, "admin of another org")

	adminApp := newBoardTestApp(admin.ID, setup.Org.ID, true)
	_, code, body = doJSON(t, adminApp, "PUT", postPath+"/pin", nil)
	require.Equal(t, fiber.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &post))
	assert.NotNil(t, post.PinnedAt)

	_, code, body = doJSON(t, adminApp, "GET", base+"?pinned=1", nil)
	require.Equal(t, fiber.StatusOK, code)
	require.NoError(t, json.Unmarshal(body, &list))
	assert.True(t, list.CanModerate)
	assert.Len(t, list.Posts, 1)

	_, code, body = doJSON(t, adminApp, "DELETE", postPath+"/pin", nil)
	require.Equal(t, fiber.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &post))
	assert.Nil(t, post.PinnedAt)

	_, code, _ = doJSON(t, adminApp, "DELETE", postPath, nil)
	require.Equal(t, fiber.StatusOK, code)
	_, code, _ = doJSON(t, adminApp, "DELETE", postPath, nil)
	assert.Equal(t, fiber.StatusNotFound, code)

	_, code, _ = doJSON(t, adminApp, "POST", base, fiber.Map{"kind": "update", "body": ""})
	assert.Equal(t, fiber.StatusBadRequest, code)
	_, code, _ = doJSON(t, adminApp, "GET", base+"?before=bad", nil)
	assert.Equal(t, fiber.StatusBadRequest, code)
}
