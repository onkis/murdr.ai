package handlers

import (
	"errors"
	"log"
	"strings"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// loadAgentMemory resolves the :memory_id param scoped to the already
// authorized agent (loadOwnedAgent has run). Returns a 400/404 Fiber error
// the handler should return directly.
func loadAgentMemory(c fiber.Ctx, cfg *model.AgentConfig) (*model.AgentMemory, error) {
	memID, err := uuid.Parse(c.Params("memory_id"))
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Invalid memory ID")
	}
	mem := &model.AgentMemory{}
	if err := database.DB.Where("id = ? AND agent_id = ?", memID, cfg.ID).First(mem).Error; err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "Memory not found")
	}
	return mem, nil
}

// ListAgentMemories returns every memory row for the agent, after best-effort
// syncing the rows from the .md files in the agent's sandbox (disk wins; rows
// whose file is gone are disabled). With no running sandbox the sync is
// skipped and the DB rows are returned as-is.
func ListAgentMemories(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}

	if files, ferr := agentruntime.ListMemoryFiles(c.RequestCtx(), cfg); ferr != nil {
		if !errors.Is(ferr, agentruntime.ErrSessionNotRunning) {
			log.Printf("agent memory list %s: skipping sync: %v", cfg.ID, ferr)
		}
	} else if serr := SyncAgentMemoriesFromDisk(cfg, files); serr != nil {
		log.Printf("agent memory list %s: sync failed: %v", cfg.ID, serr)
	}

	var rows []model.AgentMemory
	if err := database.DB.Where("agent_id = ?", cfg.ID).Order("name ASC").Find(&rows).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list memories")
	}
	return c.JSON(rows)
}

type CreateAgentMemoryRequest struct {
	Name string `json:"name"`
	Data string `json:"data"`
	// IsEnabled defaults to true when omitted.
	IsEnabled *bool `json:"is_enabled"`
}

// CreateAgentMemory creates a memory row and, when the memory is enabled and
// the sandbox is running, writes the backing .md file. File-write failures
// are non-fatal: the next list-sync reconciles.
func CreateAgentMemory(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := CreateAgentMemoryRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if err := agentruntime.ValidateMemoryName(req.Name); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	if err := agentruntime.ValidateMemoryData(req.Data); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}

	var count int64
	if err := database.DB.Model(&model.AgentMemory{}).
		Where("agent_id = ? AND name = ?", cfg.ID, req.Name).Count(&count).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to check for existing memory")
	}
	if count > 0 {
		return c.Status(fiber.StatusConflict).SendString("A memory with that name already exists")
	}

	enabled := req.IsEnabled == nil || *req.IsEnabled

	// File first: if the DB create below fails we leave at worst a stray file
	// the next sync imports, never a row falsely claiming a file exists.
	if enabled {
		if werr := agentruntime.WriteMemoryFile(c.RequestCtx(), cfg, req.Name, req.Data); werr != nil &&
			!errors.Is(werr, agentruntime.ErrSessionNotRunning) {
			log.Printf("agent memory create %s: write %q: %v", cfg.ID, req.Name, werr)
		}
	}

	mem := model.AgentMemory{
		UserId:    middleware.GetUserIdFromSessionAsUUID(c),
		OrgId:     middleware.GetOrgIdFromSessionAsUUID(c),
		AgentId:   cfg.ID,
		IsEnabled: enabled,
		Name:      req.Name,
		Data:      req.Data,
	}
	if err := database.DB.Create(&mem).Error; err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return c.Status(fiber.StatusConflict).SendString("A memory with that name already exists")
		}
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create memory")
	}
	return c.JSON(mem)
}

// GetAgentMemory returns a single memory row. No sandbox interaction.
func GetAgentMemory(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	mem, err := loadAgentMemory(c, cfg)
	if err != nil {
		return err
	}
	return c.JSON(mem)
}

// UpdateAgentMemoryRequest uses pointer fields so absent-vs-zero is
// distinguishable: is_enabled:false and data:"" are both meaningful values
// (cf. the ClearAPIKey workaround on UpdateOpenHandsAgentRequest).
type UpdateAgentMemoryRequest struct {
	Name      *string `json:"name"`
	Data      *string `json:"data"`
	IsEnabled *bool   `json:"is_enabled"`
}

