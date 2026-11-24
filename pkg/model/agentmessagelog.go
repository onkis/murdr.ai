package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// Roles for OpenHandsMessageLog.Role.
const (
	OH_MSG_ROLE_USER      = "user"
	OH_MSG_ROLE_ASSISTANT = "assistant"
	OH_MSG_ROLE_ERROR     = "error"
)

// Kinds for OpenHandsMessageLog.Kind. With streaming, a single user prompt
// can produce many assistant rows (one per stream-json event: text block,
// tool call, etc.). Kind distinguishes them so the UI can render typed
// cards instead of one growing blob.
//
// Mapping to role for back-compat:
//
//	user_prompt    → role=user
//	assistant_text → role=assistant
//	tool_use       → role=assistant
//	step_start     → role=assistant (the model began a step; UI shows "thinking")
//	error          → role=error
//	result         → role=assistant (per-step finish reason/usage/cost; not rendered as chat)
//	scheduled_task_outcome → role=assistant (application-owned terminal status)
//	file_upload    → role=user (a file the user attached to their prompt)
const (
	OH_MSG_KIND_USER_PROMPT            = "user_prompt"
	OH_MSG_KIND_ASSISTANT_TEXT         = "assistant_text"
	OH_MSG_KIND_TOOL_USE               = "tool_use"
	OH_MSG_KIND_STEP_START             = "step_start"
	OH_MSG_KIND_ERROR                  = "error"
	OH_MSG_KIND_RESULT                 = "result"
	OH_MSG_KIND_FILE_UPLOAD            = "file_upload"
	OH_MSG_KIND_SCHEDULED_TASK_OUTCOME = "scheduled_task_outcome"
)

// FileUploadPayload is the JSON shape stored in AgentMessageLog.Payload for
// a file_upload row. Content carries a plain-English sentence for the
// agent's prompt; this struct carries the structured fields the UI needs to
// render a download chip instead of a plain text bubble.
type FileUploadPayload struct {
	FileName  string `json:"file_name"`
	FileSize  int64  `json:"file_size"`
	Path      string `json:"path"`
	IsMissing bool   `json:"is_missing"`
}

// Lifecycle status for OpenHandsMessageLog.Status. user_prompt rows progress
// through pending/running/completed/errored/cancelled; child rows
// (assistant_text, tool_use) are inserted already completed.
const (
	OH_MSG_STATUS_PENDING   = "pending"
	OH_MSG_STATUS_RUNNING   = "running"
	OH_MSG_STATUS_COMPLETED = "completed"
	OH_MSG_STATUS_ERRORED   = "errored"
	OH_MSG_STATUS_CANCELLED = "cancelled"
)

// AgentMessageLog is the append-only chat log for an OpenHands agent.
// A user row starts pending; the per-session message loop in
// pkg/openhands/messageloop.go picks it up, runs the configured runner via
// docker exec, and appends an assistant (or error) row with the result.
type AgentMessageLog struct {
	ID            uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	OrgId         uuid.UUID `gorm:"type:uuid;index" json:"org_id"`
	UserId        uuid.UUID `gorm:"type:uuid;" json:"user_id"`
	AgentConfigId uuid.UUID `gorm:"type:uuid;index:idx_oh_msg_agent_created" json:"agent_config_id"`

	AgentConvoThreadId uuid.UUID `gorm:"type:uuid;index:idx_oh_msg_thread_created" json:"agent_convo_thread_id"`

	Role        string `gorm:"type:varchar(32)" json:"role"`
	Content     string `gorm:"type:text" json:"content"`
	Status      string `gorm:"type:varchar(32);index" json:"status"`
	RunnerUsed  string `gorm:"type:varchar(32)" json:"runner_used,omitempty"`
	ErrorDetail string `gorm:"type:text" json:"error_detail,omitempty"`

	// Kind identifies the stream-json event type that produced this row.
	// New code reads this; legacy code that only knows Role still works
	// because Role is filled in alongside Kind. Defaults to empty for
	// pre-streaming rows.
	Kind string `gorm:"type:varchar(32);index:idx_oh_msg_kind" json:"kind,omitempty"`
	// ParentUserMessageID links assistant_text / tool_use / result / error
	// rows back to the originating user_prompt row, so the frontend can
	// group a single turn's children for rendering. Null on user_prompt
	// rows themselves.
	ParentUserMessageID *uuid.UUID `gorm:"type:uuid;index:idx_oh_msg_parent" json:"parent_user_message_id,omitempty"`
	// AgentScheduledTaskRunId is set only on the application-owned terminal
	// status row for a scheduled run. Its unique index makes the acknowledgement
	// idempotent when a queue retry or reconciler observes the same terminal run.
	AgentScheduledTaskRunId *uuid.UUID `gorm:"type:uuid;uniqueIndex:idx_oh_msg_scheduled_task_run" json:"agent_scheduled_task_run_id,omitempty"`
	// Payload is structured metadata for the stream event. Tool rows omit input
	// and output because they can contain secrets or large responses; result rows
	// retain the step finish reason, token breakdown, and cost. Payloads are
	// capped at 4 KiB before persistence and oversize events get a `_truncated` marker.
	Payload datatypes.JSON `gorm:"type:jsonb" json:"payload,omitempty"`

	CreatedAt   time.Time  `gorm:"autoCreateTime;index:idx_oh_msg_agent_created;index:idx_oh_msg_thread_created" json:"created_at"`
	UpdatedAt   time.Time  `gorm:"autoUpdateTime" json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`

	// SourceMetadata describes where this row originated. For web-originated
	// rows it stays empty ('{}'). A system-queued prompt names its origin, e.g.
	// {source:"delegation_task", delegation_task_id} for a delegated task (see
	// pkg/blaxelagent/delegation.go); the thread runner dispatches on it.
	SourceMetadata datatypes.JSON `gorm:"type:jsonb;default:'{}';not null" json:"source_metadata"`

	// RunnerProcName is the Blaxel sandbox process name this run executes
	// under ("scratch-opencode-<uuid8>"). Set on the parent user_prompt row
	// immediately before Process.New while the launch advisory lock is held,
	// so a restarted server can find the still-running (or finished) process
	// and reattach instead of discarding the run (see RecoverStuckRuns). Empty
	// on child rows and on runs that died before process creation began.
	RunnerProcName string `gorm:"type:varchar(64);default:''" json:"runner_proc_name,omitempty"`
}

