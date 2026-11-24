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

func seedMessage(t *testing.T, thread uuid.UUID, kind, role, status string, parent *uuid.UUID, at time.Time) model.AgentMessageLog {
	t.Helper()
	row := model.AgentMessageLog{
		AgentConvoThreadId: thread, Kind: kind, Role: role, Status: status,
		ParentUserMessageID: parent, CreatedAt: at,
	}
	require.NoError(t, database.DB.Create(&row).Error)
	return row
}

// seedTurn writes a prompt and its stream children one second apart and
// returns the prompt.
func seedTurn(t *testing.T, thread uuid.UUID, status string, at time.Time) model.AgentMessageLog {
	t.Helper()
	p := seedMessage(t, thread, model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_ROLE_USER, status, nil, at)
	for i, kind := range []string{model.OH_MSG_KIND_STEP_START, model.OH_MSG_KIND_TOOL_USE, model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_KIND_RESULT} {
		seedMessage(t, thread, kind, model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_STATUS_COMPLETED, &p.ID, at.Add(time.Duration(i+1)*time.Second))
	}
	return p
}

func TestListAgentMessageTurnPage(t *testing.T) {
	thread := uuid.New()
	base := time.Now().Add(-48 * time.Hour).Truncate(time.Second)

	legacy := seedMessage(t, thread, "", model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_STATUS_COMPLETED, nil, base.Add(-time.Minute))
	var prompts []model.AgentMessageLog
	for i := 0; i < 45; i++ {
		prompts = append(prompts, seedTurn(t, thread, model.OH_MSG_STATUS_COMPLETED, base.Add(time.Duration(i)*time.Minute)))
	}
	running := seedTurn(t, thread, model.OH_MSG_STATUS_RUNNING, base.Add(45*time.Minute))
	// A late child of an older turn, stamped after newer prompts.
	late := seedMessage(t, thread, model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME, model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_STATUS_COMPLETED, &prompts[10].ID, base.Add(50*time.Minute))
	// Another thread's rows never leak in.
	seedTurn(t, uuid.New(), model.OH_MSG_STATUS_COMPLETED, base)

	seen := map[uuid.UUID]int{}
	pages := [][]model.AgentMessageLog{}
	var before *uuid.UUID
	for {
		rows, hasMore, err := model.ListAgentMessageTurnPage(database.DB, thread, before, 20)
		require.NoError(t, err)
		pages = append(pages, rows)
		var oldestPrompt *uuid.UUID
		for i, r := range rows {
			seen[r.ID]++
			if i > 0 {
				assert.False(t, r.CreatedAt.Before(rows[i-1].CreatedAt), "rows are oldest first")
			}
			if r.Kind == model.OH_MSG_KIND_USER_PROMPT && oldestPrompt == nil {
				id := r.ID
				oldestPrompt = &id
			}
		}
		if !hasMore {
			break
		}
		require.NotNil(t, oldestPrompt)
		before = oldestPrompt
	}
	require.Len(t, pages, 3)

	countPrompts := func(rows []model.AgentMessageLog) int {
		n := 0
		for _, r := range rows {
			if r.Kind == model.OH_MSG_KIND_USER_PROMPT {
				n++
			}
		}
		return n
	}
	assert.Equal(t, 20, countPrompts(pages[0]))
	assert.Equal(t, 20, countPrompts(pages[1]))
	assert.Equal(t, 6, countPrompts(pages[2]))

	for id, n := range seen {
		assert.Equal(t, 1, n, "row %s returned once", id)
	}
	assert.Contains(t, seen, legacy.ID, "parentless row older than every prompt is on the last page")
	assert.Contains(t, seen, late.ID)

	// The late child comes back on the page holding its own turn.
	var lateOnPage, parentOnPage int = -1, -1
	for p, rows := range pages {
		for _, r := range rows {
			if r.ID == late.ID {
				lateOnPage = p
			}
			if r.ID == prompts[10].ID {
				parentOnPage = p
			}
		}
	}
	assert.Equal(t, parentOnPage, lateOnPage)

	// Finished turns drop step_start/result; the running turn keeps them.
	for _, rows := range pages {
		for _, r := range rows {
			if r.Kind != model.OH_MSG_KIND_STEP_START && r.Kind != model.OH_MSG_KIND_RESULT {
				continue
			}
			require.NotNil(t, r.ParentUserMessageID)
			assert.Equal(t, running.ID, *r.ParentUserMessageID)
		}
	}
	// legacy + 45 finished turns + running turn + late child, minus the
	// step_start/result pair hidden on each finished turn.
	assert.Len(t, seen, 1+45*5+5+1-45*2)
}

func TestListAgentMessageTurnPageLegacyThread(t *testing.T) {
	thread := uuid.New()
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 3; i++ {
		seedMessage(t, thread, "", model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_STATUS_COMPLETED, nil, base.Add(time.Duration(i)*time.Second))
	}
	rows, hasMore, err := model.ListAgentMessageTurnPage(database.DB, thread, nil, 20)
	require.NoError(t, err)
	assert.False(t, hasMore)
	require.Len(t, rows, 3)
	assert.True(t, rows[0].CreatedAt.Before(rows[2].CreatedAt))
}

func TestListAgentMessageTurnPageUnknownCursor(t *testing.T) {
	missing := uuid.New()
	_, _, err := model.ListAgentMessageTurnPage(database.DB, uuid.New(), &missing, 20)
	assert.Error(t, err)
}
