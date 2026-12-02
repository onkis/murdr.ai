package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// agentContextSortColumns maps the sort_by values ListAgentContexts accepts
// (via the Tiga-Pagination header) to the actual SQL each sorts by. Kept as
// an allowlist rather than interpolating sort_by directly into ORDER BY.
var agentContextSortColumns = map[string]string{
	"name":       "agent_contexts.name",
	"type":       "agent_contexts.type",
	"created_at": "agent_contexts.created_at",
	"updated_at": "agent_contexts.updated_at",
}

// agentContextWithOwner is one agent_contexts row plus the owning user's
// display name and the agents it's attached to, for ListAgentContexts'
// "who created it" / "assigned agents" columns.
type agentContextWithOwner struct {
	model.AgentContext
	OwnerName      string                 `json:"owner_name"`
	AssignedAgents []assignedAgentSummary `json:"assigned_agents" gorm:"-"`
}

// assignedAgentSummary is one agent_configs row an AgentContext is attached
// to, via the agent_context_to_agent_configs bridge table. Status/Model are
// surfaced for AgentContextDetailPage's "Used by" rail — Status is the
// model.OH_AGENT_STATUS_* numeric code, Model is the raw "provider/model" id.
type assignedAgentSummary struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Status int       `json:"status"`
	Model  string    `json:"model"`
}

// assignedAgentsByContextId batch-loads the agents each of contextIds is
// attached to (via agent_context_to_agent_configs), keyed by agent_context_id.
// One query regardless of how many contextIds are passed. A context with no
// assignments is simply absent from the returned map — treat a missing key
// as no agents, not an error.
func assignedAgentsByContextId(contextIds []uuid.UUID) (map[uuid.UUID][]assignedAgentSummary, error) {
	out := map[uuid.UUID][]assignedAgentSummary{}
	if len(contextIds) == 0 {
		return out, nil
	}

	var links []struct {
		AgentContextId    uuid.UUID `gorm:"column:agent_context_id"`
		AgentConfigId     uuid.UUID `gorm:"column:agent_config_id"`
		AgentConfigName   string    `gorm:"column:agent_config_name"`
		AgentConfigStatus int       `gorm:"column:agent_config_status"`
		AgentConfigModel  string    `gorm:"column:agent_config_model"`
	}
	err := database.DB.
		Table("agent_context_to_agent_configs").
		Select("agent_context_to_agent_configs.agent_context_id, agent_configs.id AS agent_config_id, agent_configs.name AS agent_config_name, agent_configs.status AS agent_config_status, agent_configs.settings->>'model' AS agent_config_model").
		Joins("JOIN agent_configs ON agent_configs.id = agent_context_to_agent_configs.agent_config_id").
		Where("agent_context_to_agent_configs.agent_context_id IN ?", contextIds).
		Where("agent_configs.deleted_at IS NULL").
		Order("agent_configs.name ASC").
		Scan(&links).Error
	if err != nil {
		return nil, err
	}

	for _, link := range links {
		out[link.AgentContextId] = append(out[link.AgentContextId], assignedAgentSummary{
			ID:     link.AgentConfigId,
			Name:   link.AgentConfigName,
			Status: link.AgentConfigStatus,
			Model:  link.AgentConfigModel,
		})
	}
	return out, nil
}

// assignedAgentConfigIds returns the ids of every non-deleted AgentConfig
// currently attached to contextId, for pushing a re-sync job after its
// Content changes.
func assignedAgentConfigIds(contextId uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := database.DB.
		Table("agent_context_to_agent_configs").
		Joins("JOIN agent_configs ON agent_configs.id = agent_context_to_agent_configs.agent_config_id").
		Where("agent_context_to_agent_configs.agent_context_id = ?", contextId).
		Where("agent_configs.deleted_at IS NULL").
		Pluck("agent_configs.id", &ids).Error
	return ids, err
}

// isValidAgentContextType reports whether t is a recognized AgentContext.Type value.
func isValidAgentContextType(t string) bool {
	switch t {
	case model.AgentContextTypeSkill, model.AgentContextTypeSystemPrompt:
		return true
	}
	return false
}

