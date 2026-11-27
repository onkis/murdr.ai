package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
)

// agentContextSyncPerAgentTimeout caps how long one sandbox write is allowed
// to take, so a single slow or unresponsive sandbox can't stall the rest of
// the job.
const agentContextSyncPerAgentTimeout = 30 * time.Second

// agentContextSyncJob is the payload stored (as JSON) on a "jobs" table row
// for the AGENT_CONTEXT_SYNC channel. It says which AgentContext to sync,
// and which agents (AgentConfigs) it should be written to.
type agentContextSyncJob struct {
	AgentContextId uuid.UUID   `json:"agent_context_id"`
	AgentConfigIds []uuid.UUID `json:"agent_config_ids"`
}

// AgentContextSyncWorker is the background worker that does the actual
// sandbox writes (via SyncAgentContext, in skills.go). cmd/service launches
// this once as a goroutine; it then polls the AGENT_CONTEXT_SYNC channel
// forever, picking up jobs pushed by PushAgentContextSyncJob (see
// queue.Worker for how the polling/locking works).
func AgentContextSyncWorker() {
	queue.Worker(queue.AGENT_CONTEXT_SYNC, 15*time.Second, 1, func(job *model.Job) error {
		payload := agentContextSyncJob{}
		if err := json.Unmarshal(job.Data, &payload); err != nil {
			return fmt.Errorf("bad job payload | agentcontextsyncworker.go#AgentContextSyncWorker: %w", err)
		}
		return syncAgentContextToConfigs(payload.AgentContextId, payload.AgentConfigIds)
	})
}

// syncAgentContextToConfigs does the real work for one job: load the
// AgentContext once, write it into every agent's sandbox in agentConfigIds,
// and sweep each agent's orphaned skills (CleanupOrphanedSkills).
//
// A failure on one agent (sandbox stopped, network blip, etc.) is logged and
// skipped, not returned — one bad sandbox shouldn't stop the rest of the
// batch from syncing. The only thing that fails the whole job is the
// AgentContext itself being missing, since then there's nothing to write.
func syncAgentContextToConfigs(agentContextId uuid.UUID, agentConfigIds []uuid.UUID) error {
	actx := model.AgentContext{}
	if err := database.DB.Where("id = ?", agentContextId).First(&actx).Error; err != nil {
		return fmt.Errorf("load agent context | agentcontextsyncworker.go#syncAgentContextToConfigs: %w", err)
	}
	if actx.Type != model.AgentContextTypeSkill {
		// Callers are expected to only push skill contexts onto this channel
		// (see PushAgentContextSyncJob's callers in pkg/handlers/agentcontext.go),
		// so reaching this means stale data, not a normal case — log it once
		// instead of silently no-op'ing, but there's still nothing to write.
		log.Printf("agent-context-sync: skip context=%s (type=%q, not a skill)", agentContextId, actx.Type)
		return nil
	}

	for _, agentConfigId := range agentConfigIds {
		ctx, cancel := context.WithTimeout(context.Background(), agentContextSyncPerAgentTimeout)
		err := writeAgentContextSkillToSandbox(ctx, actx, agentConfigId)
		cancel()

		if errors.Is(err, ErrSessionNotRunning) {
			log.Printf("agent-context-sync: skip context=%s agent=%s (sandbox not running)", agentContextId, agentConfigId)
			continue
		}
		if err != nil {
			log.Printf("agent-context-sync: failed context=%s agent=%s: %v", agentContextId, agentConfigId, err)
		}

		// Also sweep any skills this agent has loaded that are no longer
		// attached, so a detach/delete gets cleaned up on the next sync pass
		// instead of needing its own dedicated trigger.
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), agentContextSyncPerAgentTimeout)
		cleanupErr := CleanupOrphanedSkills(cleanupCtx, agentConfigId)
		cleanupCancel()

		if errors.Is(cleanupErr, ErrSessionNotRunning) {
			log.Printf("agent-context-sync: skip cleanup agent=%s (sandbox not running)", agentConfigId)
			continue
		}
		if cleanupErr != nil {
			log.Printf("agent-context-sync: cleanup failed agent=%s: %v", agentConfigId, cleanupErr)
		}
	}
	return nil
}

// PushAgentContextSyncJob queues a background job that writes
// agentContextId's content into every sandbox in agentConfigIds (see
// AgentContextSyncWorker). This only enqueues the job and returns
// immediately — no sandbox is touched until the worker picks it up.
//
// One job carries the whole id list rather than being split into smaller
// batches: the worker already loops through them one at a time, and only
// one worker ever runs on this channel, so extra jobs would just mean more
// rows in the jobs table for the exact same sequential work — no added
// parallelism.
func PushAgentContextSyncJob(agentContextId uuid.UUID, agentConfigIds []uuid.UUID) error {
	payload := agentContextSyncJob{
		AgentContextId: agentContextId,
		AgentConfigIds: agentConfigIds,
	}
	if _, err := queue.PushJobWithRet(queue.AGENT_CONTEXT_SYNC, uuid.Nil, uuid.Nil, payload, 0); err != nil {
		return fmt.Errorf("push agent context sync job | agentcontextsyncworker.go#PushAgentContextSyncJob: %w", err)
	}
	return nil
}
