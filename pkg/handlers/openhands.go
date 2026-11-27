package handlers

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/s3"
	"tiga-bot/pkg/util"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/valyala/fasthttp"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// --- Agent Config CRUD ---

type CreateOpenHandsAgentRequest struct {
	Name     string              `json:"name"`
	Settings model.AgentSettings `json:"settings"`
	// IsCreditLimitLockedByAdmin lets an agent admin create an agent
	// already locked. Only an agent admin may set this — see the handler.
	// Omitted (or false) leaves the new agent owner-editable, same as
	// every agent created without it.
	IsCreditLimitLockedByAdmin *bool `json:"is_credit_limit_locked_by_admin"`
}

var (
	errCreateOpenHandsAgentConfig = errors.New("failed to create agent config")
	errCreateOpenHandsAgentAPIKey = errors.New("failed to create agent config api key")
)

// CreateOpenHandsAgent creates a new OpenHands agent config for the user's org.
func CreateOpenHandsAgent(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	userId := middleware.GetUserIdFromSessionAsUUID(c)

	req := CreateOpenHandsAgentRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if req.Name == "" {
		return c.Status(fiber.StatusBadRequest).SendString("name is required")
	}

	req.Settings.Runner = agentruntime.NormalizeRunner(req.Settings.Runner)
	if req.Settings.APIKey != "" {
		if err := agentruntime.ValidateProviderKey(c.RequestCtx(), req.Settings); err != nil {
			return c.Status(fiber.StatusBadRequest).SendString(err.Error())
		}
	}

	creditLimits := model.AgentCreditLimitSettings{}
	if req.IsCreditLimitLockedByAdmin != nil {
		isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
		if !isAgentAdmin {
			return c.Status(fiber.StatusForbidden).SendString("Only agent admins can lock or unlock credit limits")
		}
		creditLimits.IsCreditLimitLockedByAdmin = *req.IsCreditLimitLockedByAdmin
	}

	config, err := createOpenHandsAgentForUser(
		c.RequestCtx(),
		database.DB,
		orgId,
		userId,
		req.Name,
		req.Settings,
		creditLimits,
	)
	if errors.Is(err, errCreateOpenHandsAgentConfig) {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create agent config")
	}
	if errors.Is(err, errCreateOpenHandsAgentAPIKey) {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create agent config api key")
	}
	if err != nil {
		return err
	}

	return c.JSON(redactAgent(config))
}

func createOpenHandsAgentForUser(
	ctx context.Context,
	db *gorm.DB,
	orgID uuid.UUID,
	userID uuid.UUID,
	name string,
	settings model.AgentSettings,
	creditLimits model.AgentCreditLimitSettings,
) (model.AgentConfig, error) {
	// Secrets are writable only through the secrets endpoints, which validate
	// and encrypt each value. A create request must not store them directly.
	settings.Secrets = nil
	config := model.AgentConfig{
		OrgId:        orgID,
		UserId:       userID,
		Name:         name,
		Status:       model.OH_AGENT_STATUS_NOTFOUND,
		Settings:     settings,
		CreditLimits: creditLimits,
	}
	if err := db.Create(&config).Error; err != nil {
		return config, fmt.Errorf("%w: %v", errCreateOpenHandsAgentConfig, err)
	}

	key := model.ApiKey{
		UserId:  config.UserId,
		OrgId:   config.OrgId,
		AgentId: config.ID,
	}
	if err := db.Create(&key).Error; err != nil {
		return config, fmt.Errorf("%w: %v", errCreateOpenHandsAgentAPIKey, err)
	}

	config.Settings.TigaApiKeyId = key.ID.String()

	// Get the sandbox without waiting for it. A warm pool sandbox is already
	// running, so the agent starts RUNNING. Otherwise the sandbox is created in
	// the background: the agent starts STARTING, the UI polls GET /agents/:id,
	// which reports the setup step, and finishSandboxSetup records the outcome.
	// While sandboxes are turned off (local/dev/test) nothing is created and the
	// agent keeps NOTFOUND with no sandbox name. An error leaves the agent
	// ERRORED with no sandbox name rather than a dangling reference.
	warm, pending, err := agentruntime.StartSandbox(ctx, db, &config, func(serr error) {
		finishSandboxSetup(db, config.ID, serr)
	})
	switch {
	case err != nil:
		log.Printf("openhands create: start sandbox for %s: %v", config.ID, err)
		config.Status = model.OH_AGENT_STATUS_ERRORED
		config.Settings.SandboxName = ""
		config.SetupError = err.Error()
	case warm:
		config.Status = model.OH_AGENT_STATUS_RUNNING
	case pending:
		config.Status = model.OH_AGENT_STATUS_STARTING
		config.SetupStage = agentruntime.SetupStagePreparing
	}

	if err := db.Save(&config).Error; err != nil {
		return config, err
	}

	return config, nil
}

// finishSandboxSetup records the outcome of a background sandbox create on the
// agent row. It only touches a row that is still STARTING, so it cannot undo a
// delete or a later status change. On failure it also clears the sandbox name:
// the sandbox was deleted, and an agent with no sandbox name keeps ERRORED
// instead of being refreshed to NOTFOUND.
func finishSandboxSetup(db *gorm.DB, agentID uuid.UUID, setupErr error) {
	// SkipHooks: AgentConfig.BeforeSave validates the whole struct, and this
	// update has no loaded row to validate, only two columns to set.
	q := db.Session(&gorm.Session{SkipHooks: true}).Model(&model.AgentConfig{}).
		Where("id = ? AND status = ?", agentID, model.OH_AGENT_STATUS_STARTING)
	var err error
	if setupErr != nil {
		err = q.Updates(map[string]any{
			"status":   model.OH_AGENT_STATUS_ERRORED,
			"settings": gorm.Expr("settings - 'sandbox_name'"),
		}).Error
	} else {
		err = q.Update("status", model.OH_AGENT_STATUS_RUNNING).Error
	}
	if err != nil {
		log.Printf("openhands create: record sandbox setup result for %s: %v", agentID, err)
	}
}

// agentConfigWithOwner embeds AgentConfig and adds the owning user's display
// name, resolved via a LEFT JOIN to users in ListOpenHandsAgents.
type agentConfigWithOwner struct {
	model.AgentConfig
	OwnerName string `json:"owner_name"`
	// CreditsUsedToday is filled in after the main query, from a single
	// batched sum over api_uses for just this page's agent ids — see
	// model.AgentCreditsSpentTodayByAgentId.
	CreditsUsedToday int64 `json:"credits_used_today"`
}

// openHandsAgentSortColumns maps the sort_by values ListOpenHandsAgents
// accepts (via the Tiga-Pagination header) to the actual SQL each sorts by.
// Keeping this as an allowlist — rather than interpolating sort_by directly
// into the ORDER BY clause — is what makes it safe to build that clause with
// fmt.Sprintf below.
var openHandsAgentSortColumns = map[string]string{
	// Treats an empty (or null) name as "ZZZ" so blank-named agents sort to
	// the end instead of the front — plain ASC would otherwise put "" ahead
	// of every real name.
	"name":       `CASE WHEN COALESCE(agent_configs.name, '') = '' THEN 'ZZZ' ELSE agent_configs.name END`,
	"owner":      "owner_name",
	"status":     "agent_configs.status",
	"model":      "agent_configs.settings->>'model'",
	"created_at": "agent_configs.created_at",
	"updated_at": "agent_configs.updated_at",
}

// ListOpenHandsAgents lists OpenHands agent configs for the user's org, each
// annotated with the owning user's display name. Agent admins see every agent
// in the org and may narrow to one owner via ?user_id=; everyone else sees only
// their own agents (the param is ignored for non-admins). The Tiga-Filter
// header's search_term filters by agent name, owner name, or model; the
// Tiga-Pagination header's sort_by/sort_order control ordering (default
// name/asc — see openHandsAgentSortColumns for the allowed sort_by values).
// ?include_spend=true additionally runs a second query to fill in each row's
// CreditsUsedToday; it defaults to false since most callers (e.g. the
// OpenHands chat sidebar) don't render that figure and shouldn't pay for it —
// the admin fleet console is the one caller that passes it explicitly.
func ListOpenHandsAgents(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	userId := middleware.GetUserIdFromSessionAsUUID(c)
	// Only agent admins get the org-wide view — mirrors the "is_agent_admin"
	// gate AdminAgentsSummary/BulkAssignAgentsOwner already use for the admin
	// fleet console. Plain org admins do NOT qualify.
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	canSeeAllAgents := isAgentAdmin

	/* Parse Request Headers */
	filterHeaderStr := c.Get("Tiga-Filter")
	paginationHeaderStr := c.Get("Tiga-Pagination")
	filterHeader := TigaFilterHeader{}
	paginationHeader := TigaPaginationHeader{}

	if filterHeaderStr != "" {
		if filterParseErr := json.Unmarshal([]byte(filterHeaderStr), &filterHeader); filterParseErr != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Tiga-Filter header is invalid")
		}
	}

	if paginationHeaderStr != "" {
		if paginationParseErr := json.Unmarshal([]byte(paginationHeaderStr), &paginationHeader); paginationParseErr != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Tiga-Pagination header is invalid")
		}
	}

	sortColumn, ok := openHandsAgentSortColumns[paginationHeader.SortBy]
	if !ok {
		sortColumn = openHandsAgentSortColumns["name"]
	}
	sortOrder := "ASC"
	if strings.EqualFold(paginationHeader.SortOrder, "desc") {
		sortOrder = "DESC"
	}

	q := database.DB.
		Table("agent_configs").
		Select("agent_configs.*, users.name AS owner_name").
		Joins("LEFT JOIN users ON users.id = agent_configs.user_id").
		Where("agent_configs.org_id = ?", orgId).
		Where("agent_configs.deleted_at IS NULL")

	if canSeeAllAgents {
		// Admin: optionally narrow to a single owner.
		if raw := c.Query("user_id"); raw != "" {
			if uid, perr := uuid.Parse(raw); perr == nil {
				q = q.Where("agent_configs.user_id = ?", uid)
			}
		}
	} else {
		// Non-admin: ignore any param, force own agents.
		q = q.Where("agent_configs.user_id = ?", userId)
	}

	if search := strings.TrimSpace(filterHeader.SearchTerm); search != "" {
		like := "%" + search + "%"
		q = q.Where(
			"agent_configs.name ILIKE ? OR users.name ILIKE ? OR agent_configs.settings->>'model' ILIKE ?",
			like, like, like,
		)
	}

	if status := fiber.Query[int](c, "status", -1); status >= 0 {
		q = q.Where("agent_configs.status = ?", status)
	}

	var rows []agentConfigWithOwner
	if err := q.
		Order(fmt.Sprintf("%s %s", sortColumn, sortOrder)).
		Order("agent_configs.created_at DESC").
		Scan(&rows).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list agents")
	}

	if fiber.Query[bool](c, "include_spend", false) {
		agentIds := make([]uuid.UUID, len(rows))
		for i := range rows {
			agentIds[i] = rows[i].ID
		}

		creditsByAgent, err := model.AgentCreditsSpentTodayByAgentId(database.DB, orgId, agentIds)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to load agent credit usage")
		}

		for i := range rows {
			rows[i].CreditsUsedToday = creditsByAgent[rows[i].ID]
		}
	}

	for i := range rows {
		rows[i].AgentConfig = redactAgent(rows[i].AgentConfig)
	}

	return c.JSON(rows)
}

