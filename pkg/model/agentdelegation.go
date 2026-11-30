package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	DelegationStatusQueued    = "queued"
	DelegationStatusRunning   = "running"
	DelegationStatusCompleted = "completed"
	DelegationStatusFailed    = "failed"
	DelegationStatusCancelled = "cancelled"
	DelegationStatusTimedOut  = "timed_out"

	DelegationTaskMaxLen           = 8000
	DelegationExpectedOutputMaxLen = 2000
	DelegationResultMaxLen         = 8000
	DelegationErrorMaxLen          = 2000
	DelegationInFlightCap          = 5
	DelegationDailyCap             = 25
	DelegationTimeout              = 45 * time.Minute
)

var (
	ErrDelegationInFlightCap = errors.New("this conversation already has 5 delegated tasks queued or running; wait for their results before delegating more")
	ErrDelegationDailyCap    = errors.New("this conversation has delegated 25 tasks in the last 24 hours; do the work yourself or ask the user")
)

// AgentDelegationTask is one task a working group's lead handed to a
// specialist. The specialist runs it in SpecialistThreadId (reused for every
// task between this lead thread and this specialist); the outcome is posted
// back into LeadThreadId as a pending prompt (ResultMessageId).
type AgentDelegationTask struct {
	ID                  uuid.UUID  `gorm:"type:text;primaryKey" json:"id"`
	OrgId               uuid.UUID  `gorm:"type:text;index" json:"org_id"`
	GroupId             uuid.UUID  `gorm:"type:text;index" json:"group_id"`
	LeadAgentId         uuid.UUID  `gorm:"type:text" json:"lead_agent_id"`
	LeadThreadId        uuid.UUID  `gorm:"type:text;index:idx_agent_delegation_tasks_lead_thread" json:"lead_thread_id"`
	SpecialistAgentId   uuid.UUID  `gorm:"type:text;index" json:"specialist_agent_id"`
	SpecialistThreadId  uuid.UUID  `gorm:"type:text" json:"specialist_thread_id"`
	Task                string     `gorm:"type:text" json:"task"`
	ExpectedOutput      string     `gorm:"type:text" json:"expected_output"`
	Status              string     `gorm:"type:varchar(16);index" json:"status"`
	Result              string     `gorm:"type:text" json:"result"`
	Error               string     `gorm:"type:text" json:"error"`
	SpecialistMessageId *uuid.UUID `gorm:"type:text" json:"specialist_message_id"`
	ResultMessageId     *uuid.UUID `gorm:"type:text" json:"result_message_id"`
	CreatedAt           time.Time  `gorm:"autoCreateTime" json:"created_at"`
	StartedAt           *time.Time `json:"started_at"`
	FinishedAt          *time.Time `json:"finished_at"`
}

func (d *AgentDelegationTask) BeforeCreate(tx *gorm.DB) error {
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	return nil
}

var nonTerminalDelegationStatuses = []string{DelegationStatusQueued, DelegationStatusRunning}

// CheckDelegationCaps enforces the per-lead-thread in-flight and rolling
// 24-hour caps. Callers run inside a transaction (which holds the write lock) so two
// concurrent delegations can't both slip under a cap.
func CheckDelegationCaps(db *gorm.DB, leadThreadId uuid.UUID, now time.Time) error {
	var inFlight int64
	if err := db.Model(&AgentDelegationTask{}).
		Where("lead_thread_id = ? AND status IN ?", leadThreadId, nonTerminalDelegationStatuses).
		Count(&inFlight).Error; err != nil {
		return err
	}
	if inFlight >= DelegationInFlightCap {
		return ErrDelegationInFlightCap
	}
	var recent int64
	if err := db.Model(&AgentDelegationTask{}).
		Where("lead_thread_id = ? AND created_at > ?", leadThreadId, now.Add(-24*time.Hour)).
		Count(&recent).Error; err != nil {
		return err
	}
	if recent >= DelegationDailyCap {
		return ErrDelegationDailyCap
	}
	return nil
}

// LatestPairThread returns the specialist thread used by the most recent
// task between this lead thread and specialist, so follow-up tasks reuse it.
func LatestPairThread(db *gorm.DB, leadThreadId, specialistAgentId uuid.UUID) (uuid.UUID, bool, error) {
	var rows []AgentDelegationTask
	err := db.Where("lead_thread_id = ? AND specialist_agent_id = ?", leadThreadId, specialistAgentId).
		Order("created_at DESC").Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return uuid.Nil, false, err
	}
	return rows[0].SpecialistThreadId, true, nil
}

// MarkDelegationRunning moves a queued task to running; a no-op otherwise.
func MarkDelegationRunning(db *gorm.DB, taskId uuid.UUID) error {
	return db.Model(&AgentDelegationTask{}).
		Where("id = ? AND status = ?", taskId, DelegationStatusQueued).
		Updates(map[string]any{"status": DelegationStatusRunning, "started_at": time.Now()}).Error
}

// FinalizeDelegation sets a terminal status once. It reports whether this
// call did it, so exactly one caller posts the result to the lead.
func FinalizeDelegation(db *gorm.DB, taskId uuid.UUID, status, result, errText string) (bool, error) {
	res := db.Model(&AgentDelegationTask{}).
		Where("id = ? AND status IN ?", taskId, nonTerminalDelegationStatuses).
		Updates(map[string]any{"status": status, "result": result, "error": errText, "finished_at": time.Now()})
	return res.RowsAffected == 1, res.Error
}

// ListOverdueDelegations returns unfinished tasks created before cutoff.
func ListOverdueDelegations(db *gorm.DB, cutoff time.Time) ([]AgentDelegationTask, error) {
	var out []AgentDelegationTask
	err := db.Where("status IN ? AND created_at < ?", nonTerminalDelegationStatuses, cutoff).
		Order("created_at ASC").Find(&out).Error
	return out, err
}