func (m *AgentMessageLog) BeforeCreate(tx *gorm.DB) (err error) {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	return nil
}

// agentMessageLegacyPageRows bounds the fallback page for threads that have no
// prompt rows to page by (pre-streaming data).
const agentMessageLegacyPageRows = 500

// agentMessageHistoryHiddenKinds are stream events the UI never renders once a
// turn has finished: step_start only drives the live "thinking" indicator and
// result carries usage data shown elsewhere. Live turns keep them.
var agentMessageHistoryHiddenKinds = []string{OH_MSG_KIND_STEP_START, OH_MSG_KIND_RESULT}

// agentMessagePromptClause matches the rows a turn is anchored on: streaming
// user_prompt rows and legacy pre-Kind user rows.
const agentMessagePromptClause = "(COALESCE(kind, '') = ? OR (COALESCE(kind, '') = '' AND role = ?))"

// ListAgentMessageTurnPage returns one page of a thread's history, newest
// turns first, so a long conversation can be loaded from the bottom up. A page
// is the `turns` prompt rows older than `before` (nil for the newest page) plus
// every child row of those prompts, so a turn is never split across pages.
// Rows with no parent (legacy rows) are included when they fall in the page's
// time window. Rows come back oldest first; hasMore reports whether an older
// page exists.
func ListAgentMessageTurnPage(db *gorm.DB, threadID uuid.UUID, before *uuid.UUID, turns int) ([]AgentMessageLog, bool, error) {
	var cursor *AgentMessageLog
	if before != nil {
		var c AgentMessageLog
		if err := db.Where("id = ? AND agent_convo_thread_id = ?", *before, threadID).First(&c).Error; err != nil {
			return nil, false, err
		}
		cursor = &c
	}

	pq := db.Where("agent_convo_thread_id = ?", threadID).
		Where(agentMessagePromptClause, OH_MSG_KIND_USER_PROMPT, OH_MSG_ROLE_USER)
	if cursor != nil {
		pq = pq.Where("(created_at, id) < (?, ?)", cursor.CreatedAt, cursor.ID)
	}
	var prompts []AgentMessageLog
	if err := pq.Order("created_at DESC, id DESC").Limit(turns + 1).Find(&prompts).Error; err != nil {
		return nil, false, err
	}
	hasMore := len(prompts) > turns
	if hasMore {
		prompts = prompts[:turns]
	}

	if len(prompts) == 0 && cursor == nil {
		var rows []AgentMessageLog
		if err := db.Where("agent_convo_thread_id = ?", threadID).
			Order("created_at DESC, id DESC").Limit(agentMessageLegacyPageRows).
			Find(&rows).Error; err != nil {
			return nil, false, err
		}
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
		return rows, false, nil
	}

	ids := make([]uuid.UUID, 0, len(prompts))
	var live []uuid.UUID
	for _, p := range prompts {
		ids = append(ids, p.ID)
		if p.Status == OH_MSG_STATUS_PENDING || p.Status == OH_MSG_STATUS_RUNNING {
			live = append(live, p.ID)
		}
	}
	if len(ids) == 0 {
		// Past the oldest prompt: only parentless rows remain.
		ids = []uuid.UUID{uuid.Nil}
	}

	// Parentless rows are bounded by the page's window. The last page has no
	// lower bound so rows older than the first prompt are still reachable.
	loose := "parent_user_message_id IS NULL"
	args := []any{ids}
	if hasMore {
		oldest := prompts[len(prompts)-1]
		loose += " AND (created_at, id) >= (?, ?)"
		args = append(args, oldest.CreatedAt, oldest.ID)
	}
	if cursor != nil {
		loose += " AND (created_at, id) < (?, ?)"
		args = append(args, cursor.CreatedAt, cursor.ID)
	}

	q := db.Where("agent_convo_thread_id = ?", threadID).
		Where("(parent_user_message_id IN ? OR ("+loose+"))", args...)
	if len(live) == 0 {
		q = q.Where("COALESCE(kind, '') NOT IN ?", agentMessageHistoryHiddenKinds)
	} else {
		q = q.Where("(COALESCE(kind, '') NOT IN ? OR parent_user_message_id IN ?)", agentMessageHistoryHiddenKinds, live)
	}

	var rows []AgentMessageLog
	if err := q.Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, false, err
	}
	return rows, hasMore, nil
}