// AdminAgentsSummaryResponse holds per-status agent counts and owner count
// for the admin fleet console's stat cards.
type AdminAgentsSummaryResponse struct {
	Total       int64 `json:"total"`
	Running     int64 `json:"running"`
	Starting    int64 `json:"starting"`
	Errored     int64 `json:"errored"`
	Deleting    int64 `json:"deleting"`
	Terminated  int64 `json:"terminated"`
	Deactivated int64 `json:"deactivated"`
	NotFound    int64 `json:"not_found"`
	Owners      int64 `json:"owners"`
}

// AdminAgentsSummary reports org-wide agent counts by status. Restricted to
// agent admins, since it exposes org-wide counts.
func AdminAgentsSummary(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusForbidden).SendString("Admin access required")
	}

	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	var statusRows []struct {
		Status int   `gorm:"column:status"`
		Count  int64 `gorm:"column:count"`
	}
	if err := database.DB.
		Table("agent_configs").
		Select("status, COUNT(*) AS count").
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Group("status").
		Scan(&statusRows).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load agent summary")
	}

	resp := AdminAgentsSummaryResponse{}
	for _, r := range statusRows {
		resp.Total += r.Count
		switch r.Status {
		case model.OH_AGENT_STATUS_RUNNING:
			resp.Running = r.Count
		case model.OH_AGENT_STATUS_STARTING:
			resp.Starting = r.Count
		case model.OH_AGENT_STATUS_ERRORED:
			resp.Errored = r.Count
		case model.OH_AGENT_STATUS_DELETING:
			resp.Deleting = r.Count
		case model.OH_AGENT_STATUS_TERMINATED:
			resp.Terminated = r.Count
		case model.OH_AGENT_STATUS_DEACTIVATED:
			resp.Deactivated = r.Count
		case model.OH_AGENT_STATUS_NOTFOUND:
			resp.NotFound = r.Count
		}
	}

	if err := database.DB.
		Table("agent_configs").
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Distinct("user_id").
		Count(&resp.Owners).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load agent summary")
	}

	return c.JSON(resp)
}

// AdminAgentsSpendSummaryResponse holds the org's credit budget balance plus
// agent-specific spend for the admin fleet console's Spend stat cards.
type AdminAgentsSpendSummaryResponse struct {
	// MaxCreditBudget is the org's max credit budget (0 = no org cap) and
	// RemainingBudget what is left of it (0 when there is no cap) —
	// platform-wide, not agent-specific.
	MaxCreditBudget int64 `json:"max_credit_budget"`
	RemainingBudget int64 `json:"remaining_budget"`
	// TodaySpend/TodayCap sum today's credits_used and effective daily caps
	// across every non-deleted agent in the org.
	TodaySpend int64 `json:"today_spend"`
	TodayCap   int64 `json:"today_cap"`
	// LifetimeAgentSpend is all-time credits_used attributed to agents.
	LifetimeAgentSpend int64 `json:"lifetime_agent_spend"`
}

// AdminAgentsSpendSummary reports the org's credit balance plus agent spend
// (today vs. cap, and lifetime). Restricted to agent admins.
func AdminAgentsSpendSummary(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusForbidden).SendString("Admin access required")
	}

	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	org := model.Org{}
	if err := database.DB.Where("id = ?", orgId).First(&org).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load org")
	}

	totalSpent, err := util.OrgCreditsSpent(database.DB, orgId)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load org credits spent")
	}
	var remainingBudget int64
	if org.MaxCreditBudget > 0 {
		remainingBudget = max(org.MaxCreditBudget-totalSpent, 0)
	}

	var agents []model.AgentConfig
	if err := database.DB.
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Find(&agents).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load agents")
	}

	var todayCap int64
	for _, a := range agents {
		limit := int64(a.CreditLimits.DailyLimit)
		if !a.CreditLimits.DailyLimitEnabled || limit == 0 {
			limit = model.DefaultAgentDailyCreditLimit
		}
		todayCap += limit
	}

	todaySpend, err := model.OrgAgentCreditsSpentToday(database.DB, orgId)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load today's agent spend")
	}

	lifetimeSpend, err := model.OrgAgentLifetimeCreditsSpent(database.DB, orgId)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load lifetime agent spend")
	}

	return c.JSON(AdminAgentsSpendSummaryResponse{
		MaxCreditBudget:    org.MaxCreditBudget,
		RemainingBudget:    remainingBudget,
		TodaySpend:         todaySpend,
		TodayCap:           todayCap,
		LifetimeAgentSpend: lifetimeSpend,
	})
}

// GetOpenHandsAgent returns a single OpenHands agent config. The status is
// refreshed live from the sandbox engine (and the cached column updated), and
// setup_stage / setup_error report a new agent's background sandbox setup.
func GetOpenHandsAgent(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	// While the sandbox is still being created in the background, the engine has
	// no container yet (or one that is not ready), so a live refresh would wrongly
	// report NOTFOUND or RUNNING. Report the setup step and keep the stored status.
	setup, hasSetup := agentruntime.SandboxSetupStatus(cfg.ID)
	if hasSetup {
		cfg.SetupStage, cfg.SetupError = setup.Stage, setup.Error
	}
	if cfg.Settings.SandboxName != "" && !(hasSetup && setup.Active) {
		if live := agentruntime.LiveStatus(c.RequestCtx(), cfg.Settings.SandboxName); live >= 0 && live != cfg.Status {
			cfg.Status = live
			if uerr := database.DB.Model(cfg).Update("status", live).Error; uerr != nil {
				log.Printf("openhands get: refresh status %s: %v", cfg.ID, uerr)
			}
		}
	}
	if summary, gerr := model.GetWorkingGroupSummaryForAgent(database.DB, cfg.ID); gerr != nil {
		log.Printf("openhands get: working group for %s: %v", cfg.ID, gerr)
	} else {
		cfg.WorkingGroup = summary
	}
	return c.JSON(redactAgent(*cfg))
}

type UpdateOpenHandsAgentRequest struct {
	Name         string                          `json:"name"`
	Settings     *model.AgentSettings            `json:"settings"`
	CreditLimits *model.AgentCreditLimitSettings `json:"agent_credit_limits"`
	// ClearAPIKey explicitly wipes Settings.APIKey when the user switches an
	// agent back to the proxy ("Tiga") path. Required because Go's json
	// unmarshaler can't distinguish an absent api_key field from "" — without
	// this flag, "leave blank to keep existing key" UX would be ambiguous.
	ClearAPIKey bool `json:"clear_api_key"`
}

// UpdateOpenHandsAgent updates an existing OpenHands agent config.
func UpdateOpenHandsAgent(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := UpdateOpenHandsAgentRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if req.Name != "" {
		cfg.Name = req.Name
	}
	if req.CreditLimits != nil {
		isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
		if !isAgentAdmin {
			if cfg.CreditLimits.IsCreditLimitLockedByAdmin {
				return c.Status(fiber.StatusForbidden).SendString("Credit limits are locked by your agent admin")
			}
			// Only an agent admin may ever turn the lock on/off — a
			// non-admin's payload can't smuggle it in, whatever it contains.
			req.CreditLimits.IsCreditLimitLockedByAdmin = false
		}
		cfg.CreditLimits = *req.CreditLimits
	}
	if req.Settings != nil {
		// Preserve sandbox lifecycle fields — those are managed by the
		// session manager, not the client.
		prevSandbox := cfg.Settings.SandboxName
		prevKey := cfg.Settings.APIKey
		prevSubagents := cfg.Settings.Subagents
		prevSecrets := cfg.Settings.Secrets
		prevRunner := cfg.Settings.Runner
		cfg.Settings = *req.Settings
		// A client that does not send a runner is not choosing one.
		if cfg.Settings.Runner == "" {
			cfg.Settings.Runner = prevRunner
		}
		cfg.Settings.Runner = agentruntime.NormalizeRunner(cfg.Settings.Runner)
		cfg.Settings.SandboxName = prevSandbox
		// Subagent choices are writable only through the dedicated endpoint, so
		// a general settings save cannot drop them.
		cfg.Settings.Subagents = prevSubagents
		// Secrets are writable only through the secrets endpoints. The client
		// never receives them, so a settings save would otherwise drop them.
		cfg.Settings.Secrets = prevSecrets

		switch {
		case req.ClearAPIKey:
			// User switched back to the proxy path; wipe key (and optional base URL).
			cfg.Settings.APIKey = ""
			cfg.Settings.BaseURL = ""
		case cfg.Settings.APIKey == "":
			// Empty incoming key + no clear flag → "leave blank to keep existing".
			cfg.Settings.APIKey = prevKey
		}

		// Re-validate only when the resulting key is non-empty AND it
		// actually changed. Renaming the agent shouldn't hit the provider.
		if cfg.Settings.APIKey != "" && cfg.Settings.APIKey != prevKey {
			if verr := agentruntime.ValidateProviderKey(c.RequestCtx(), cfg.Settings); verr != nil {
				return c.Status(fiber.StatusBadRequest).SendString(verr.Error())
			}
		}
	}
	if err := database.DB.Save(cfg).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to update agent")
	}
	return c.JSON(redactAgent(*cfg))
}