// loadAgentContext resolves the :id param to an AgentContext row scoped to
// the caller's org. Returns a 400/404 Fiber error the handler should return
// directly.
func loadAgentContext(c fiber.Ctx) (*model.AgentContext, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Invalid agent context ID")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	ctx := &model.AgentContext{}
	if err := database.DB.Where("id = ? AND org_id = ?", id, orgId).First(ctx).Error; err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "Agent context not found")
	}
	return ctx, nil
}

// ListAgentContexts lists the caller's org's agent_contexts catalog. The
// Tiga-Filter header's search_term filters by name or content; ?type=
// narrows to one AgentContext.Type. The Tiga-Pagination header's
// sort_by/sort_order control ordering (default name/asc — see
// agentContextSortColumns for allowed sort_by values). Restricted to agent
// admins.
func ListAgentContexts(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	filterHeaderStr := c.Get("Tiga-Filter")
	paginationHeaderStr := c.Get("Tiga-Pagination")
	filterHeader := TigaFilterHeader{}
	paginationHeader := TigaPaginationHeader{}

	if filterHeaderStr != "" {
		if err := json.Unmarshal([]byte(filterHeaderStr), &filterHeader); err != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Tiga-Filter header is invalid")
		}
	}
	if paginationHeaderStr != "" {
		if err := json.Unmarshal([]byte(paginationHeaderStr), &paginationHeader); err != nil {
			return c.Status(fiber.StatusBadRequest).SendString("Tiga-Pagination header is invalid")
		}
	}

	sortColumn, ok := agentContextSortColumns[paginationHeader.SortBy]
	if !ok {
		sortColumn = agentContextSortColumns["name"]
	}
	sortOrder := "ASC"
	if strings.EqualFold(paginationHeader.SortOrder, "desc") {
		sortOrder = "DESC"
	}

	q := database.DB.
		Table("agent_contexts").
		Select("agent_contexts.*, users.name AS owner_name").
		Joins("LEFT JOIN users ON users.id = agent_contexts.owner_id").
		Where("agent_contexts.org_id = ?", orgId).
		Where("agent_contexts.deleted_at IS NULL")

	if search := strings.TrimSpace(filterHeader.SearchTerm); search != "" {
		like := "%" + search + "%"
		q = q.Where("agent_contexts.name LIKE ? OR agent_contexts.content LIKE ?", like, like)
	}

	if t := c.Query("type"); t != "" {
		q = q.Where("agent_contexts.type = ?", t)
	}

	var rows []agentContextWithOwner
	if err := q.
		Order(fmt.Sprintf("%s %s", sortColumn, sortOrder)).
		Order("agent_contexts.created_at DESC").
		Scan(&rows).Error; err != nil {
		return err
	}

	contextIds := make([]uuid.UUID, len(rows))
	for i := range rows {
		contextIds[i] = rows[i].ID
	}
	assignedByContext, err := assignedAgentsByContextId(contextIds)
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].AssignedAgents = assignedByContext[rows[i].ID]
	}

	return c.JSON(rows)
}

// agentContextSlugSummary is the {id, name, slug} shape ListAgentContextSlugs
// returns — enough for a client-side slug collision check, without the cost
// of every row's full content.
type agentContextSlugSummary struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
}

// ListAgentContextSlugs returns every non-deleted agent_contexts row's
// id/name/slug for the caller's org. AgentContextForm.vue loads this on
// create so it can flag a colliding slug (see SlugifyAgentContextName)
// before the user submits, instead of only surfacing the CreateAgentContext
// 409. Restricted to agent admins.
func ListAgentContextSlugs(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	var rows []agentContextSlugSummary
	if err := database.DB.
		Model(&model.AgentContext{}).
		Select("id, name, slug").
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Order("name ASC").
		Scan(&rows).Error; err != nil {
		return err
	}
	return c.JSON(rows)
}

// GetAgentContext returns a single agent_contexts row, plus the owning
// user's display name and the agents it's attached to — the same shape
// ListAgentContexts returns, for the detail view. Restricted to agent admins.
func GetAgentContext(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	ctx, err := loadAgentContext(c)
	if err != nil {
		return err
	}

	result := agentContextWithOwner{AgentContext: *ctx}
	if ctx.OwnerId != uuid.Nil {
		database.DB.Table("users").Select("name").Where("id = ?", ctx.OwnerId).Scan(&result.OwnerName)
	}

	assigned, err := assignedAgentsByContextId([]uuid.UUID{ctx.ID})
	if err != nil {
		return err
	}
	result.AssignedAgents = assigned[ctx.ID]

	return c.JSON(result)
}

