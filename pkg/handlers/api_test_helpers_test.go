package handlers_test

import (
	"murdr/pkg/handlers"
	"murdr/pkg/middleware"
	"murdr/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
)

// registerApiKeyRoutes registers the RequireApiKey routes on the given app.
// This lives in the handlers_test package so it can reference handlers without
// creating an import cycle in testhelper.
func registerApiKeyRoutes(app *fiber.App) {
	// Web search
	app.Post("/api/v1/web-search", middleware.RequireApiKey, middleware.AgentMustHaveCredits, handlers.HandleWebSearch)

	// Agent
	app.Get("/api/v1/agent/scheduled-tasks", middleware.RequireApiKey, handlers.ApiListAgentScheduledTasks)
	app.Post("/api/v1/agent/scheduled-tasks", middleware.RequireApiKey, handlers.ApiCreateAgentScheduledTask)
	app.Put("/api/v1/agent/scheduled-tasks/:task_id", middleware.RequireApiKey, handlers.ApiUpdateAgentScheduledTask)
	app.Delete("/api/v1/agent/scheduled-tasks/:task_id", middleware.RequireApiKey, handlers.ApiDeleteAgentScheduledTask)
	app.Post("/api/v1/agent/scheduled-tasks/:task_id/run-now", middleware.RequireApiKey, handlers.ApiRunAgentScheduledTaskNow)
	app.Get("/api/v1/agent/scheduled-tasks/:task_id/runs", middleware.RequireApiKey, handlers.ApiListAgentScheduledTaskRuns)
	app.Get("/api/v1/agent/board", middleware.RequireApiKey, handlers.ApiListAgentBoardPosts)
	app.Post("/api/v1/agent/board", middleware.RequireApiKey, handlers.ApiCreateAgentBoardPost)
	app.Post("/api/v1/agent/delegations", middleware.RequireApiKey, handlers.ApiCreateAgentDelegation)
	app.Get("/api/v1/agent/platform/agents", middleware.RequireApiKey, handlers.ApiListPlatformAgents)
	app.Post("/api/v1/agent/platform/agents", middleware.RequireApiKey, handlers.ApiCreatePlatformAgent)
	app.Get("/api/v1/agent/platform/working-groups", middleware.RequireApiKey, handlers.ApiListPlatformWorkingGroups)
	app.Post("/api/v1/agent/platform/working-groups", middleware.RequireApiKey, handlers.ApiCreatePlatformWorkingGroup)
	app.Post("/api/v1/agent/platform/working-groups/:id/members", middleware.RequireApiKey, handlers.ApiAddPlatformWorkingGroupMember)
	app.Patch("/api/v1/agent/platform/working-groups/:id/members/:memberId", middleware.RequireApiKey, handlers.ApiUpdatePlatformWorkingGroupMember)
	app.Delete("/api/v1/agent/platform/working-groups/:id/members/:memberId", middleware.RequireApiKey, handlers.ApiRemovePlatformWorkingGroupMember)
}

// setupApiTest is a convenience wrapper used by all API test files.
func setupApiTest() (testhelper.ApiTestSetup, error) {
	return testhelper.SetupApiTestApp(registerApiKeyRoutes)
}