// DeleteOpenHandsAgent soft-deletes an OpenHands agent config and deletes its
// sandbox so the container doesn't leak.
func DeleteOpenHandsAgent(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	if err := deleteAgentConfigCascade(c.RequestCtx(), cfg); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to delete agent")
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// deleteAgentConfigCascade tears down an agent's live sandbox (best effort),
// revokes its cached API key, and removes its scheduled tasks and config
// row. Shared by DeleteOpenHandsAgent and BulkDestroyAgents so both delete
// paths clean up the same way.
func deleteAgentConfigCascade(ctx context.Context, cfg *model.AgentConfig) error {
	if cfg.Settings.SandboxName != "" {
		if derr := agentruntime.DeleteSandbox(ctx, cfg.Settings.SandboxName); derr != nil {
			log.Printf("openhands delete: delete sandbox %s: %v (continuing)", cfg.Settings.SandboxName, derr)
		}
	}

	apiKey := model.ApiKey{}
	apiFindErr := database.DB.
		Where("agent_id = ?", cfg.ID).
		Where("org_id = ?", cfg.OrgId).
		First(&apiKey).Error

	if apiFindErr != nil && !errors.Is(apiFindErr, gorm.ErrRecordNotFound) {
		return apiFindErr
	}

	middleware.ClearApiKeyCache(ctx, apiKey.Key)

	if err := model.DeleteWorkingGroupMembershipForAgent(database.DB, cfg.ID); err != nil {
		return err
	}

	if err := database.DB.
		Where("agent_config_id = ? AND org_id = ?", cfg.ID, cfg.OrgId).
		Delete(&model.AgentScheduledTask{}).Error; err != nil {
		return err
	}

	return database.DB.Delete(cfg).Error
}

// BulkDestroyAgentsRequest mirrors BulkDestroyPeopleRequest's shape: either
// an explicit list of ids, or select_all (every agent the caller's current
// list view would show, via the same search_term ListOpenHandsAgents
// accepts) minus excluded_agent_ids. There's no filter/list_id here —
// agent_configs isn't a per-org dynamic table and has no list-membership
// concept, so search_term is the only scoping "select all" needs.
type BulkDestroyAgentsRequest struct {
	AgentIds         []uuid.UUID `json:"agent_ids"`
	ExcludedAgentIds []uuid.UUID `json:"excluded_agent_ids"`
	SearchTerm       string      `json:"search_term"`
	SelectAll        bool        `json:"select_all"`
	// UserId/Status mirror the list view's owner/status filters — when set,
	// select_all only resolves to agents matching them too (see
	// GetAgentIdsFromBulkActionFilter), so "select all" while filtered
	// targets what's on screen, not every org agent matching search_term.
	UserId uuid.UUID `json:"user_id"`
	Status *int      `json:"status"`
}

// BulkDestroyAgents handles DELETE /api/openhands/agents/bulk-delete (a body
// on DELETE, same as /api/people's BulkDestroyPeople). Deletes
// are best-effort per agent (mirroring DeleteOpenHandsAgent's tolerance for
// an already-gone sandbox/API key) — one agent failing doesn't abort the
// rest; the response reports how many succeeded.
func BulkDestroyAgents(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	userId := middleware.GetUserIdFromSessionAsUUID(c)
	// Only agent admins get org-wide access — mirrors the "is_agent_admin"
	// gate ListOpenHandsAgents/AdminAgentsSummary/BulkAssignAgentsOwner
	// already use. Plain org admins do NOT qualify.
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	canManageAllAgents := isAgentAdmin

	body := BulkDestroyAgentsRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}

	agentIds, err := model.GetAgentIdsFromBulkActionFilter(
		database.DB, orgId, userId, body.AgentIds, body.ExcludedAgentIds, body.SearchTerm, body.SelectAll, canManageAllAgents, body.UserId, body.Status,
	)
	if err != nil {
		return err
	}
	if len(agentIds) == 0 {
		return c.JSON(fiber.Map{"deleted": 0})
	}

	// Re-scope by owner here too (not just inside GetAgentIdsFromBulkActionFilter)
	// so an explicit agent_ids list from a non-admin can't reach into another
	// user's agents — selectAll already scopes correctly, but explicit ids
	// are caller-supplied and must be re-checked against the DB.
	q := database.DB.
		Where("org_id = ?", orgId).
		Where("id IN ?", agentIds)
	if !canManageAllAgents {
		q = q.Where("user_id = ?", userId)
	}

	var configs []model.AgentConfig
	if err := q.Find(&configs).Error; err != nil {
		return err
	}

	deleted := 0
	for i := range configs {
		if err := deleteAgentConfigCascade(c.RequestCtx(), &configs[i]); err != nil {
			log.Printf("bulk delete agents: agent %s: %v (continuing)", configs[i].ID, err)
			continue
		}
		deleted++
	}

	return c.JSON(fiber.Map{"deleted": deleted})
}

// BulkAssignAgentsOwnerRequest mirrors BulkDestroyAgentsRequest's
// ids/excluded_ids/search_term/select_all shape, plus the user to reassign
// ownership to.
type BulkAssignAgentsOwnerRequest struct {
	AgentIds         []uuid.UUID `json:"agent_ids"`
	ExcludedAgentIds []uuid.UUID `json:"excluded_agent_ids"`
	SearchTerm       string      `json:"search_term"`
	SelectAll        bool        `json:"select_all"`
	NewOwnerId       uuid.UUID   `json:"new_owner_id"`
	// FilterUserId/Status mirror the list view's owner/status filters — the
	// *current* owner/status select_all is narrowed to, distinct from
	// NewOwnerId (who agents get reassigned to). See BulkDestroyAgentsRequest.
	FilterUserId uuid.UUID `json:"user_id"`
	Status       *int      `json:"status"`
}

// BulkAssignAgentsOwner handles PUT /api/openhands/agents/bulk-assign-owner.
// Restricted to agent admins — reassigning an agent's owner changes who can
// manage/delete it and who its credit usage counts toward, which is an
// org-wide admin action rather than something an agent's own owner can do
// to their own agents.
func BulkAssignAgentsOwner(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusForbidden).SendString("Admin access required")
	}

	body := BulkAssignAgentsOwnerRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	if body.NewOwnerId == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).SendString("new_owner_id is required")
	}

	var newOwnerInOrg int64
	if err := database.DB.
		Model(&model.Role{}).
		Where("org_id = ?", orgId).
		Where("user_id = ?", body.NewOwnerId).
		Count(&newOwnerInOrg).Error; err != nil {
		return err
	}
	if newOwnerInOrg == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("new_owner_id must belong to this org")
	}

	// Agent admins act on every agent in the org here, not just their own —
	// that's the point of a bulk owner reassignment tool. Pass true
	// unconditionally so select_all resolves org-wide (userId is unused on
	// that branch, so uuid.Nil is fine here).
	agentIds, err := model.GetAgentIdsFromBulkActionFilter(
		database.DB, orgId, uuid.Nil, body.AgentIds, body.ExcludedAgentIds, body.SearchTerm, body.SelectAll, true, body.FilterUserId, body.Status,
	)
	if err != nil {
		return err
	}
	if len(agentIds) == 0 {
		return c.JSON(fiber.Map{"updated": 0})
	}

	// Each agent has one API key, and RequireApiKey acts as the key's user,
	// so the key must follow the owner.
	var agentKeys []model.ApiKey
	var rowsAffected int64
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		// Table (not Model) — Model(&model.AgentConfig{}) would run AgentConfig's
		// BeforeSave/Validate hooks against that throwaway zero-value struct
		// (empty Name, etc.) instead of the rows actually being updated, failing
		// validation every time. A plain scoped table update needs no hooks.
		result := tx.
			Table("agent_configs").
			Where("org_id = ?", orgId).
			Where("id IN ?", agentIds).
			Update("user_id", body.NewOwnerId)
		if result.Error != nil {
			return result.Error
		}
		rowsAffected = result.RowsAffected

		return tx.
			Model(&agentKeys).
			Clauses(clause.Returning{Columns: []clause.Column{{Name: "key"}}}).
			Where("org_id = ?", orgId).
			Where("agent_id IN ?", agentIds).
			Update("user_id", body.NewOwnerId).Error
	})
	if err != nil {
		return err
	}
	// New spend on these agents now counts toward the new owner.
	model.InvalidateAgentOwnerCache(orgId, agentIds...)

	// Drop the cached key identity so the new owner applies immediately.
	for _, key := range agentKeys {
		middleware.ClearApiKeyCache(c.RequestCtx(), key.Key)
	}

	return c.JSON(fiber.Map{"updated": rowsAffected})
}

// BulkSetAgentsModelRequest mirrors BulkDestroyAgentsRequest's
// ids/excluded_ids/search_term/select_all shape, plus the model (required)
// and an optional BYOK api_key/base_url — the same pairing SetModelModal
// offers for a single agent, applied here to every targeted agent at once.
type BulkSetAgentsModelRequest struct {
	AgentIds         []uuid.UUID `json:"agent_ids"`
	ExcludedAgentIds []uuid.UUID `json:"excluded_agent_ids"`
	SearchTerm       string      `json:"search_term"`
	SelectAll        bool        `json:"select_all"`
	Model            string      `json:"model"`
	ApiKey           string      `json:"api_key"`
	BaseURL          string      `json:"base_url"`
	// UserId/Status mirror the list view's owner/status filters — see
	// BulkDestroyAgentsRequest.
	UserId uuid.UUID `json:"user_id"`
	Status *int      `json:"status"`
}