type CreateAgentContextRequest struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Type    string `json:"type"`
}

// CreateAgentContext creates a new agent_contexts row scoped to the caller's
// org. Restricted to agent admins.
func CreateAgentContext(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	req := CreateAgentContextRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if strings.TrimSpace(req.Name) == "" {
		return c.Status(fiber.StatusBadRequest).SendString("Name is required")
	}
	if !isValidAgentContextType(req.Type) {
		return c.Status(fiber.StatusBadRequest).SendString("Type must be one of: skill, system_prompt")
	}

	ctx := model.AgentContext{
		OrgId:   middleware.GetOrgIdFromSessionAsUUID(c),
		OwnerId: middleware.GetUserIdFromSessionAsUUID(c),
		Name:    req.Name,
		Content: req.Content,
		Type:    req.Type,
		// A context always starts out admin-only; PatchAgentContext is how
		// it gets opened up to non-admin attach/detach afterward.
		IsAdminManageableOnly: true,
	}
	if err := database.DB.Create(&ctx).Error; err != nil {
		// The context's Slug is derived from Name in AgentContext.BeforeCreate
		// (see pkg/model/agentcontext.go) — two differently-punctuated names
		// can collapse to the same slug, so this is a real, reachable case,
		// not just theoretical duplicate-key defense.
		if strings.Contains(err.Error(), "slug already exists") {
			return c.Status(fiber.StatusConflict).SendString("An agent context with that name (or a name that slugifies the same way) already exists")
		}
		if strings.Contains(err.Error(), "slug must be") {
			return c.Status(fiber.StatusBadRequest).SendString(err.Error())
		}
		return err
	}
	return c.JSON(ctx)
}

type UpdateAgentContextRequest struct {
	Name                  string `json:"name"`
	Content               string `json:"content"`
	Type                  string `json:"type"`
	IsAdminManageableOnly bool   `json:"is_admin_manageable_only"`
}

// UpdateAgentContext replaces name/content/type on an existing agent_contexts
// row. All three fields are required — use PatchAgentContext for a partial
// update. Restricted to agent admins.
func UpdateAgentContext(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	ctx, err := loadAgentContext(c)
	if err != nil {
		return err
	}
	if ctx.IsAgentOwned {
		return c.Status(fiber.StatusConflict).SendString(agentOwnedContextMessage)
	}
	req := UpdateAgentContextRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if strings.TrimSpace(req.Name) == "" {
		return c.Status(fiber.StatusBadRequest).SendString("Name is required")
	}
	if !isValidAgentContextType(req.Type) {
		return c.Status(fiber.StatusBadRequest).SendString("Type must be one of: skill, system_prompt")
	}

	// Content changing means the sandbox file's text is now stale. Type
	// changing matters too — e.g. system_prompt -> skill means agents that
	// were never synced (syncAgentContextToAssignedAgents skips non-skills)
	// now need the file written for the first time.
	needsSync := req.Content != ctx.Content || req.Type != ctx.Type

	ctx.Name = req.Name
	ctx.Content = req.Content
	ctx.Type = req.Type
	ctx.IsAdminManageableOnly = req.IsAdminManageableOnly
	if err := database.DB.Save(ctx).Error; err != nil {
		return err
	}
	if needsSync {
		syncAgentContextToAssignedAgents(ctx)
	}
	return c.JSON(ctx)
}

// PatchAgentContextRequest uses pointer fields so absent-vs-zero is
// distinguishable: content:"" is a meaningful value (cf.
// UpdateAgentMemoryRequest).
type PatchAgentContextRequest struct {
	Name                  *string `json:"name"`
	Content               *string `json:"content"`
	Type                  *string `json:"type"`
	IsAdminManageableOnly *bool   `json:"is_admin_manageable_only"`
	// IsAgentOwned can only be sent as false: it adds a skill an agent
	// installed for itself to the library (see model.AgentContext.IsAgentOwned).
	// Nothing makes a library skill agent-owned again.
	IsAgentOwned *bool `json:"is_agent_owned"`
}

// agentOwnedContextMessage is the 409 body for a change to a skill that still
// belongs to the agent that installed it.
const agentOwnedContextMessage = "This skill was installed by an agent and follows that agent's sandbox. Add it to the library first."

