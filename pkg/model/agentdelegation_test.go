package model_test

import (
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedDelegation(t *testing.T, leadThread, specialist uuid.UUID, status string, createdAt time.Time) model.AgentDelegationTask {
	t.Helper()
	task := model.AgentDelegationTask{
		OrgId: uuid.New(), GroupId: uuid.New(), LeadAgentId: uuid.New(), LeadThreadId: leadThread,
		SpecialistAgentId: specialist, SpecialistThreadId: uuid.New(), Task: "do it", Status: status,
	}
	require.NoError(t, database.DB.Create(&task).Error)
	require.NoError(t, database.DB.Model(&model.AgentDelegationTask{}).Where("id = ?", task.ID).Update("created_at", createdAt).Error)
	task.CreatedAt = createdAt
	return task
}

func TestCheckDelegationCaps(t *testing.T) {
	now := time.Now()
	lead := uuid.New()
	assert.NoError(t, model.CheckDelegationCaps(database.DB, lead, now))
	for i := 0; i < model.DelegationInFlightCap; i++ {
		seedDelegation(t, lead, uuid.New(), model.DelegationStatusQueued, now)
	}
	assert.ErrorIs(t, model.CheckDelegationCaps(database.DB, lead, now), model.ErrDelegationInFlightCap)

	daily := uuid.New()
	for i := 0; i < model.DelegationDailyCap; i++ {
		seedDelegation(t, daily, uuid.New(), model.DelegationStatusCompleted, now.Add(-time.Hour))
	}
	assert.ErrorIs(t, model.CheckDelegationCaps(database.DB, daily, now), model.ErrDelegationDailyCap)

	old := uuid.New()
	for i := 0; i < model.DelegationDailyCap; i++ {
		seedDelegation(t, old, uuid.New(), model.DelegationStatusCompleted, now.Add(-25*time.Hour))
	}
	assert.NoError(t, model.CheckDelegationCaps(database.DB, old, now), "tasks older than 24h don't count")
}

func TestLatestPairThread(t *testing.T) {
	lead, spec := uuid.New(), uuid.New()
	_, ok, err := model.LatestPairThread(database.DB, lead, spec)
	require.NoError(t, err)
	assert.False(t, ok)
	seedDelegation(t, lead, spec, model.DelegationStatusCompleted, time.Now().Add(-time.Hour))
	newer := seedDelegation(t, lead, spec, model.DelegationStatusCompleted, time.Now())
	got, ok, err := model.LatestPairThread(database.DB, lead, spec)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, newer.SpecialistThreadId, got)
}

func TestMarkRunningAndFinalizeOnce(t *testing.T) {
	task := seedDelegation(t, uuid.New(), uuid.New(), model.DelegationStatusQueued, time.Now())
	require.NoError(t, model.MarkDelegationRunning(database.DB, task.ID))
	var got model.AgentDelegationTask
	require.NoError(t, database.DB.First(&got, "id = ?", task.ID).Error)
	assert.Equal(t, model.DelegationStatusRunning, got.Status)
	assert.NotNil(t, got.StartedAt)

	ok, err := model.FinalizeDelegation(database.DB, task.ID, model.DelegationStatusCompleted, "result", "")
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = model.FinalizeDelegation(database.DB, task.ID, model.DelegationStatusTimedOut, "", "late")
	require.NoError(t, err)
	assert.False(t, ok, "a finalized task never changes again")
	require.NoError(t, database.DB.First(&got, "id = ?", task.ID).Error)
	assert.Equal(t, model.DelegationStatusCompleted, got.Status)
	assert.Equal(t, "result", got.Result)
	assert.NotNil(t, got.FinishedAt)

	require.NoError(t, model.MarkDelegationRunning(database.DB, task.ID), "no-op on a terminal task")
	require.NoError(t, database.DB.First(&got, "id = ?", task.ID).Error)
	assert.Equal(t, model.DelegationStatusCompleted, got.Status)
}

func TestListOverdueDelegations(t *testing.T) {
	now := time.Now()
	overdue := seedDelegation(t, uuid.New(), uuid.New(), model.DelegationStatusRunning, now.Add(-50*time.Minute))
	fresh := seedDelegation(t, uuid.New(), uuid.New(), model.DelegationStatusQueued, now.Add(-10*time.Minute))
	done := seedDelegation(t, uuid.New(), uuid.New(), model.DelegationStatusCompleted, now.Add(-2*time.Hour))
	got, err := model.ListOverdueDelegations(database.DB, now.Add(-model.DelegationTimeout))
	require.NoError(t, err)
	ids := map[uuid.UUID]bool{}
	for _, d := range got {
		ids[d.ID] = true
	}
	assert.True(t, ids[overdue.ID])
	assert.False(t, ids[fresh.ID])
	assert.False(t, ids[done.ID])
}
