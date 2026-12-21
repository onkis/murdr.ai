package handlers

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"murdr/pkg/database"
	"murdr/pkg/middleware"
	"murdr/pkg/model"
	"murdr/pkg/static"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

// agentAppCurrentUser is the window.CurrentUser bootstrap for the /agent app.
type agentAppCurrentUser struct {
	ID          any               `json:"id"`
	Name        any               `json:"name"`
	Email       any               `json:"email"`
	OrgName     string            `json:"org_name"`
	Role        model.Role        `json:"role"`
	Permissions model.Permissions `json:"permissions"`
}

// AgentApp renders the agents Vue app shell at /agent with the
// CurrentUser bootstrap data.
func AgentApp(c fiber.Ctx) error {
	db := database.DB

	userId := middleware.GetUserIdFromSessionAsUUID(c)
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	org := model.Org{}
	if err := db.Model(&org).Where("id = ?", orgId).First(&org).Error; err != nil {
		log.Println("agent app: problem finding org for user", err)
		return c.SendStatus(401)
	}

	role := model.Role{}
	if err := db.Where("user_id = ? AND org_id = ?", userId, orgId).First(&role).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		// Disabled since the session's role was cached: sign in again.
		return c.Redirect().Status(fiber.StatusFound).To("/login")
	} else if err != nil {
		return err
	}

	cu := agentAppCurrentUser{
		ID:          userId,
		Name:        c.Locals("user_name"),
		Email:       c.Locals("user_email"),
		OrgName:     org.Name,
		Role:        role,
		Permissions: role.Permissions,
	}

	jsonBytes, err := json.Marshal(cu)
	if err != nil {
		return err
	}

	return c.Render("agent", fiber.Map{
		"currentUser": string(jsonBytes),
		"buildId":     agentAppBuildId(),
	})
}

// agentAppBuildId reads the build id Dockerfile.server writes next to the bundle.
// In DEV nothing writes it, so it is usually empty there.
func agentAppBuildId() string {
	var fileBytes []byte
	var err error

	isDev := os.Getenv("RUN_ENV") == "DEV"
	if isDev {
		fileBytes, err = os.ReadFile("./pkg/static/files/dist/agent/build_id")
	} else {
		fileBytes, err = static.EmbedStaticDir.ReadFile("files/dist/agent/build_id")
	}

	if err != nil {
		if isDev && errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		log.Println("agent app: failed to read build_id", err)
		return ""
	}
	return string(fileBytes)
}