// PatchAgentContext partially updates an agent_contexts row. Restricted to agent admins.
func PatchAgentContext(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	ctx, err := loadAgentContext(c)
	if err != nil {
		return err
	}
	req := PatchAgentContextRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}

	if req.IsAgentOwned != nil && *req.IsAgentOwned {
		return c.Status(fiber.StatusBadRequest).SendString("is_agent_owned can only be set to false")
	}
	addToLibrary := ctx.IsAgentOwned && req.IsAgentOwned != nil
	if addToLibrary && ctx.SourceAgentConfigId != nil {
		// What the library keeps from here on is what the server last read
		// from the agent's sandbox. Read it once more, so that it is the
		// skill as it is now; an agent that is not running keeps the last
		// reading. The agent may have removed the skill meanwhile, hence the
		// reload.
		rctx, cancel := context.WithTimeout(context.Background(), scanAgentSkillsTimeout)
		_, rerr := reconcileAgentSkills(rctx, *ctx.SourceAgentConfigId)
		cancel()
		if rerr != nil && !errors.Is(rerr, agentruntime.ErrSessionNotRunning) {
			log.Printf("agentcontext: skill scan before adding context=%s to the library failed: %v", ctx.ID, rerr)
		}
		if ctx, err = loadAgentContext(c); err != nil {
			return err
		}
		addToLibrary = ctx.IsAgentOwned
	}
	if ctx.IsAgentOwned && !addToLibrary && (req.Name != nil || req.Content != nil || req.Type != nil) {
		return c.Status(fiber.StatusConflict).SendString(agentOwnedContextMessage)
	}
	if addToLibrary {
		ctx.IsAgentOwned = false
	}

	// See the matching comment in UpdateAgentContext for why both fields matter.
	needsSync := (req.Content != nil && *req.Content != ctx.Content) ||
		(req.Type != nil && *req.Type != ctx.Type)

	if req.Name != nil {
		if strings.TrimSpace(*req.Name) == "" {
			return c.Status(fiber.StatusBadRequest).SendString("Name is required")
		}
		ctx.Name = *req.Name
	}
	if req.Content != nil {
		ctx.Content = *req.Content
	}
	if req.Type != nil {
		if !isValidAgentContextType(*req.Type) {
			return c.Status(fiber.StatusBadRequest).SendString("Type must be one of: skill, system_prompt")
		}
		ctx.Type = *req.Type
	}
	if req.IsAdminManageableOnly != nil {
		ctx.IsAdminManageableOnly = *req.IsAdminManageableOnly
	}

	if err := database.DB.Save(ctx).Error; err != nil {
		return err
	}
	if needsSync {
		syncAgentContextToAssignedAgents(ctx)
	}
	return c.JSON(ctx)
}

// syncAgentContextToAssignedAgents pushes an AGENT_CONTEXT_SYNC job for every
// agent actx is currently attached to. Only "skill" contexts are synced this
// way — a "system_prompt" context is applied to an agent some other way, so
// this is a no-op for those. Enqueue failures are logged, not surfaced to
// the caller — the DB row is already saved, and a re-sync can always be
// retried.
func syncAgentContextToAssignedAgents(actx *model.AgentContext) {
	if actx.Type != model.AgentContextTypeSkill {
		return
	}

	agentConfigIds, err := assignedAgentConfigIds(actx.ID)
	if err != nil {
		log.Printf("agentcontext: failed to load assigned agents for context=%s: %v", actx.ID, err)
		return
	}
	if len(agentConfigIds) == 0 {
		return
	}
	if err := agentruntime.PushAgentContextSyncJob(actx.ID, agentConfigIds); err != nil {
		log.Printf("agentcontext: failed to enqueue sync for context=%s: %v", actx.ID, err)
	}
}

// DeleteAgentContext soft-deletes an agent_contexts row and has the skill
// removed from the sandboxes it was written to. For a skill an agent installed
// for itself that is the agent's own copy. Restricted to agent admins.
func DeleteAgentContext(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	ctx, err := loadAgentContext(c)
	if err != nil {
		return err
	}
	// The skill's other files go with it. One short transaction, database only.
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.
			Where("agent_context_id = ?", ctx.ID).
			Where("org_id = ?", ctx.OrgId).
			Delete(&model.AgentContextFile{}).Error; err != nil {
			return err
		}
		return tx.Delete(ctx).Error
	}); err != nil {
		return err
	}
	// The bridge rows stay, so the agents are still found: their next
	// reconcile removes the skill from the sandbox.
	syncAgentContextToAssignedAgents(ctx)
	return c.SendStatus(fiber.StatusNoContent)
}

