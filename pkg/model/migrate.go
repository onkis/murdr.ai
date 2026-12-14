package model

import (
	"fmt"
	"log"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func AutoMigrate(db *gorm.DB) error {
	err := db.AutoMigrate(
		&ApiKey{},
		&ApiUse{},
		&AuthIdentity{},
		&Job{},
		&KVStore{},
		&Session{},
		&Org{},
		&Role{},
		&User{},
		&AgentConfig{},
		&AgentContext{},
		&AgentContextToAgentConfig{},
		&AgentContextFile{},
		&AgentWorkingGroup{},
		&AgentWorkingGroupMember{},
		&AgentGroupBoardPost{},
		&AgentDelegationTask{},
		&AgentMemory{},
		&AgentMessageLog{},
		&AgentConvoThread{},
		&AgentScheduledTask{},
		&AgentScheduledTaskRun{},
		&AgentScheduledTaskRunNotification{},
	)
	if err != nil {
		log.Fatal(err)
		return err
	}

	// Backfill threads for any pre-thread message rows. Idempotent: only
	// touches rows whose agent_convo_thread_id is still NULL.
	if bfErr := BackfillAgentConvoThreads(db); bfErr != nil {
		log.Println("problem backfilling agent convo threads")
		log.Println(bfErr)
		return bfErr
	}

	// One live memory row per (agent, name). Partial so a soft-deleted row can
	// coexist with a re-created live row of the same name; also the race-safe
	// backstop behind the handlers' duplicate-name pre-checks.
	memUniq := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agent_memories_agent_name_uniq
												ON "agent_memories" (agent_id, name) WHERE deleted_at IS NULL;`).Error

	if memUniq != nil {
		log.Println(memUniq)
		return memUniq
	}

	// At most one lead per working group; the race-safe backstop behind
	// AddWorkingGroupMember / UpdateWorkingGroupMember's lead pre-checks.
	leadUniq := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agent_working_group_members_one_lead
												ON "agent_working_group_members" (group_id) WHERE role = 'lead';`).Error

	if leadUniq != nil {
		log.Println(leadUniq)
		return leadUniq
	}

	scheduledTaskRequestUniq := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agent_scheduled_tasks_request_key_uniq
												ON "agent_scheduled_tasks" (agent_config_id, client_request_key)
												WHERE client_request_key IS NOT NULL AND deleted_at IS NULL;`).Error
	if scheduledTaskRequestUniq != nil {
		log.Println(scheduledTaskRequestUniq)
		return scheduledTaskRequestUniq
	}

	// One thread per imported conversation in an agent; the race-safe backstop
	// behind ImportAgentThreads' check for conversations already imported.
	threadImportUniq := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS agent_convo_threads_import_uniq
												ON "agent_convo_threads" (agent_config_id, import_source, import_key)
												WHERE import_key <> '';`).Error
	if threadImportUniq != nil {
		log.Println(threadImportUniq)
		return threadImportUniq
	}

	if searchErr := MigrateAgentMessageSearch(db); searchErr != nil {
		log.Println("problem creating the conversation search index")
		log.Println(searchErr)
		return searchErr
	}

	return nil
}

// BackfillAgentConvoThreads assigns every legacy AgentMessageLog row (one with
// a NULL agent_convo_thread_id, i.e. created before threads existed) to a
// single thread per agent. Idempotent: once no NULL rows remain it does
// nothing.
func BackfillAgentConvoThreads(db *gorm.DB) error {
	var agentIDs []uuid.UUID
	if err := db.Model(&AgentMessageLog{}).
		Where("agent_convo_thread_id IS NULL").
		Distinct().
		Pluck("agent_config_id", &agentIDs).Error; err != nil {
		return fmt.Errorf("backfill threads: list agents: %w", err)
	}

	for _, agentID := range agentIDs {
		thread := AgentConvoThread{
			AgentConfigId: agentID,
			Title:         "Imported conversation",
		}
		if err := db.Create(&thread).Error; err != nil {
			return fmt.Errorf("backfill threads: create thread for agent %s: %w", agentID, err)
		}
		if err := db.Model(&AgentMessageLog{}).
			Where("agent_config_id = ? AND agent_convo_thread_id IS NULL", agentID).
			Update("agent_convo_thread_id", thread.ID).Error; err != nil {
			return fmt.Errorf("backfill threads: assign messages for agent %s: %w", agentID, err)
		}
	}
	return nil
}
