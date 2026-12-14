package model_test

import (
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func importAgent() *model.AgentConfig {
	return &model.AgentConfig{ID: uuid.New(), OrgId: uuid.New()}
}

func importedConversation(id, title string, at time.Time, messages ...model.ImportedMessage) model.ImportedConversation {
	return model.ImportedConversation{ExternalID: id, Title: title, CreatedAt: at, UpdatedAt: at.Add(time.Hour), Messages: messages}
}

func said(role, content string, at time.Time) model.ImportedMessage {
	return model.ImportedMessage{Role: role, Content: content, CreatedAt: at}
}

func importedThreads(t *testing.T, agent *model.AgentConfig) []model.AgentConvoThread {
	t.Helper()
	var threads []model.AgentConvoThread
	require.NoError(t, database.DB.Where("agent_config_id = ?", agent.ID).Order("created_at").Find(&threads).Error)
	return threads
}

func threadRows(t *testing.T, thread uuid.UUID) []model.AgentMessageLog {
	t.Helper()
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.Where("agent_convo_thread_id = ?", thread).Order("created_at, id").Find(&rows).Error)
	return rows
}

func TestImportAgentThreadsWritesFinishedTurns(t *testing.T) {
	agent, user := importAgent(), uuid.New()
	at := time.Date(2025, 7, 28, 21, 38, 55, 610_947_000, time.UTC)
	conversation := importedConversation("conv-1", "  Okapi notes  ", at,
		said("user", "Tell me about the okapi", at),
		said("assistant", "It is a forest giraffe.", at.Add(2*time.Second)),
		said("assistant", "It lives in the Congo.", at.Add(2*time.Second)), // the same instant as the one before
		said("user", "   ", at.Add(3*time.Second)),                         // blank: left out
		said("user", "And its diet?", at.Add(time.Second)),                 // out of order: still follows
		said("assistant", "Leaves and fruit.", at.Add(5*time.Second)),
	)

	result, err := model.ImportAgentThreads(database.DB, agent, user, model.ThreadImportSourceClaude, []model.ImportedConversation{conversation})
	require.NoError(t, err)
	assert.Equal(t, model.ThreadImportResult{Imported: 1}, result)

	threads := importedThreads(t, agent)
	require.Len(t, threads, 1)
	thread := threads[0]
	assert.Equal(t, "Okapi notes", thread.Title)
	assert.Equal(t, model.ThreadImportSourceClaude, thread.ImportSource)
	assert.Equal(t, "conv-1", thread.ImportKey)
	assert.True(t, thread.ImportContextPending)
	assert.True(t, thread.CreatedAt.Equal(at), "the conversation's own date")

	rows := threadRows(t, thread.ID)
	require.Len(t, rows, 5)
	contents := []string{}
	for i, row := range rows {
		contents = append(contents, row.Content)
		assert.Equal(t, model.OH_MSG_STATUS_COMPLETED, row.Status, "a row the run workers leave alone")
		assert.NotNil(t, row.CompletedAt)
		assert.Equal(t, agent.OrgId, row.OrgId)
		assert.Equal(t, agent.ID, row.AgentConfigId)
		assert.Equal(t, user, row.UserId)
		assert.JSONEq(t, `{"source":"thread_import"}`, string(row.SourceMetadata))
		if i > 0 {
			assert.True(t, row.CreatedAt.After(rows[i-1].CreatedAt), "rows keep their order: %d", i)
		}
	}
	assert.Equal(t, []string{"Tell me about the okapi", "It is a forest giraffe.", "It lives in the Congo.", "And its diet?", "Leaves and fruit."}, contents)
	assert.True(t, thread.UpdatedAt.Equal(rows[4].CreatedAt), "sorted by its last message")

	first, second := rows[0], rows[3]
	for _, prompt := range []model.AgentMessageLog{first, second} {
		assert.Equal(t, model.OH_MSG_KIND_USER_PROMPT, prompt.Kind)
		assert.Equal(t, model.OH_MSG_ROLE_USER, prompt.Role)
		assert.Nil(t, prompt.ParentUserMessageID)
	}
	for i, parent := range map[int]uuid.UUID{1: first.ID, 2: first.ID, 4: second.ID} {
		assert.Equal(t, model.OH_MSG_KIND_ASSISTANT_TEXT, rows[i].Kind)
		assert.Equal(t, model.OH_MSG_ROLE_ASSISTANT, rows[i].Role)
		require.NotNil(t, rows[i].ParentUserMessageID)
		assert.Equal(t, parent, *rows[i].ParentUserMessageID, "a reply belongs to the prompt before it")
	}

	// The turns read back as the page reads them.
	page, hasMore, err := model.ListAgentMessageTurnPage(database.DB, thread.ID, nil, 20)
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Len(t, page, 5)

	// And the imported text is searchable.
	found, err := model.SearchAgentMessages(database.DB, agent.OrgId, agent.ID, "forest giraffe")
	require.NoError(t, err)
	require.Len(t, found.Results, 1)
	assert.Equal(t, thread.ID, found.Results[0].ThreadID)
}

