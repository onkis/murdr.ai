package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
)

// agentContextSyncPerAgentTimeout caps how long one sandbox may take, so a
// single slow or unresponsive sandbox can't stall the rest of the job.
const agentContextSyncPerAgentTimeout = 60 * time.Second

// agentContextSyncJob is the payload stored (as JSON) on a "jobs" table row
// for the AGENT_CONTEXT_SYNC channel: the agents (AgentConfigs) whose
// sandboxes need their skills reconciled. AgentContextId is the context whose
// change caused the job, for the log; it is uuid.Nil when none did (a run
// finished and the agent may have installed a skill).
type agentContextSyncJob struct {
	AgentContextId uuid.UUID   `json:"agent_context_id"`
	AgentConfigIds []uuid.UUID `json:"agent_config_ids"`
}

// AgentContextSyncWorker is the background worker that brings sandboxes and
// the Contexts library in line (ReconcileAgentSkills, in skills.go).
// cmd/server launches this once as a goroutine; it then polls the
// AGENT_CONTEXT_SYNC channel forever, picking up jobs pushed by
// PushAgentContextSyncJob and PushAgentSkillScanJob (see queue.Worker for how
// the polling/locking works).
func AgentContextSyncWorker() {
	queue.Worker(queue.AGENT_CONTEXT_SYNC, 15*time.Second, 1, func(job *model.Job) error {
		payload := agentContextSyncJob{}
		if err := json.Unmarshal(job.Data, &payload); err != nil {
			return fmt.Errorf("bad job payload | agentcontextsyncworker.go#AgentContextSyncWorker: %w", err)
		}
		reconcileSkillsOfAgents(payload.AgentContextId, payload.AgentConfigIds)
		return nil
	})
}

// reconcileSkillsOfAgents does the real work for one job: it reconciles every
// agent in agentConfigIds, one after the other.
//
// A failure on one agent (sandbox stopped, network blip, etc.) is logged and
// skipped, not returned — one bad sandbox shouldn't stop the rest of the
// batch. Nothing is lost by that: the agent's next reconcile starts from the
// library and the sandbox as they are then.
func reconcileSkillsOfAgents(agentContextId uuid.UUID, agentConfigIds []uuid.UUID) {
	for _, agentConfigId := range agentConfigIds {
		ctx, cancel := context.WithTimeout(context.Background(), agentContextSyncPerAgentTimeout)
		_, err := ReconcileAgentSkills(ctx, agentConfigId)
		cancel()

		if errors.Is(err, ErrSessionNotRunning) {
			log.Printf("agent-context-sync: skip context=%s agent=%s (sandbox not running)", agentContextId, agentConfigId)
			continue
		}
		if err != nil {
			log.Printf("agent-context-sync: failed context=%s agent=%s: %v", agentContextId, agentConfigId, err)
		}
	}
}

// PushAgentSkillScanJob queues a reconcile of one agent's sandbox that no
// library change caused. A run calls it when it ends: that is when a skill
// the agent installed for itself can first be seen.
func PushAgentSkillScanJob(agentConfigId uuid.UUID) error {
	return PushAgentContextSyncJob(uuid.Nil, []uuid.UUID{agentConfigId})
}

// PushAgentContextSyncJob queues a background job that reconciles the skills
// of every sandbox in agentConfigIds after agentContextId changed (see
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