// BulkAddAgentContextToAgentConfigsRequest attaches one AgentContext to a set
// of AgentConfigs.
type BulkAddAgentContextToAgentConfigsRequest struct {
	AgentContextId uuid.UUID   `json:"agent_context_id"`
	AgentConfigIds []uuid.UUID `json:"agent_config_ids"`
}

// BulkAddAgentContextToAgentConfigs inserts agent_context_to_agent_configs
// bridge rows linking body.AgentContextId to every id in
// body.AgentConfigIds. Idempotent: OnConflict DoNothing means re-adding an
// already-linked agent is a no-op rather than an error, so callers can
// safely retry or re-submit the same set. Restricted to agent admins.
func BulkAddAgentContextToAgentConfigs(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	body := BulkAddAgentContextToAgentConfigsRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if body.AgentContextId == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).SendString("agent_context_id is required")
	}
	if len(body.AgentConfigIds) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("agent_config_ids is required")
	}

	// Loaded (not just counted) because we need Type below to decide whether
	// to push a sandbox-sync job — skills sync, system_prompt contexts don't.
	agentContext := model.AgentContext{}
	if err := database.DB.Where("id = ? AND org_id = ?", body.AgentContextId, orgId).First(&agentContext).Error; err != nil {
		return c.Status(fiber.StatusNotFound).SendString("Agent context not found")
	}

	if agentContext.IsAgentOwned {
		return c.Status(fiber.StatusConflict).SendString(agentOwnedContextMessage)
	}

	// De-dupe and drop uuid.Nil before validating against agent_configs, so a
	// sloppy client-side array doesn't cost extra round trips or rows.
	seen := map[uuid.UUID]bool{}
	requestedIds := make([]uuid.UUID, 0, len(body.AgentConfigIds))
	for _, id := range body.AgentConfigIds {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		requestedIds = append(requestedIds, id)
	}
	if len(requestedIds) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("agent_config_ids is required")
	}

	var validAgentIds []uuid.UUID
	if err := database.DB.
		Table("agent_configs").
		Where("id IN ?", requestedIds).
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Pluck("id", &validAgentIds).Error; err != nil {
		return err
	}
	if len(validAgentIds) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("No valid agent_config_ids found")
	}

	rows := make([]model.AgentContextToAgentConfig, len(validAgentIds))
	for i, agentConfigId := range validAgentIds {
		rows[i] = model.AgentContextToAgentConfig{
			AgentContextId: body.AgentContextId,
			AgentConfigId:  agentConfigId,
		}
	}

	if err := database.DB.
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&rows).Error; err != nil {
		return err
	}

	// Only skills get written into a sandbox; a system_prompt context is
	// applied to an agent some other way.
	if agentContext.Type == model.AgentContextTypeSkill {
		if err := agentruntime.PushAgentContextSyncJob(body.AgentContextId, validAgentIds); err != nil {
			// Bridge rows are already committed — log and let a later edit/retry re-sync rather than failing the request.
			log.Printf("agentcontext: failed to enqueue sync for context=%s: %v", body.AgentContextId, err)
		}
	}

	return c.JSON(fiber.Map{
		"requested": len(requestedIds),
		"attached":  len(validAgentIds),
	})
}

// BulkRemoveAgentContextFromAgentConfigsRequest detaches one AgentContext
// from a set of AgentConfigs.
type BulkRemoveAgentContextFromAgentConfigsRequest struct {
	AgentContextId uuid.UUID   `json:"agent_context_id"`
	AgentConfigIds []uuid.UUID `json:"agent_config_ids"`
}