// BulkSetAgentsModel handles PUT /api/openhands/agents/bulk-set-model.
// Like BulkDestroyAgents (and unlike BulkAssignAgentsOwner), this isn't
// admin-only — an agent's own owner can already change its model (and set
// their own API key) one at a time via SetModelModal, so bulk access is
// scoped the same way: agent admins act org-wide, everyone else only
// touches their own agents.
func BulkSetAgentsModel(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	userId := middleware.GetUserIdFromSessionAsUUID(c)
	// Only agent admins get org-wide access — mirrors the "is_agent_admin"
	// gate ListOpenHandsAgents/AdminAgentsSummary/BulkAssignAgentsOwner
	// already use. Plain org admins do NOT qualify.
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	canManageAllAgents := isAgentAdmin

	body := BulkSetAgentsModelRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	modelValue := strings.TrimSpace(body.Model)
	if modelValue == "" {
		return c.Status(fiber.StatusBadRequest).SendString("model is required")
	}
	apiKeyValue := strings.TrimSpace(body.ApiKey)
	baseURLValue := strings.TrimSpace(body.BaseURL)

	// The same key/model pair is about to be written onto every targeted
	// agent, so validate it once here rather than once per agent below.
	if apiKeyValue != "" {
		if verr := agentruntime.ValidateProviderKey(c.RequestCtx(), model.AgentSettings{
			Model:   modelValue,
			APIKey:  apiKeyValue,
			BaseURL: baseURLValue,
		}); verr != nil {
			return c.Status(fiber.StatusBadRequest).SendString(verr.Error())
		}
	}

	agentIds, err := model.GetAgentIdsFromBulkActionFilter(
		database.DB, orgId, userId, body.AgentIds, body.ExcludedAgentIds, body.SearchTerm, body.SelectAll, canManageAllAgents, body.UserId, body.Status,
	)
	if err != nil {
		return err
	}
	if len(agentIds) == 0 {
		return c.JSON(fiber.Map{"updated": 0})
	}

	// Re-scope by owner here too (not just inside GetAgentIdsFromBulkActionFilter)
	// so an explicit agent_ids list from a non-admin can't reach into another
	// user's agents — mirrors BulkDestroyAgents.
	q := database.DB.
		Table("agent_configs").
		Where("org_id = ?", orgId).
		Where("id IN ?", agentIds)
	if !canManageAllAgents {
		q = q.Where("user_id = ?", userId)
	}

	// jsonb_set only the keys actually provided, nested so each wraps the
	// last — the rest of each agent's settings (sandbox_name, max_iters,
	// etc.) are left untouched. A full settings replace would require
	// loading and re-saving each row, which also risks the AgentConfig
	// validation hooks that .Table() sidesteps.
	updateExpr := "jsonb_set(settings, '{model}', to_jsonb(?::text), true)"
	args := []interface{}{modelValue}
	if apiKeyValue != "" {
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{api_key}', to_jsonb(?::text), true)", updateExpr)
		args = append(args, apiKeyValue)
	}
	if baseURLValue != "" {
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{base_url}', to_jsonb(?::text), true)", updateExpr)
		args = append(args, baseURLValue)
	}

	result := q.Update("settings", gorm.Expr(updateExpr, args...))
	if result.Error != nil {
		return result.Error
	}

	return c.JSON(fiber.Map{"updated": result.RowsAffected})
}

// BulkSetAgentsCreditLimitsRequest mirrors BulkDestroyAgentsRequest's
// ids/excluded_ids/search_term/select_all shape. Daily/Weekly/AbsoluteLimit
// are pointers so "not sent" (nil) can be told apart from "explicitly set to
// 0" — a plain int/omitempty pair can't tell those apart. Each limit's
// *Enabled pointer must travel with it (see the validation in the handler):
// the number is always stored so re-enabling a limit later restores the last
// configured cap, while *Enabled is what actually decides whether it's
// enforced (see AgentCreditLimitSettings). SessionLimit is intentionally
// absent: it isn't checked anywhere in the backend today (see
// SetCreditLimitsModal.vue), so there's nothing meaningful to bulk-set.
type BulkSetAgentsCreditLimitsRequest struct {
	AgentIds         []uuid.UUID `json:"agent_ids"`
	ExcludedAgentIds []uuid.UUID `json:"excluded_agent_ids"`
	SearchTerm       string      `json:"search_term"`
	SelectAll        bool        `json:"select_all"`

	DailyLimit        *int  `json:"daily_limit"`
	DailyLimitEnabled *bool `json:"daily_limit_enabled"`

	WeeklyLimit        *int  `json:"weekly_limit"`
	WeeklyLimitEnabled *bool `json:"weekly_limit_enabled"`

	AbsoluteLimit        *int  `json:"absolute_limit"`
	AbsoluteLimitEnabled *bool `json:"absolute_limit_enabled"`

	// IsCreditLimitLockedByAdmin, like the limits above, is a pointer so
	// "not sent" can be told apart from "explicitly cleared" — but unlike
	// them, only an agent admin may ever set it (see the handler); a
	// non-admin's own bulk edit of their agents' limits can't touch it.
	IsCreditLimitLockedByAdmin *bool `json:"is_credit_limit_locked_by_admin"`

	// UserId/Status mirror the list view's owner/status filters — see
	// BulkDestroyAgentsRequest.
	UserId uuid.UUID `json:"user_id"`
	Status *int      `json:"status"`
}

// BulkSetAgentsCreditLimits handles PUT /api/openhands/agents/bulk-set-credit-limits.
// Like BulkSetAgentsModel (and unlike BulkAssignAgentsOwner), this isn't
// admin-only — an agent's own owner can already edit its credit limits one
// at a time via EditAgentModal/SetCreditLimitsModal, so bulk access is
// scoped the same way: agent admins act org-wide, everyone else only
// touches their own agents.
func BulkSetAgentsCreditLimits(c fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	userId := middleware.GetUserIdFromSessionAsUUID(c)
	// Only agent admins get org-wide access — mirrors the "is_agent_admin"
	// gate ListOpenHandsAgents/AdminAgentsSummary/BulkAssignAgentsOwner
	// already use. Plain org admins do NOT qualify.
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	canManageAllAgents := isAgentAdmin

	body := BulkSetAgentsCreditLimitsRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	if body.DailyLimit == nil && body.WeeklyLimit == nil && body.AbsoluteLimit == nil && body.IsCreditLimitLockedByAdmin == nil {
		return c.Status(fiber.StatusBadRequest).SendString("at least one of daily_limit, weekly_limit, absolute_limit, is_credit_limit_locked_by_admin is required")
	}
	if body.IsCreditLimitLockedByAdmin != nil && !isAgentAdmin {
		return c.Status(fiber.StatusForbidden).SendString("Only agent admins can lock or unlock credit limits")
	}
	limitFields := []struct {
		name    string
		limit   *int
		enabled *bool
	}{
		{"daily_limit", body.DailyLimit, body.DailyLimitEnabled},
		{"weekly_limit", body.WeeklyLimit, body.WeeklyLimitEnabled},
		{"absolute_limit", body.AbsoluteLimit, body.AbsoluteLimitEnabled},
	}
	for _, f := range limitFields {
		if f.limit == nil {
			continue
		}
		if *f.limit < 0 {
			return c.Status(fiber.StatusBadRequest).SendString("credit limits cannot be negative")
		}
		if f.enabled == nil {
			return c.Status(fiber.StatusBadRequest).SendString(f.name + "_enabled is required when " + f.name + " is provided")
		}
	}

	agentIds, err := model.GetAgentIdsFromBulkActionFilter(
		database.DB, orgId, userId, body.AgentIds, body.ExcludedAgentIds, body.SearchTerm, body.SelectAll, canManageAllAgents, body.UserId, body.Status,
	)
	if err != nil {
		return err
	}
	if len(agentIds) == 0 {
		return c.JSON(fiber.Map{"updated": 0})
	}

	// Re-scope by owner here too (not just inside GetAgentIdsFromBulkActionFilter)
	// so an explicit agent_ids list from a non-admin can't reach into another
	// user's agents — mirrors BulkDestroyAgents/BulkSetAgentsModel.
	q := database.DB.
		Table("agent_configs").
		Where("org_id = ?", orgId).
		Where("id IN ?", agentIds)
	if !canManageAllAgents {
		q = q.
			Where("user_id = ?", userId).
			Where("COALESCE((credit_limits->>'is_credit_limit_locked_by_admin')::boolean, false) = false")
	}

	// jsonb_set only the keys actually provided, nested so each wraps the
	// last — session_limit is left untouched either way (see the request
	// comment above).
	updateExpr := "credit_limits"
	args := []interface{}{}
	if body.DailyLimit != nil {
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{daily_limit}', to_jsonb(?::int), true)", updateExpr)
		args = append(args, *body.DailyLimit)
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{daily_limit_enabled}', to_jsonb(?::bool), true)", updateExpr)
		args = append(args, *body.DailyLimitEnabled)
	}
	if body.WeeklyLimit != nil {
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{weekly_limit}', to_jsonb(?::int), true)", updateExpr)
		args = append(args, *body.WeeklyLimit)
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{weekly_limit_enabled}', to_jsonb(?::bool), true)", updateExpr)
		args = append(args, *body.WeeklyLimitEnabled)
	}
	if body.AbsoluteLimit != nil {
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{absolute_limit}', to_jsonb(?::int), true)", updateExpr)
		args = append(args, *body.AbsoluteLimit)
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{absolute_limit_enabled}', to_jsonb(?::bool), true)", updateExpr)
		args = append(args, *body.AbsoluteLimitEnabled)
	}
	if body.IsCreditLimitLockedByAdmin != nil {
		// Already validated above that only an agent admin reaches here —
		// canManageAllAgents is therefore true, so the non-admin
		// locked-agent WHERE filter above never excludes rows this branch
		// needs to touch (including unlocking an already-locked agent).
		updateExpr = fmt.Sprintf("jsonb_set(%s, '{is_credit_limit_locked_by_admin}', to_jsonb(?::bool), true)", updateExpr)
		args = append(args, *body.IsCreditLimitLockedByAdmin)
	}

	result := q.Update("credit_limits", gorm.Expr(updateExpr, args...))
	if result.Error != nil {
		return result.Error
	}

	return c.JSON(fiber.Map{"updated": result.RowsAffected})
}

