package router

import (
	"murdr/pkg/handlers"
	"murdr/pkg/llmproxy"
	"murdr/pkg/llmproxy/murdrbackend"
	"murdr/pkg/middleware"

	"github.com/gofiber/fiber/v3"
)

func Initialize(app *fiber.App) {
	MiddlewareConfig(app)

	// Register LLM proxy routes (no /api prefix, uses per-request token auth)
	llmproxy.Register(app, murdrbackend.New())

	/* ROUTES */

	/* CSP violation report sink — browsers POST here when CSP is violated. */
	app.Post("/csp-report", handlers.CSPReport)

	app.Get("/", handlers.HandleLogin)

	app.Get("/agent", middleware.RequiresUser, handlers.AgentApp)

	/* OpenHands */
	app.Post("/api/openhands/agents", middleware.RequiresUser, handlers.CreateOpenHandsAgent)
	app.Get("/api/openhands/agents", middleware.RequiresUser, handlers.ListOpenHandsAgents)
	app.Delete("/api/openhands/agents/bulk-delete", middleware.RequiresUser, handlers.BulkDestroyAgents)
	app.Put("/api/openhands/agents/bulk-assign-owner", middleware.RequiresUser, handlers.BulkAssignAgentsOwner)
	app.Put("/api/openhands/agents/bulk-set-model", middleware.RequiresUser, handlers.BulkSetAgentsModel)
	app.Put("/api/openhands/agents/bulk-set-credit-limits", middleware.RequiresUser, handlers.BulkSetAgentsCreditLimits)
	app.Get("/api/openhands/admin/agents/summary", middleware.RequiresUser, handlers.AdminAgentsSummary)
	app.Get("/api/openhands/admin/agents/spend-summary", middleware.RequiresUser, handlers.AdminAgentsSpendSummary)
	app.Get("/api/openhands/agents/:id", middleware.RequiresUser, handlers.GetOpenHandsAgent)
	app.Put("/api/openhands/agents/:id", middleware.RequiresUser, handlers.UpdateOpenHandsAgent)
	app.Delete("/api/openhands/agents/:id", middleware.RequiresUser, handlers.DeleteOpenHandsAgent)
	app.Put("/api/openhands/agents/:id/role", middleware.RequiresUser, handlers.SetOpenHandsAgentRole)
	app.Put("/api/openhands/agents/:id/platform-access", middleware.RequiresUser, handlers.SetOpenHandsAgentPlatformAccess)
	app.Get("/api/openhands/agents/:id/usage-metrics", middleware.RequiresUser, handlers.GetOpenHandsAgentUsageMetrics)
	app.Get("/api/openhands/agents/:id/terminal", middleware.RequiresUser, handlers.OpenHandsAgentTerminal)
	app.Get("/api/openhands/agents/:id/secrets", middleware.RequiresUser, handlers.ListOpenHandsAgentSecrets)
	app.Put("/api/openhands/agents/:id/secrets/:name", middleware.RequiresUser, handlers.SetOpenHandsAgentSecret)
	app.Delete("/api/openhands/agents/:id/secrets/:name", middleware.RequiresUser, handlers.DeleteOpenHandsAgentSecret)
	app.Get("/api/openhands/agents/:id/memories", middleware.RequiresUser, handlers.ListAgentMemories)
	app.Post("/api/openhands/agents/:id/memory", middleware.RequiresUser, handlers.CreateAgentMemory)
	app.Get("/api/openhands/agents/:id/memory/:memory_id", middleware.RequiresUser, handlers.GetAgentMemory)
	app.Put("/api/openhands/agents/:id/memory/:memory_id", middleware.RequiresUser, handlers.UpdateAgentMemory)
	app.Get("/api/openhands/agents/:id/scheduled-tasks", middleware.RequiresUser, handlers.ListOpenHandsScheduledTasks)
	app.Post("/api/openhands/agents/:id/scheduled-tasks", middleware.RequiresUser, handlers.CreateOpenHandsScheduledTask)
	app.Put("/api/openhands/agents/:id/scheduled-tasks/:task_id", middleware.RequiresUser, handlers.UpdateOpenHandsScheduledTask)
	app.Delete("/api/openhands/agents/:id/scheduled-tasks/:task_id", middleware.RequiresUser, handlers.DeleteOpenHandsScheduledTask)
	app.Post("/api/openhands/agents/:id/scheduled-tasks/:task_id/run-now", middleware.RequiresUser, handlers.RunOpenHandsScheduledTaskNow)
	app.Get("/api/openhands/agents/:id/scheduled-tasks/:task_id/runs", middleware.RequiresUser, handlers.ListOpenHandsScheduledTaskRuns)
	app.Post("/api/openhands/agents/:id/messages", middleware.RequiresUser, handlers.SubmitOpenHandsMessage)
	app.Get("/api/openhands/agents/:id/threads", middleware.RequiresUser, handlers.ListOpenHandsThreads)
	app.Get("/api/openhands/agents/:id/threads/search", middleware.RequiresUser, handlers.SearchOpenHandsThreads)
	app.Post("/api/openhands/agents/:id/threads/import", middleware.RequiresUser, handlers.ImportOpenHandsThreads)
	app.Post("/api/openhands/agents/:id/threads", middleware.RequiresUser, handlers.CreateOpenHandsThread)
	app.Get("/api/openhands/thread/:id/messages", middleware.RequiresUser, handlers.ListOpenHandsMessages)
	app.Get("/api/openhands/thread/:id/messages/history", middleware.RequiresUser, handlers.ListOpenHandsMessageHistory)
	app.Delete("/api/openhands/thread/:id/messages", middleware.RequiresUser, handlers.ClearOpenHandsMessages)
	app.Get("/api/openhands/thread/:id/stream", middleware.RequiresUser, handlers.StreamOpenHandsMessages)
	app.Get("/api/openhands/thread/:id/files", middleware.RequiresUser, handlers.DownloadOpenHandsFile)
	app.Post("/api/openhands/thread/:id/stop", middleware.RequiresUser, handlers.StopOpenHandsRun)
	app.Delete("/api/openhands/thread/:id", middleware.RequiresUser, handlers.DeleteOpenHandsThread)

	/* Agent Context */
	// is_agent_admin is checked inside each handler (not via router-level
	// middleware) so a permissions failure returns 400, not a bare 401 — the
	// frontend's axios interceptor treats any 401 as "not logged in" and
	// force-redirects to /login, which is wrong for "logged in but not an
	// agent admin". These are API routes, not document/page routes, so a
	// plain 400 is enough.
	app.Get("/api/openhands/agent-context", middleware.RequiresUser, handlers.ListAgentContexts)
	app.Post("/api/openhands/agent-context", middleware.RequiresUser, handlers.CreateAgentContext)
	// Registered ahead of GET /agent-context/:id so "slugs" isn't captured as an :id.
	app.Get("/api/openhands/agent-context/slugs", middleware.RequiresUser, handlers.ListAgentContextSlugs)
	app.Post("/api/openhands/agent-context/scan-agents", middleware.RequiresUser, handlers.ScanAgentSkills)
	app.Get("/api/openhands/agent-context/:id", middleware.RequiresUser, handlers.GetAgentContext)
	app.Put("/api/openhands/agent-context/:id", middleware.RequiresUser, handlers.UpdateAgentContext)
	app.Patch("/api/openhands/agent-context/:id", middleware.RequiresUser, handlers.PatchAgentContext)
	app.Delete("/api/openhands/agent-context/:id", middleware.RequiresUser, handlers.DeleteAgentContext)
	app.Post("/api/openhands/agent-context/bulk-add-to-agents", middleware.RequiresUser, handlers.BulkAddAgentContextToAgentConfigs)
	app.Post("/api/openhands/agent-context/bulk-remove-from-agents", middleware.RequiresUser, handlers.BulkRemoveAgentContextFromAgentConfigs)

	/* Agent Working Groups */
	// is_agent_admin is checked inside each handler (400, not 401) — same
	// reasoning as the Agent Context block above.
	app.Get("/api/openhands/working-groups", middleware.RequiresUser, handlers.ListAgentWorkingGroups)
	app.Post("/api/openhands/working-groups", middleware.RequiresUser, handlers.CreateAgentWorkingGroup)
	app.Put("/api/openhands/working-groups/:id", middleware.RequiresUser, handlers.UpdateAgentWorkingGroup)
	app.Delete("/api/openhands/working-groups/:id", middleware.RequiresUser, handlers.DeleteAgentWorkingGroup)
	app.Post("/api/openhands/working-groups/:id/members", middleware.RequiresUser, handlers.AddAgentWorkingGroupMember)
	app.Patch("/api/openhands/working-groups/:id/members/:memberId", middleware.RequiresUser, handlers.UpdateAgentWorkingGroupMember)
	app.Delete("/api/openhands/working-groups/:id/members/:memberId", middleware.RequiresUser, handlers.RemoveAgentWorkingGroupMember)

	/* Agent Working Group Boards */
	// Admins, and owners of a member agent, may read/post; is_agent_admin is
	// checked inside the moderation handlers (400, not 401 — see above).
	app.Get("/api/openhands/working-groups/:id/board", middleware.RequiresUser, handlers.ListAgentGroupBoard)
	app.Post("/api/openhands/working-groups/:id/board", middleware.RequiresUser, handlers.CreateAgentGroupBoardPost)
	app.Put("/api/openhands/working-groups/:id/board/:postId/pin", middleware.RequiresUser, handlers.PinAgentGroupBoardPost)
	app.Delete("/api/openhands/working-groups/:id/board/:postId/pin", middleware.RequiresUser, handlers.UnpinAgentGroupBoardPost)
	app.Delete("/api/openhands/working-groups/:id/board/:postId", middleware.RequiresUser, handlers.DeleteAgentGroupBoardPost)

	/* Web search; the murdr_websearch tool calls this. Charges credits. */
	app.Post("/api/v1/web-search", middleware.RequireApiKey, middleware.AgentMustHaveCredits, handlers.HandleWebSearch)

	/* Agent API (sandboxes call back with their per-agent API key) */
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

	/* Login */
	app.Get("/login", handlers.HandleLogin)
	app.Get("/auth/oidc/:provider", handlers.HandleOIDCAuthorize)
	app.Get("/auth/oidc/:provider/callback", handlers.HandleOIDCCallback)
	app.Post("/auth/login", handlers.HandleLoginPost)
	app.Get("/login-code", handlers.HandleLoginCode)
	app.Post("/auth/enter-code", handlers.HandleLoginCodePost)
	app.Get("/logout", middleware.RequiresUser, handlers.HandleLogout)
	// TODO: Must secure this endpoint with api auth middleware
	app.Get("/api/test-user-login-code", middleware.RequiresUserIsTester, handlers.HandleGetLoginCodeForTestUser)

	app.Get("/api/current-user", middleware.RequiresUser, handlers.GetCurrentUser)
	app.Get("/api/user/:id", middleware.RequiresUser, handlers.GetUser)
	app.Put("/api/user/:id", middleware.RequiresUser, handlers.UpdateUser)
	app.Post("/api/user", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.CreateUserForOrg)
	app.Delete("/api/user/:id", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DisableUser)
	app.Post("/api/user/:id/reactivate", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.ReActivate)
	/* Roles */
	app.Post("/api/role/:id", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.UpdateRole)
	app.Put("/api/role/:id/credit-limits", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.UpdateRoleCreditLimits)
	app.Put("/api/roles/bulk-credit-limits", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.BulkSetRoleCreditLimits)
	app.Put("/api/roles/bulk-clear-credit-limits", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.BulkClearRoleCreditLimits)

	/* Org and User Settings */
	app.Get("/api/org", middleware.RequiresUser, handlers.GetOrgForUser)
	app.Put("/api/org/:id", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.UpdateOrgForUser)
	app.Get("/api/org/:id/provider-credentials", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.GetOrgProviderCredentials)
	app.Put("/api/org/:id/provider-credentials/aws", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.SetOrgAWSCredentials)
	app.Delete("/api/org/:id/provider-credentials/aws", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DeleteOrgAWSCredentials)
	app.Put("/api/org/:id/provider-credentials/openai", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.SetOrgOpenAIKey)
	app.Delete("/api/org/:id/provider-credentials/openai", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DeleteOrgOpenAIKey)
	app.Put("/api/org/:id/provider-credentials/openrouter", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.SetOrgOpenRouterKey)
	app.Delete("/api/org/:id/provider-credentials/openrouter", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DeleteOrgOpenRouterKey)
	app.Put("/api/org/:id/provider-credentials/scrapingbee", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.SetOrgScrapingBeeKey)
	app.Delete("/api/org/:id/provider-credentials/scrapingbee", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DeleteOrgScrapingBeeKey)
	app.Get("/api/users", middleware.RequiresUser, handlers.GetUsersForOrg)
	app.Get("/api/users-roles", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.ListUsersAndRoles)
	app.Get("/api/org/:id/credit-usage", middleware.RequiresUser, handlers.GetCreditUsageForOrg)

	/* Sandbox maintenance (admin) */
	app.Post("/api/admin/update-sandbox-software", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.RunSoftwareUpdate)
	app.Post("/api/admin/clean-sandbox-tmp", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.RunSandboxTmpClean)

	app.Get("/healthcheck", handlers.HealthCheck)

	// Debug
	app.Get("/debug/time", middleware.RequiresUser, handlers.GetUTCTime)
	app.Get("/debug/headers", middleware.RequiresUser, handlers.DebugHeaders)

	/* HANDLE 404 */
	app.Use(middleware.Handle404)
}
