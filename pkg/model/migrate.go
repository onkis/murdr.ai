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
		&Org{},
		&Role{},
		&User{},
		&AgentConfig{},
		&AgentContext{},
		&AgentContextToAgentConfig{},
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

	// Backfill the daily/weekly/absolute_limit_enabled flags for agents
	// created before AgentCreditLimitSettings gained them. Idempotent: only
	// touches rows that don't have daily_limit_enabled set yet. Run once
	// manually (see pkg/scripts) instead of on every service boot.
	// if bfErr := BackfillAgentCreditLimitEnabledFlags(db); bfErr != nil {
	// 	log.Println("problem backfilling agent credit limit enabled flags")
	// 	log.Println(bfErr)
	// 	return bfErr
	// }

	/**	Indexes */
	// AgentContext.Slug moved from a globally-unique index to unique-per-org
	// (idx_agent_contexts_org_slug, added via the AutoMigrate call above).
	// Drop the old single-column index GORM created under its default name
	// before the tag changed, so it stops rejecting same-slug rows across
	// different orgs. No-op once already dropped.
	if err := db.Exec(`DROP INDEX IF EXISTS idx_agent_contexts_slug;`).Error; err != nil {
		log.Println(err)
		return err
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

// BackfillAgentCreditLimitEnabledFlags sets daily/weekly/absolute_limit_enabled
// on every agent_configs row that predates those fields, so agents created
// before AgentCreditLimitSettings gained them keep exactly the enforcement
// they already had. Daily was always effectively enforced (the org default
// applies when unset), so it backfills to true unconditionally;
// weekly/absolute mirror the old implicit "a nonzero limit is an enforced
// one" convention. Idempotent: only touches rows that don't have
// daily_limit_enabled set yet.
func BackfillAgentCreditLimitEnabledFlags(db *gorm.DB) error {
	result := db.Exec(`
		UPDATE agent_configs
		SET credit_limits = jsonb_set(
			jsonb_set(
				jsonb_set(credit_limits, '{daily_limit_enabled}', 'true', true),
				'{weekly_limit_enabled}',
				to_jsonb(COALESCE((credit_limits->>'weekly_limit')::int, 0) > 0),
				true
			),
			'{absolute_limit_enabled}',
			to_jsonb(COALESCE((credit_limits->>'absolute_limit')::int, 0) > 0),
			true
		)
		WHERE NOT (credit_limits ? 'daily_limit_enabled')
	`)
	if result.Error != nil {
		return fmt.Errorf("backfill credit limit enabled flags: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		log.Printf("BackfillAgentCreditLimitEnabledFlags: updated %d agent_configs rows\n", result.RowsAffected)
	}
	return nil
}