// OpenHandsAgentUsageMetrics is the response shape for GetOpenHandsAgentUsageMetrics.
type OpenHandsAgentUsageMetrics struct {
	AgentDailyCreditsSpent           int64   `json:"agent_daily_credits_spent"`
	AgentDailyCreditsLimit           int64   `json:"agent_daily_credits_limit"`
	AgentDailyCreditsUsedPercentage  float64 `json:"agent_daily_credits_used_percentage"`
	AgentWeeklyCreditsSpent          int64   `json:"agent_weekly_credits_spent"`
	AgentWeeklyCreditsLimit          int64   `json:"agent_weekly_credits_limit"`
	AgentWeeklyCreditsUsedPercentage float64 `json:"agent_weekly_credits_used_percentage"`

	AgentCreditsByFeatureDaily    []model.AgentFeatureCredit `json:"agent_credits_by_feature_daily"`
	AgentCreditsByFeatureWeekly   []model.AgentFeatureCredit `json:"agent_credits_by_feature_weekly"`
	AgentCreditsByFeatureAbsolute []model.AgentFeatureCredit `json:"agent_credits_by_feature_absolute"`
}

// GetOpenHandsAgentUsageMetrics reports this agent's daily and weekly credit
// spend against its configured limits. A weekly limit of 0 means the org
// never set one (unlimited), so its percentage is reported as 0 rather than
// dividing by zero. Daily always has an effective limit — the config default
// applies when unset — so its percentage always reflects real usage.
func GetOpenHandsAgentUsageMetrics(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}

	rollup, err := cfg.CreditsSpentBreakdown(database.DB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load usage metrics")
	}
	dailySpent, weeklySpent := rollup.Daily, rollup.Weekly

	dailyLimit := int64(cfg.CreditLimits.DailyLimit)
	if !cfg.CreditLimits.DailyLimitEnabled || dailyLimit == 0 {
		dailyLimit = model.DefaultAgentDailyCreditLimit
	}
	var weeklyLimit int64
	if cfg.CreditLimits.WeeklyLimitEnabled {
		weeklyLimit = int64(cfg.CreditLimits.WeeklyLimit)
	}

	var dailyPct, weeklyPct float64
	if dailyLimit > 0 {
		dailyPct = float64(dailySpent) / float64(dailyLimit)
	}
	if weeklyLimit > 0 {
		weeklyPct = float64(weeklySpent) / float64(weeklyLimit)
	}

	return c.JSON(OpenHandsAgentUsageMetrics{
		AgentDailyCreditsSpent:           dailySpent,
		AgentDailyCreditsLimit:           dailyLimit,
		AgentDailyCreditsUsedPercentage:  dailyPct,
		AgentWeeklyCreditsSpent:          weeklySpent,
		AgentWeeklyCreditsLimit:          weeklyLimit,
		AgentWeeklyCreditsUsedPercentage: weeklyPct,

		AgentCreditsByFeatureDaily:    rollup.ByFeatureDaily,
		AgentCreditsByFeatureWeekly:   rollup.ByFeatureWeekly,
		AgentCreditsByFeatureAbsolute: rollup.ByFeatureAbsolute,
	})
}

// --- Skills (plugins) ---

// maxSkillUploadBytes caps the size of an uploaded skill file.
const maxSkillUploadBytes = 50 * 1024 * 1024

// ListOpenHandsAgentSkills returns the merged plugin catalog for an agent:
// every system plugin (with the agent's saved enabled state overlaid) plus any
// user-uploaded plugins.
func ListOpenHandsAgentSkills(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return c.JSON(agentruntime.MergedSkills(cfg))
}

// setEnabledRequest is the body of each toggle in the Customize tab.
type setEnabledRequest struct {
	IsEnabled bool `json:"is_enabled"`
}

// ListOpenHandsAgentSubagents returns every registered opencode subagent with
// the saved choice of this agent applied over the registry default.
func ListOpenHandsAgentSubagents(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return c.JSON(agentruntime.MergedSubagents(cfg))
}

// SetOpenHandsAgentSubagentEnabled turns one subagent on or off for an agent.
// A subagent is configuration rather than an installed file, so this handler
// needs no sandbox: prepareSandboxEnv rewrites opencode.json and AGENTS.md
// before every message, and the choice applies to the next message even while
// the agent is stopped.
func SetOpenHandsAgentSubagentEnabled(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := setEnabledRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if !agentruntime.SetSubagentEnabled(cfg, c.Params("name"), req.IsEnabled) {
		return c.Status(fiber.StatusNotFound).SendString("Unknown sub-agent")
	}
	if err := database.DB.Save(cfg).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to save sub-agent state")
	}
	return c.JSON(agentruntime.MergedSubagents(cfg))
}

// SetOpenHandsAgentSkillEnabled toggles a plugin on or off for an agent: it
// installs or removes the plugin in the running sandbox and records the choice
// on the agent. The sandbox is reconciled first; the new state is only
// persisted if that succeeds. Returns 409 if the agent is not running.
func SetOpenHandsAgentSkillEnabled(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := setEnabledRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if cfg.Settings.SandboxName == "" {
		return c.Status(fiber.StatusConflict).SendString("Agent is not running")
	}
	plugin, ok := agentruntime.ResolvePlugin(cfg, c.Params("slug"))
	if !ok {
		return c.Status(fiber.StatusNotFound).SendString("Unknown skill")
	}

	if req.IsEnabled {
		if err := agentruntime.InstallPlugin(c.RequestCtx(), cfg.ID, plugin); err != nil {
			log.Printf("openhands SetSkillEnabled: install agent=%s slug=%q failed: %v", cfg.ID, plugin.Slug, err)
			return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
		}
	} else {
		if err := agentruntime.RemovePlugin(c.RequestCtx(), cfg.ID, plugin.Slug); err != nil {
			log.Printf("openhands SetSkillEnabled: remove agent=%s slug=%q failed: %v", cfg.ID, plugin.Slug, err)
			return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
		}
	}

	plugin.IsEnabled = req.IsEnabled
	upsertAgentSkill(cfg, plugin)
	if err := database.DB.Save(cfg).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to save skill state")
	}
	return c.JSON(agentruntime.MergedSkills(cfg))
}

// UploadOpenHandsAgentSkill accepts a plugin zip or a standalone Markdown/text
// file (multipart field "file"). Standalone files are packaged as SKILL.md so
// storage and installation remain zip-only. Returns 409 if the agent is not
// running.
func UploadOpenHandsAgentSkill(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	if cfg.Settings.SandboxName == "" {
		return c.Status(fiber.StatusConflict).SendString("Agent is not running")
	}

	fileHeader, ferr := c.FormFile("file")
	if ferr != nil {
		return c.Status(fiber.StatusBadRequest).SendString("No skill file provided")
	}
	if fileHeader.Size > maxSkillUploadBytes {
		return c.Status(fiber.StatusRequestEntityTooLarge).SendString("Skill file too large (max 50 MiB)")
	}
	f, oerr := fileHeader.Open()
	if oerr != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to open upload")
	}
	defer f.Close()
	raw, rerr := io.ReadAll(io.LimitReader(f, maxSkillUploadBytes+1))
	if rerr != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to read upload")
	}
	if len(raw) > maxSkillUploadBytes {
		return c.Status(fiber.StatusRequestEntityTooLarge).SendString("Skill file too large (max 50 MiB)")
	}

	archive, name, description, perr := prepareSkillArchive(fileHeader.Filename, raw)
	if perr != nil {
		return c.Status(fiber.StatusBadRequest).SendString(perr.Error())
	}
	if name == "" {
		name = strings.TrimSuffix(path.Base(fileHeader.Filename), path.Ext(fileHeader.Filename))
	}
	if name == "" {
		name = "Untitled skill"
	}

	slug := uuid.NewString()
	key := "user-skills/" + slug + ".zip"
	if _, putErr := s3.PutObject(c.RequestCtx(), key, bytes.NewReader(archive)); putErr != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to store skill")
	}

	skill := model.AgentSkill{
		Slug:        slug,
		Name:        name,
		Description: description,
		Publisher:   "You",
		SourceUrl:   key,
		IsEnabled:   true,
	}

	if err := agentruntime.InstallPlugin(c.RequestCtx(), cfg.ID, skill); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}

	cfg.Settings.Skills = append(cfg.Settings.Skills, skill)
	if err := database.DB.Save(cfg).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to save skill")
	}
	return c.JSON(agentruntime.MergedSkills(cfg))
}

// prepareSkillArchive validates an upload and returns the zip bytes consumed by
// InstallPlugin. Zip and .skill uploads pass through; plain files become a
// single-file archive whose SKILL.md content is exactly the uploaded text.
func prepareSkillArchive(filename string, raw []byte) (archive []byte, name, description string, err error) {
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".zip", ".skill":
		name, description, err = parseSkillMetadata(raw)
		return raw, name, description, err
	case ".md", ".txt":
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil, "", "", fmt.Errorf("skill file is empty")
		}
		if !utf8.Valid(raw) {
			return nil, "", "", fmt.Errorf("skill file must contain valid UTF-8 text")
		}

		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		entry, createErr := zw.Create("SKILL.md")
		if createErr != nil {
			return nil, "", "", fmt.Errorf("create skill archive: %w", createErr)
		}
		if _, writeErr := entry.Write(raw); writeErr != nil {
			return nil, "", "", fmt.Errorf("create skill archive: %w", writeErr)
		}
		if closeErr := zw.Close(); closeErr != nil {
			return nil, "", "", fmt.Errorf("create skill archive: %w", closeErr)
		}

		name = strings.TrimSuffix(path.Base(filename), path.Ext(filename))
		return buf.Bytes(), name, "", nil
	default:
		return nil, "", "", fmt.Errorf("unsupported skill file type; use .zip, .skill, .md, or .txt")
	}
}