// BulkRemoveAgentContextFromAgentConfigs deletes the
// agent_context_to_agent_configs bridge rows linking body.AgentContextId to
// every id in body.AgentConfigIds. For "skill" contexts it also re-pushes an
// AGENT_CONTEXT_SYNC job for the detached agents — that job reconciles each
// agent's sandbox with the library, which is what actually deletes the
// skill there now that the bridge row is gone. Restricted to agent admins.
func BulkRemoveAgentContextFromAgentConfigs(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}

	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	body := BulkRemoveAgentContextFromAgentConfigsRequest{}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if body.AgentContextId == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).SendString("agent_context_id is required")
	}
	if len(body.AgentConfigIds) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("agent_config_ids is required")
	}

	// Loaded (not just counted) to check Type below.
	agentContext := model.AgentContext{}
	if err := database.DB.Where("id = ? AND org_id = ?", body.AgentContextId, orgId).First(&agentContext).Error; err != nil {
		return c.Status(fiber.StatusNotFound).SendString("Agent context not found")
	}

	// Detaching would leave the skill in the sandbox, where the next scan
	// finds it again. Deleting the entry is what removes it.
	if agentContext.IsAgentOwned {
		return c.Status(fiber.StatusConflict).SendString(agentOwnedContextMessage)
	}

	// Only detach ids that actually belong to this org.
	var validAgentIds []uuid.UUID
	if err := database.DB.
		Table("agent_configs").
		Where("id IN ?", body.AgentConfigIds).
		Where("org_id = ?", orgId).
		Where("deleted_at IS NULL").
		Pluck("id", &validAgentIds).Error; err != nil {
		return err
	}
	if len(validAgentIds) == 0 {
		return c.Status(fiber.StatusBadRequest).SendString("No valid agent_config_ids found")
	}

	if err := database.DB.
		Where("agent_context_id = ?", body.AgentContextId).
		Where("agent_config_id IN ?", validAgentIds).
		Delete(&model.AgentContextToAgentConfig{}).Error; err != nil {
		return err
	}

	if agentContext.Type == model.AgentContextTypeSkill {
		if err := agentruntime.PushAgentContextSyncJob(body.AgentContextId, validAgentIds); err != nil {
			// Bridge rows already removed — log and let a later retry re-sync.
			log.Printf("agentcontext: failed to enqueue cleanup sync for context=%s: %v", body.AgentContextId, err)
		}
	}

	return c.JSON(fiber.Map{
		"requested": len(body.AgentConfigIds),
		"detached":  len(validAgentIds),
	})
}

// scanAgentSkillsTimeout bounds one sandbox in ScanAgentSkills, and
// scanAgentSkillsParallel how many are scanned at once.
const (
	scanAgentSkillsTimeout  = 20 * time.Second
	scanAgentSkillsParallel = 8
)

// ScanAgentSkills reconciles the skills of every running agent of the caller's
// org now (agentruntime.ReconcileAgentSkills), so that skills the agents
// installed for themselves show up in the library without waiting for their
// next run. It answers with how many agents were scanned and what was found.
// A sandbox that fails or is not running is counted, not reported as an
// error. Restricted to agent admins.
func ScanAgentSkills(c fiber.Ctx) error {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	if !isAgentAdmin {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)

	var agentIds []uuid.UUID
	if err := database.DB.
		Table("agent_configs").
		Where("org_id = ?", orgId).
		Where("status = ?", model.OH_AGENT_STATUS_RUNNING).
		Where("deleted_at IS NULL").
		Pluck("id", &agentIds).Error; err != nil {
		return err
	}

	var (
		mu                                 sync.Mutex
		wg                                 sync.WaitGroup
		scanned, failed, detected, removed int
		slots                              = make(chan struct{}, scanAgentSkillsParallel)
	)
	for _, agentId := range agentIds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()

			ctx, cancel := context.WithTimeout(context.Background(), scanAgentSkillsTimeout)
			defer cancel()
			res, err := reconcileAgentSkills(ctx, agentId)

			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, agentruntime.ErrSessionNotRunning):
			case err != nil:
				failed++
				log.Printf("agentcontext: skill scan of agent=%s failed: %v", agentId, err)
			default:
				scanned++
				detected += res.Detected
				removed += res.Removed
			}
		}()
	}
	wg.Wait()

	return c.JSON(fiber.Map{
		"scanned":  scanned,
		"failed":   failed,
		"detected": detected,
		"removed":  removed,
	})
}

// reconcileAgentSkills is a variable so that a test can stand in for the sandboxes.
var reconcileAgentSkills = agentruntime.ReconcileAgentSkills