// UpdateAgentMemory updates a memory row and reconciles the sandbox file to
// the new state: renames delete the old file, enabled memories get their file
// (re)written, disabled memories get it deleted. Sandbox failures are
// non-fatal; the next list-sync reconciles.
func UpdateAgentMemory(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	mem, err := loadAgentMemory(c, cfg)
	if err != nil {
		return err
	}
	req := UpdateAgentMemoryRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}

	oldName := mem.Name
	if req.Name != nil && *req.Name != oldName {
		if err := agentruntime.ValidateMemoryName(*req.Name); err != nil {
			return c.Status(fiber.StatusBadRequest).SendString(err.Error())
		}
		var count int64
		if err := database.DB.Model(&model.AgentMemory{}).
			Where("agent_id = ? AND name = ? AND id <> ?", cfg.ID, *req.Name, mem.ID).
			Count(&count).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to check for existing memory")
		}
		if count > 0 {
			return c.Status(fiber.StatusConflict).SendString("A memory with that name already exists")
		}
		mem.Name = *req.Name
	}
	if req.Data != nil {
		if err := agentruntime.ValidateMemoryData(*req.Data); err != nil {
			return c.Status(fiber.StatusBadRequest).SendString(err.Error())
		}
		mem.Data = *req.Data
	}
	if req.IsEnabled != nil {
		mem.IsEnabled = *req.IsEnabled
	}

	// Reconcile the sandbox to the desired end-state. Two idempotent rules
	// cover rename, disable, re-enable, and disabled-rename combinations.
	logFileErr := func(op, name string, ferr error) {
		if ferr != nil && !errors.Is(ferr, agentruntime.ErrSessionNotRunning) {
			log.Printf("agent memory update %s: %s %q: %v", cfg.ID, op, name, ferr)
		}
	}
	if mem.Name != oldName {
		logFileErr("delete", oldName, agentruntime.DeleteMemoryFile(c.RequestCtx(), cfg, oldName))
	}
	if mem.IsEnabled {
		logFileErr("write", mem.Name, agentruntime.WriteMemoryFile(c.RequestCtx(), cfg, mem.Name, mem.Data))
	} else {
		logFileErr("delete", mem.Name, agentruntime.DeleteMemoryFile(c.RequestCtx(), cfg, mem.Name))
	}

	if err := database.DB.Save(mem).Error; err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return c.Status(fiber.StatusConflict).SendString("A memory with that name already exists")
		}
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to update memory")
	}
	return c.JSON(mem)
}

// SyncAgentMemoriesFromDisk reconciles agent_memories rows with the .md files
// found in the agent's sandbox. Disk wins: files refresh or create enabled
// rows (owned by the agent's user/org), and rows with no backing file are
// flipped to disabled with their Data retained so re-enabling can write the
// file back. Exported so tests can drive it without a sandbox.
func SyncAgentMemoriesFromDisk(cfg *model.AgentConfig, files []agentruntime.MemoryFile) error {
	var rows []model.AgentMemory
	if err := database.DB.Where("agent_id = ?", cfg.ID).Find(&rows).Error; err != nil {
		return err
	}
	byName := map[string]*model.AgentMemory{}
	for i := range rows {
		byName[rows[i].Name] = &rows[i]
	}

	seen := map[string]bool{}
	for _, f := range files {
		// A hostile agent controls its own sandbox filenames; never import a
		// name the PUT route couldn't round-trip.
		if err := agentruntime.ValidateMemoryName(f.Name); err != nil {
			log.Printf("agent memory sync %s: skipping file %q: %v", cfg.ID, f.Name, err)
			continue
		}
		seen[f.Name] = true
		if row, ok := byName[f.Name]; ok {
			if row.Data != f.Data || !row.IsEnabled {
				row.Data = f.Data
				row.IsEnabled = true
				if err := database.DB.Save(row).Error; err != nil {
					return err
				}
			}
			continue
		}
		mem := model.AgentMemory{
			UserId:    cfg.UserId,
			OrgId:     cfg.OrgId,
			AgentId:   cfg.ID,
			IsEnabled: true,
			Name:      f.Name,
			Data:      f.Data,
		}
		if err := database.DB.Create(&mem).Error; err != nil {
			// A concurrent sync racing on the partial unique index is benign.
			if strings.Contains(err.Error(), "duplicate key") {
				log.Printf("agent memory sync %s: concurrent import of %q, skipping", cfg.ID, f.Name)
				continue
			}
			return err
		}
	}

	for _, row := range byName {
		if !seen[row.Name] && row.IsEnabled {
			row.IsEnabled = false
			if err := database.DB.Save(row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