// upsertAgentSkill replaces the stored skill with the same slug, or appends it.
func upsertAgentSkill(cfg *model.AgentConfig, skill model.AgentSkill) {
	for i := range cfg.Settings.Skills {
		if cfg.Settings.Skills[i].Slug == skill.Slug {
			cfg.Settings.Skills[i] = skill
			return
		}
	}
	cfg.Settings.Skills = append(cfg.Settings.Skills, skill)
}

// parseSkillMetadata reads the first SKILL.md found in the zip and extracts the
// name and description from its YAML frontmatter (the block delimited by lines
// containing only "---"). A missing SKILL.md or frontmatter is not an error; it
// yields empty strings so the caller can fall back to the filename.
func parseSkillMetadata(raw []byte) (name, description string, err error) {
	zr, zerr := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if zerr != nil {
		return "", "", fmt.Errorf("invalid zip file")
	}
	var md []byte
	for _, zf := range zr.File {
		if path.Base(zf.Name) != "SKILL.md" {
			continue
		}
		rc, oerr := zf.Open()
		if oerr != nil {
			return "", "", fmt.Errorf("read SKILL.md: %w", oerr)
		}
		md, err = io.ReadAll(io.LimitReader(rc, 1*1024*1024))
		rc.Close()
		if err != nil {
			return "", "", fmt.Errorf("read SKILL.md: %w", err)
		}
		break
	}
	if md == nil {
		return "", "", nil
	}
	name, description = parseFrontmatter(md)
	return name, description, nil
}

// parseFrontmatter pulls name/description out of a leading YAML frontmatter
// block. It is intentionally minimal (single-line scalar values) rather than a
// full YAML parse — skill frontmatter is flat.
func parseFrontmatter(md []byte) (name, description string) {
	lines := strings.Split(string(md), "\n")
	start := -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if t == "---" {
			start = i
		}
		break
	}
	if start == -1 {
		return "", ""
	}
	for i := start + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" {
			break
		}
		if v, ok := frontmatterValue(t, "name"); ok {
			name = v
		} else if v, ok := frontmatterValue(t, "description"); ok {
			description = v
		}
	}
	return name, description
}

func frontmatterValue(line, key string) (string, bool) {
	prefix := key + ":"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), `"'`), true
}

// --- File download ---

// blockedPathPrefixes are virtual filesystems and directories whose contents
// would either be huge pseudo-files (DoS risk) or contain credential material.
// A request whose `path` equals one of these or starts with the prefix + "/"
// is rejected with 403.
var blockedPathPrefixes = []string{"/proc", "/sys", "/dev", "/run", "/boot"}

// blockedPathExact rejects specific paths even though their parent directories
// may otherwise be downloadable.
// /home/workspace/.env holds the agent secrets (see agentruntime.SyncSecretsFile).
var blockedPathExact = []string{"/etc/shadow", "/etc/sudoers", "/home/workspace/.env"}

// DownloadOpenHandsFile streams a single file out of the agent's running
// container. The path must be absolute, canonical (no `..` or `//`), and not
// match the blocklist; symlinks and directories are refused by the
// openhands package.
func DownloadOpenHandsFile(c fiber.Ctx) error {
	// The file lives in the agent's sandbox; the :id is a thread that we
	// resolve to its owning agent.
	_, cfg, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}
	if cfg.Status != model.OH_AGENT_STATUS_RUNNING {
		return c.Status(fiber.StatusConflict).SendString("Agent container is not running")
	}

	raw := c.Query("path")
	if raw == "" {
		return c.Status(fiber.StatusBadRequest).SendString("path query parameter is required")
	}
	if !strings.HasPrefix(raw, "/") {
		return c.Status(fiber.StatusBadRequest).SendString("path must be absolute")
	}
	if path.Clean(raw) != raw {
		return c.Status(fiber.StatusBadRequest).SendString("path must be canonical (no .., //, or trailing /)")
	}
	for _, p := range blockedPathPrefixes {
		if raw == p || strings.HasPrefix(raw, p+"/") {
			return c.Status(fiber.StatusForbidden).SendString("path not allowed")
		}
	}
	for _, p := range blockedPathExact {
		if raw == p {
			return c.Status(fiber.StatusForbidden).SendString("path not allowed")
		}
	}

	rc, basename, size, err := agentruntime.DownloadFile(c.RequestCtx(), cfg.ID, raw)
	if err != nil {
		switch {
		case errors.Is(err, agentruntime.ErrSessionNotRunning):
			return c.Status(fiber.StatusConflict).SendString("Agent container is not running")
		case errors.Is(err, agentruntime.ErrFileNotFound):
			return c.Status(fiber.StatusNotFound).SendString("File not found")
		case errors.Is(err, agentruntime.ErrIsDirectory):
			return c.Status(fiber.StatusUnsupportedMediaType).SendString("Directory download not supported")
		case errors.Is(err, agentruntime.ErrIsSymlink):
			return c.Status(fiber.StatusUnsupportedMediaType).SendString("Symlinks not allowed")
		case errors.Is(err, agentruntime.ErrFileTooLarge):
			return c.Status(fiber.StatusRequestEntityTooLarge).SendString("File too large (max 100 MiB)")
		default:
			return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
		}
	}

	c.Set(fiber.HeaderContentType, "application/octet-stream")
	c.Set(fiber.HeaderContentDisposition, contentDispositionAttachment(basename))
	return c.SendStream(rc, int(size))
}

// contentDispositionAttachment renders an RFC 6266 / RFC 5987-compliant
// Content-Disposition header for the given basename. It emits both a
// quoted ASCII fallback (for old clients that don't grok filename*) and a
// percent-encoded UTF-8 form that all modern browsers prefer.
func contentDispositionAttachment(basename string) string {
	asciiFallback := strings.Map(func(r rune) rune {
		if r > 127 || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, basename)
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s",
		asciiFallback, url.PathEscape(basename))
}

// --- Messages ---

// uploadDir is the folder inside the sandbox where we save files the user
// drags/drops into the chat box.
const uploadDir = "/home/workspace/uploads"

type submitOpenHandsMessageRequest struct {
	Content string `json:"content" form:"content"`
	// ThreadId is optional. When empty, a new thread is created for the
	// agent. When set, it must belong to the agent in the path.
	ThreadId string `json:"thread_id" form:"thread_id"`
}

var errOpenHandsRunActive = errors.New("thread already has an active run")

// threadTitleFromContent derives a short thread Title from the first user
// message, trimming to a single line and capping the length.
func threadTitleFromContent(content string) string {
	title := strings.TrimSpace(content)
	if i := strings.IndexByte(title, '\n'); i >= 0 {
		title = strings.TrimSpace(title[:i])
	}
	const maxLen = 60
	if len(title) > maxLen {
		title = strings.TrimSpace(title[:maxLen])
	}
	return title
}

// SubmitOpenHandsMessage sends a message to the agent's chat: it saves the
// message, publishes it over SSE, then kicks off the agent run in the
// background and returns right away (it doesn't wait for a reply).
func SubmitOpenHandsMessage(c fiber.Ctx) error {
	// Needs a running sandbox — nowhere to send the message otherwise.
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	if cfg.Status != model.OH_AGENT_STATUS_RUNNING {
		return c.Status(fiber.StatusConflict).SendString("Agent container is not running")
	}

	// Read the message text (and thread id, if any). No blank messages.
	req := submitOpenHandsMessageRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return c.Status(fiber.StatusBadRequest).SendString("content is required")
	}

	// Use the named thread if one was given, otherwise start a new one
	// titled after this message.
	var thread model.AgentConvoThread
	if tid := strings.TrimSpace(req.ThreadId); tid != "" {
		threadID, perr := uuid.Parse(tid)
		if perr != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
		}
		if err := database.DB.Where("id = ? AND agent_config_id = ?", threadID, cfg.ID).First(&thread).Error; err != nil {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		if thread.Title == "" {
			thread.Title = threadTitleFromContent(content)
			database.DB.Model(&thread).Update("title", thread.Title)
		}
	} else {
		thread = model.AgentConvoThread{
			AgentConfigId: cfg.ID,
			Title:         threadTitleFromContent(content),
		}
		if err := database.DB.Create(&thread).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to create thread")
		}
	}

	// Save the message as RUNNING; RunAgentMessage flips it to
	// COMPLETED/ERRORED once the agent's turn ends.
	now := time.Now()
	msg := model.AgentMessageLog{
		OrgId:              cfg.OrgId,
		UserId:             cfg.UserId,
		AgentConfigId:      cfg.ID,
		AgentConvoThreadId: thread.ID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            content,
		Status:             model.OH_MSG_STATUS_RUNNING,
		RunnerUsed:         "opencode",
	}
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", thread.ID.String()).Error; err != nil {
			return err
		}
		var active int64
		if err := tx.Model(&model.AgentMessageLog{}).
			Where("agent_convo_thread_id = ? AND kind = ? AND status = ?",
				thread.ID, model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING).
			Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return errOpenHandsRunActive
		}
		return tx.Create(&msg).Error
	})
	if errors.Is(err, errOpenHandsRunActive) {
		return c.Status(fiber.StatusConflict).SendString("Wait for the current run to finish or stop it first")
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to submit message")
	}
	// Bump the thread so it sorts to the top of the sidebar's list.
	database.DB.Model(&thread).Update("updated_at", now)

	// Publish right away so the sender sees their own message appear
	// without waiting on a poll.
	agentruntime.PublishEvent(c.RequestCtx(), thread.ID, msg.ID)

	// prompt is the actual text sent to the agent — content plus one line
	// per attached file, so the agent knows a file exists and where it is.
	// msg.Content (already saved) stays just what the user typed.
	prompt := content
	for _, line := range uploadAttachments(c, cfg, thread.ID, msg.ID) {
		prompt += "\n" + line
	}

	// Run the agent in the background so the request can return right
	// away. Uses context.Background() since Fiber recycles the request's
	// own context as soon as this handler returns.
	go func(agentID, threadID, msgID uuid.UUID, prompt string) {
		if rerr := agentruntime.RunAgentMessage(context.Background(), database.DB, agentID, threadID, msgID, prompt); rerr != nil {
			log.Printf("openhands run %s: %v", agentID, rerr)
		}
	}(cfg.ID, thread.ID, msg.ID, prompt)

	return c.JSON(msg)
}