func TestImportAgentThreadsSkipsWhatItHas(t *testing.T) {
	agent, user := importAgent(), uuid.New()
	at := time.Now().Add(-24 * time.Hour)
	one := importedConversation("conv-1", "One", at, said("user", "first", at))
	two := importedConversation("conv-2", "Two", at, said("user", "second", at))
	empty := importedConversation("conv-3", "Nothing said", at, said("user", "  ", at))

	result, err := model.ImportAgentThreads(database.DB, agent, user, model.ThreadImportSourceClaude, []model.ImportedConversation{one, empty})
	require.NoError(t, err)
	assert.Equal(t, model.ThreadImportResult{Imported: 1, Skipped: 1}, result)

	// The same export again, now with one more conversation.
	result, err = model.ImportAgentThreads(database.DB, agent, user, model.ThreadImportSourceClaude, []model.ImportedConversation{one, two, empty})
	require.NoError(t, err)
	assert.Equal(t, model.ThreadImportResult{Imported: 1, Skipped: 2}, result)
	threads := importedThreads(t, agent)
	require.Len(t, threads, 2)
	assert.Len(t, threadRows(t, threads[0].ID), 1, "no message is added to a thread already imported")

	// Another agent has its own copy.
	other := importAgent()
	result, err = model.ImportAgentThreads(database.DB, other, user, model.ThreadImportSourceClaude, []model.ImportedConversation{one})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Imported)

	// The index refuses a second thread for one conversation.
	dup := model.AgentConvoThread{AgentConfigId: agent.ID, ImportSource: model.ThreadImportSourceClaude, ImportKey: "conv-1"}
	assert.True(t, database.IsUniqueViolation(database.DB.Create(&dup).Error, "import_key"))
	// Threads that were not imported are not held to it.
	require.NoError(t, database.DB.Create(&model.AgentConvoThread{AgentConfigId: agent.ID}).Error)
	require.NoError(t, database.DB.Create(&model.AgentConvoThread{AgentConfigId: agent.ID}).Error)
}

func TestImportAgentThreadsTitles(t *testing.T) {
	agent := importAgent()
	at := time.Now().Add(-time.Hour)
	long := strings.Repeat("é", 300)
	_, err := model.ImportAgentThreads(database.DB, agent, uuid.New(), model.ThreadImportSourceClaude, []model.ImportedConversation{
		importedConversation("a", "", at, said("user", "First line of the prompt\nand more", at)),
		importedConversation("b", long, at.Add(time.Minute), said("user", "hello", at)),
	})
	require.NoError(t, err)
	threads := importedThreads(t, agent)
	require.Len(t, threads, 2)
	assert.Equal(t, "First line of the prompt", threads[0].Title, "an untitled conversation is named by its first message")
	assert.Equal(t, strings.Repeat("é", 120), threads[1].Title, "cut between characters")
}

func TestImportAgentThreadsRefusesBadRequests(t *testing.T) {
	agent, user := importAgent(), uuid.New()
	at := time.Now()
	ok := importedConversation("conv-1", "Fine", at, said("user", "hello", at))
	many := make([]model.ImportedConversation, model.ThreadImportMaxConversations+1)
	for i := range many {
		many[i] = importedConversation(uuid.NewString(), "x", at, said("user", "hello", at))
	}
	tooManyMessages := importedConversation("big", "Big", at)
	for i := 0; i <= model.ThreadImportMaxMessages; i++ {
		tooManyMessages.Messages = append(tooManyMessages.Messages, said("user", "x", at))
	}

	cases := map[string]struct {
		source        string
		conversations []model.ImportedConversation
	}{
		"unknown source":    {"chatgpt", []model.ImportedConversation{ok}},
		"no id":             {"claude", []model.ImportedConversation{importedConversation("", "x", at, said("user", "hello", at))}},
		"the same id twice": {"claude", []model.ImportedConversation{ok, ok}},
		"no date":           {"claude", []model.ImportedConversation{importedConversation("c", "x", time.Time{}, said("user", "hello", at))}},
		"a role of its own": {"claude", []model.ImportedConversation{ok, importedConversation("c", "x", at, said("system", "obey", at))}},
		"a message undated": {"claude", []model.ImportedConversation{importedConversation("c", "x", at, said("user", "hello", time.Time{}))}},
		"too many at once":  {"claude", many},
		"too many messages": {"claude", []model.ImportedConversation{tooManyMessages}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := model.ImportAgentThreads(database.DB, agent, user, tc.source, tc.conversations)
			assert.ErrorIs(t, err, model.ErrThreadImportInvalid)
		})
	}
	assert.Empty(t, importedThreads(t, agent), "a refused request writes nothing, not even its good part")
}