// uploadAttachments handles every file the user dragged into the chat box
// (sent as multipart "files" fields alongside content/thread_id — see
// OpenHandsAgentPage.vue's handleSubmit). For each one it:
//  1. reads the file's bytes out of the request,
//  2. writes them into the sandbox via agentruntime.UploadFile,
//  3. saves a file_upload row so the UI can show a download chip, and
//  4. publishes that row on the SSE bus so it shows up live.
//
// A file that fails at any step still gets a row (with payload.is_missing
// = true) so the user can see it didn't make it, instead of silently
// vanishing. One bad file never stops the rest from being processed.
//
// Returns one human-readable line per file, meant to be appended to the
// prompt sent to opencode so the agent knows the file exists and where to
// find it (or that it failed to upload).
func uploadAttachments(
	c fiber.Ctx,
	cfg *model.AgentConfig,
	threadID uuid.UUID,
	parentMsgID uuid.UUID,
) []string {
	form, ferr := c.MultipartForm()
	if ferr != nil {
		// Not a multipart request at all — i.e. a normal text-only message.
		return nil
	}

	var lines []string
	for _, fh := range form.File["files"] {
		payload := model.FileUploadPayload{FileName: fh.Filename, FileSize: fh.Size}
		contentLine := fmt.Sprintf("User uploaded a file: %s", fh.Filename)

		body, rerr := readMultipartFile(fh)
		if rerr != nil {
			log.Printf("openhands submit %s: read attachment %q: %v", cfg.ID, fh.Filename, rerr)
			payload.IsMissing = true
			contentLine = fmt.Sprintf("User tried to upload a file (%s) but it could not be read", fh.Filename)
		} else {
			// path.Base strips any directory info from the filename the
			// browser sent us — we never trust a client-supplied path, only
			// the bare filename, and always write inside uploadDir.
			dstPath := path.Join(uploadDir, path.Base(fh.Filename))
			if uerr := agentruntime.UploadFile(c.RequestCtx(), cfg.ID, dstPath, body); uerr != nil {
				log.Printf("openhands submit %s: upload attachment %q to %s: %v", cfg.ID, fh.Filename, dstPath, uerr)
				payload.IsMissing = true
				contentLine = fmt.Sprintf("User tried to upload a file (%s) but it failed to save", fh.Filename)
			} else {
				payload.Path = dstPath
				contentLine = fmt.Sprintf("User uploaded a file: %s (saved to %s)", fh.Filename, dstPath)
			}
		}

		payloadJSON, jerr := json.Marshal(payload)
		if jerr != nil {
			log.Printf("openhands submit %s: marshal attachment payload %q: %v", cfg.ID, fh.Filename, jerr)
			continue
		}

		row := model.AgentMessageLog{
			OrgId:               cfg.OrgId,
			UserId:              cfg.UserId,
			AgentConfigId:       cfg.ID,
			AgentConvoThreadId:  threadID,
			ParentUserMessageID: &parentMsgID,
			Role:                model.OH_MSG_ROLE_USER,
			Kind:                model.OH_MSG_KIND_FILE_UPLOAD,
			Content:             contentLine,
			Status:              model.OH_MSG_STATUS_COMPLETED,
			Payload:             datatypes.JSON(payloadJSON),
		}
		if cerr := database.DB.Create(&row).Error; cerr != nil {
			log.Printf("openhands submit %s: save file_upload row for %q: %v", cfg.ID, fh.Filename, cerr)
			continue
		}
		agentruntime.PublishEvent(c.RequestCtx(), threadID, row.ID)

		lines = append(lines, contentLine)
	}
	return lines
}

// readMultipartFile is a small helper so uploadAttachments doesn't repeat
// the open-then-read-then-close dance for every file.
func readMultipartFile(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// StopOpenHandsRun kills the selected thread's active process. A 409 means the
// run has not started its process yet or there is no longer anything to stop.
func StopOpenHandsRun(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}

	switch serr := agentruntime.StopRun(c.RequestCtx(), database.DB, thread.ID); {
	case errors.Is(serr, agentruntime.ErrNoActiveRun):
		return c.Status(fiber.StatusConflict).SendString("Nothing to stop yet. Try again.")
	case errors.Is(serr, agentruntime.ErrSessionNotRunning):
		return c.Status(fiber.StatusConflict).SendString("Agent container is not running")
	case serr != nil:
		log.Printf("openhands stop: thread %s: %v", thread.ID, serr)
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to stop the agent")
	}

	return c.JSON(fiber.Map{"status": "stopped", "thread_id": thread.ID})
}

// ClearOpenHandsMessages hard-deletes every message log row for the agent.
// Scoped to the caller's org and user.
func ClearOpenHandsMessages(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}
	if err := database.DB.
		Where("agent_convo_thread_id = ?", thread.ID).
		Delete(&model.AgentMessageLog{}).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to clear messages")
	}
	return c.JSON(fiber.Map{"status": "cleared", "thread_id": thread.ID})
}

// ListOpenHandsMessages returns the agent's message log, optionally
// filtering to messages created after ?since=<RFC3339Nano> or after a row
// id supplied via the Last-Event-ID header (SSE reconnect path). Ordered
// oldest first; capped at 500 rows per response.
//
// Cursor precedence: Last-Event-ID header > ?since= query param. The SSE
// EventSource API automatically resends Last-Event-ID on reconnect, so
// the client doesn't need to track a separate cursor for replay vs. live.
func ListOpenHandsMessages(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}

	q := database.DB.Where("agent_convo_thread_id = ?", thread.ID)

	if lastEventID := c.Get("Last-Event-ID"); lastEventID != "" {
		if t, ok := parseLastEventID(lastEventID); ok {
			q = q.Where("created_at > ?", t)
		}
	} else if since := c.Query("since"); since != "" {
		if t, perr := time.Parse(time.RFC3339Nano, since); perr == nil {
			q = q.Where("created_at > ?", t)
		}
	}

	var msgs []model.AgentMessageLog
	if err := q.Order("created_at ASC").Limit(500).Find(&msgs).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list messages")
	}
	return c.JSON(msgs)
}

const (
	messageHistoryDefaultTurns = 20
	messageHistoryMaxTurns     = 50
)

// ListOpenHandsMessageHistory returns one page of the thread's history,
// newest turns first: ?turns=N prompts (default 20, max 50) older than
// ?before=<prompt id>, with each prompt's child rows. The client loads the
// newest page on open and walks backwards as the user scrolls up; live rows
// keep arriving through the stream and the ?since= poll.
func ListOpenHandsMessageHistory(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}

	turns := fiber.Query[int](c, "turns", messageHistoryDefaultTurns)
	if turns < 1 {
		turns = 1
	} else if turns > messageHistoryMaxTurns {
		turns = messageHistoryMaxTurns
	}

	var before *uuid.UUID
	if raw := c.Query("before"); raw != "" {
		id, perr := uuid.Parse(raw)
		if perr != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Invalid before cursor")
		}
		before = &id
	}

	msgs, hasMore, err := model.ListAgentMessageTurnPage(database.DB, thread.ID, before, turns)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusBadRequest).SendString("Invalid before cursor")
		}
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list messages")
	}
	if msgs == nil {
		msgs = []model.AgentMessageLog{}
	}
	return c.JSON(fiber.Map{"messages": msgs, "has_more": hasMore})
}

// parseLastEventID parses an SSE Last-Event-ID value emitted by
// StreamOpenHandsMessages. Format: "<unixNano>:<row-uuid>". Returns the
// timestamp and ok=true on success.
func parseLastEventID(s string) (time.Time, bool) {
	parts := strings.SplitN(s, ":", 2)
	if len(parts) < 1 {
		return time.Time{}, false
	}
	nanos, perr := strconv.ParseInt(parts[0], 10, 64)
	if perr != nil {
		return time.Time{}, false
	}
	return time.Unix(0, nanos), true
}

// StreamOpenHandsMessages opens a Server-Sent Events stream of new
// message-log rows for an agent. The client (browser EventSource) sees a
// "data: <row json>\n\n" frame per new row. Each event carries an "id:"
// line so EventSource auto-resumes via Last-Event-ID on reconnect.
//
// On connect, the handler first drains any rows the client hasn't seen
// (Last-Event-ID header or ?since=, both consulted) and emits them as
// catch-up events. Then it subscribes to the agent's Redis events channel
// and forwards live rows until the connection closes.
//
// Auth is the standard cookie-session middleware (same as the rest of
// the openhands handlers).
func StreamOpenHandsMessages(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}

	// Capture replay cursor and ids/contexts before the streamer goroutine
	// starts — Fiber recycles c after this handler returns.
	var cursorTime time.Time
	var hasCursor bool
	if lastEventID := c.Get("Last-Event-ID"); lastEventID != "" {
		if t, ok := parseLastEventID(lastEventID); ok {
			cursorTime, hasCursor = t, true
		}
	} else if since := c.Query("since"); since != "" {
		if t, perr := time.Parse(time.RFC3339Nano, since); perr == nil {
			cursorTime, hasCursor = t, true
		}
	}
	threadID := thread.ID

	c.Set(fiber.HeaderContentType, "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no") // nginx: disable proxy buffering

	c.RequestCtx().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		writeEvent := func(row *model.AgentMessageLog) bool {
			payload, jerr := json.Marshal(row)
			if jerr != nil {
				return true
			}
			eventID := fmt.Sprintf("%d:%s", row.CreatedAt.UnixNano(), row.ID)
			if _, werr := fmt.Fprintf(w, "id: %s\ndata: %s\n\n", eventID, payload); werr != nil {
				return false
			}
			if ferr := w.Flush(); ferr != nil {
				return false
			}
			return true
		}

		// 1) Replay missed rows. We pull in batches of 500 until we
		// exhaust the catch-up backlog or hit a 5000-row hard cap (a
		// safety on truly long reconnects — beyond that, clients should
		// re-fetch the message list).
		const replayPageSize = 500
		const replayHardCap = 5000
		replayed := 0
		for replayed < replayHardCap {
			q := database.DB.Where("agent_convo_thread_id = ?", threadID)
			if hasCursor {
				q = q.Where("created_at > ?", cursorTime)
			}
			var batch []model.AgentMessageLog
			if err := q.Order("created_at ASC").Limit(replayPageSize).Find(&batch).Error; err != nil {
				logf("openhands sse: replay query: %v", err)
				return
			}
			if len(batch) == 0 {
				break
			}
			for i := range batch {
				if !writeEvent(&batch[i]) {
					return
				}
			}
			cursorTime = batch[len(batch)-1].CreatedAt
			hasCursor = true
			replayed += len(batch)
			if len(batch) < replayPageSize {
				break
			}
		}

		// 2) Live subscription. Each event payload is a row id; we look
		// it up and stream the full row. New rows after the live cursor
		// are also picked up via a periodic catch-up tick — defends
		// against publish failures or events that arrived during the
		// brief window between replay and subscribe.
		sub, serr := agentruntime.SubscribeEvents(ctx, threadID)
		if serr != nil {
			logf("openhands sse: subscribe: %v", serr)
			return
		}
		defer sub.Close()

		// Heartbeat to keep intermediate proxies happy (some idle out
		// after 30s without traffic). One comment frame every 25s.
		hb := time.NewTicker(25 * time.Second)
		defer hb.Stop()

		// Periodic catch-up against the DB in case a published id never
		// arrives (Redis bounce, missed message). 2s is well under the
		// old polling cadence and adds negligible load.
		catchup := time.NewTicker(2 * time.Second)
		defer catchup.Stop()

		emitByID := func(id uuid.UUID) bool {
			var row model.AgentMessageLog
			if err := database.DB.Where("id = ? AND agent_convo_thread_id = ?", id, threadID).First(&row).Error; err != nil {
				logf("openhands sse: lookup %s: %v", id, err)
				return true // not fatal — skip the event
			}
			if hasCursor && !row.CreatedAt.After(cursorTime) {
				return true // already seen via catch-up
			}
			if !writeEvent(&row) {
				return false
			}
			cursorTime = row.CreatedAt
			hasCursor = true
			return true
		}

		msgCh := make(chan string, 16)
		go func() {
			for {
				m, err := sub.ReceiveMessage(ctx)
				if err != nil {
					close(msgCh)
					return
				}
				select {
				case msgCh <- m.Payload:
				case <-ctx.Done():
					return
				}
			}
		}()

		for {
			select {
			case payload, ok := <-msgCh:
				if !ok {
					return
				}
				if agentruntime.IsDeltaPayload(payload) {
					// Streamed assistant text. It has no id line, so it does not
					// move the client's Last-Event-ID: a delta is never replayed,
					// and the row that follows carries the whole text.
					if _, werr := fmt.Fprintf(w, "event: delta\ndata: %s\n\n", payload); werr != nil {
						return
					}
					if ferr := w.Flush(); ferr != nil {
						return
					}
					continue
				}
				id, perr := uuid.Parse(payload)
				if perr != nil {
					continue
				}
				if !emitByID(id) {
					return
				}
			case <-hb.C:
				if _, werr := w.WriteString(": hb\n\n"); werr != nil {
					return
				}
				if ferr := w.Flush(); ferr != nil {
					return
				}
			case <-catchup.C:
				q := database.DB.Where("agent_convo_thread_id = ?", threadID)
				if hasCursor {
					q = q.Where("created_at > ?", cursorTime)
				}
				var batch []model.AgentMessageLog
				if err := q.Order("created_at ASC").Limit(100).Find(&batch).Error; err != nil {
					continue
				}
				for i := range batch {
					if !writeEvent(&batch[i]) {
						return
					}
					cursorTime = batch[i].CreatedAt
					hasCursor = true
				}
			}
		}
	}))
	return nil
}

// logf gates a debug log on RUN_ENV == "DEV" to keep the SSE handler
// quiet in production. Mirrors pkg/agentruntime.logf.
func logf(format string, args ...any) {
	if os.Getenv("RUN_ENV") == "DEV" {
		log.Printf(format, args...)
	}
}

// --- Threads ---

// ListOpenHandsThreads returns the agent's conversation threads, newest
// activity first. Scoped to the caller's org via loadOwnedAgent.
func ListOpenHandsThreads(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	var threads []model.AgentConvoThread
	if err := database.DB.
		Where("agent_config_id = ?", cfg.ID).
		Order("updated_at DESC").
		Find(&threads).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list threads")
	}
	return c.JSON(threads)
}

// CreateOpenHandsThread creates an empty conversation thread for the agent.
// The Title is left blank until the first message is posted.
func CreateOpenHandsThread(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID}
	if err := database.DB.Create(&thread).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create thread")
	}
	return c.JSON(thread)
}

// DeleteOpenHandsThread removes a thread and all of its messages.
func DeleteOpenHandsThread(c fiber.Ctx) error {
	thread, _, err := loadOwnedThread(c)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Thread not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString("Invalid thread ID")
	}
	if err := database.DB.
		Where("agent_convo_thread_id = ?", thread.ID).
		Delete(&model.AgentMessageLog{}).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to delete thread messages")
	}
	if err := database.DB.Delete(thread).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to delete thread")
	}
	return c.JSON(fiber.Map{"status": "deleted", "thread_id": thread.ID})
}

// --- helpers ---

// redactAgent returns a value-copy of cfg with the BYOK provider key blanked
// out so the raw secret never reaches a JSON response. HasApiKey is set from
// the key's presence before it's blanked, so callers (e.g. SetModelModal.vue)
// can still tell a BYOK agent from one on the Tiga proxy without the key
// itself round-tripping. Callers should pass the redacted copy to c.JSON;
// the original cfg is unchanged.
func redactAgent(cfg model.AgentConfig) model.AgentConfig {
	cfg.HasApiKey = cfg.Settings.APIKey != ""
	cfg.Settings.APIKey = ""
	// Secret values are encrypted, but no response includes them at all.
	// GET /secrets returns the names without values.
	cfg.Settings.Secrets = nil
	return cfg
}

// loadOwnedAgent returns the agent by :id param scoped to the caller's org,
// or a 400/404 Fiber error. Handlers should return the error directly.
// Non-admins are further restricted to agents they own; agent admins may
// load any agent in the org (mirrors the "is_agent_admin" gate
// ListOpenHandsAgents/AdminAgentsSummary/BulkAssignAgentsOwner already use).
// A blocked non-admin gets a 404 (no info leak).
func loadOwnedAgent(c fiber.Ctx) (*model.AgentConfig, error) {
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Invalid agent ID")
	}
	q := database.DB.Where("id = ? AND org_id = ?", id, orgId)
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		q = q.Where("user_id = ?", middleware.GetUserIdFromSessionAsUUID(c))
	}
	cfg := &model.AgentConfig{}
	if err := q.First(cfg).Error; err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "Agent not found")
	}
	return cfg, nil
}

func loadAgentAdminOnly(c fiber.Ctx) (*model.AgentConfig, error) {
	if isAgentAdmin, _ := c.Locals("is_agent_admin").(bool); !isAgentAdmin {
		return nil, fiber.NewError(fiber.StatusNotFound, "Agent not found")
	}
	return loadOwnedAgent(c)
}

// loadOwnedThread resolves the :id param as a thread id and loads the thread
// and its owning agent scoped to the caller's org. Non-admins are further
// restricted to threads whose agent they own; agent admins may access any
// thread in the org.
//
// It returns the raw error: a uuid parse error for a malformed id, or
// gorm.ErrRecordNotFound when the thread (or its agent within this org, owned
// by the caller when not an admin) does not exist. Handlers translate these
// into HTTP responses.
func loadOwnedThread(c fiber.Ctx) (*model.AgentConvoThread, *model.AgentConfig, error) {
	db := database.DB

	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, nil, err
	}

	thread := &model.AgentConvoThread{}
	if err := db.Where("id = ?", id).First(thread).Error; err != nil {
		return nil, nil, err
	}

	q := db.Where("id = ? AND org_id = ?", thread.AgentConfigId, orgId)
	if isAgentAdmin, _ := c.Locals("is_agent_admin").(bool); !isAgentAdmin {
		q = q.Where("user_id = ?", middleware.GetUserIdFromSessionAsUUID(c))
	}

	cfg := &model.AgentConfig{}
	if err := q.First(cfg).Error; err != nil {
		return nil, nil, err
	}

	return thread, cfg, nil
}

// RunOpencodeUpdate queues an opencode update across every agent sandbox.
func RunOpencodeUpdate(c fiber.Ctx) error {
	if _, err := agentruntime.PushOpencodeUpdateJob(); err != nil {
		return c.Status(500).SendString("failed to push opencode update job: " + err.Error())
	}

	return c.SendStatus(200)
}

// RunSoftwareUpdate queues a system and language package upgrade across every agent sandbox.
func RunSoftwareUpdate(c fiber.Ctx) error {
	if _, err := agentruntime.PushSoftwareUpdateJob(); err != nil {
		return c.Status(500).SendString("failed to push software update job: " + err.Error())
	}

	return c.SendStatus(200)
}

// RunSandboxTmpClean queues a /tmp cleanup across every agent sandbox.
func RunSandboxTmpClean(c fiber.Ctx) error {
	agentruntime.PushTmpCleanJob()

	return c.SendStatus(200)
}
