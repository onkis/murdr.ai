package agentruntime

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

// importedThreadWith imports one conversation into a new agent and returns
// its thread and agent.
func importedThreadWith(t *testing.T, messages ...model.ImportedMessage) (model.AgentConvoThread, *model.AgentConfig) {
	t.Helper()
	agent := &model.AgentConfig{ID: uuid.New(), OrgId: uuid.New()}
	at := time.Now().Add(-48 * time.Hour)
	for i := range messages {
		messages[i].CreatedAt = at.Add(time.Duration(i) * time.Minute)
	}
	_, err := model.ImportAgentThreads(database.DB, agent, uuid.New(), model.ThreadImportSourceClaude, []model.ImportedConversation{
		{ExternalID: uuid.NewString(), Title: "Imported", CreatedAt: at, UpdatedAt: at, Messages: messages},
	})
	require.NoError(t, err)
	var thread model.AgentConvoThread
	require.NoError(t, database.DB.Where("agent_config_id = ?", agent.ID).First(&thread).Error)
	return thread, agent
}

// newPrompt stores the prompt a user has just sent in the thread.
func newPrompt(t *testing.T, thread model.AgentConvoThread, agent *model.AgentConfig, content string) model.AgentMessageLog {
	t.Helper()
	row := model.AgentMessageLog{
		OrgId: agent.OrgId, AgentConfigId: agent.ID, AgentConvoThreadId: thread.ID,
		Role: model.OH_MSG_ROLE_USER, Kind: model.OH_MSG_KIND_USER_PROMPT, Content: content,
		Status: model.OH_MSG_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&row).Error)
	return row
}

func TestImportedTranscriptPromptCarriesTheConversationOnce(t *testing.T) {
	thread, agent := importedThreadWith(t,
		model.ImportedMessage{Role: "user", Content: "Name a flightless bird"},
		model.ImportedMessage{Role: "assistant", Content: "The kakapo."},
		model.ImportedMessage{Role: "user", Content: "Where does it live?"},
		model.ImportedMessage{Role: "assistant", Content: "New Zealand."},
	)
	prompt := newPrompt(t, thread, agent, "How many are left?")

	sent, carried := importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, prompt.Content)
	require.True(t, carried)
	assert.Contains(t, sent, "imported from a conversation the user had with Claude")
	assert.NotContains(t, sent, "left out for length")
	conversation := "<imported_conversation>\n" +
		"[User]\nName a flightless bird\n\n" +
		"[Assistant]\nThe kakapo.\n\n" +
		"[User]\nWhere does it live?\n\n" +
		"[Assistant]\nNew Zealand.\n\n" +
		"</imported_conversation>\n\nThe user's new message:\n\nHow many are left?"
	assert.True(t, strings.HasSuffix(sent, conversation), sent)
	assert.Equal(t, 1, strings.Count(sent, "How many are left?"), "the new message is not also part of the history")

	// The stored prompt is what the user wrote.
	var stored model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", prompt.ID).First(&stored).Error)
	assert.Equal(t, "How many are left?", stored.Content)

	// Until the run succeeds the next one carries it again.
	_, carried = importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, prompt.Content)
	assert.True(t, carried)

	updatedAt := thread.UpdatedAt
	clearImportContextPending(database.DB, thread.ID)
	require.NoError(t, database.DB.Where("id = ?", thread.ID).First(&thread).Error)
	assert.False(t, thread.ImportContextPending)
	assert.True(t, thread.UpdatedAt.Equal(updatedAt), "the thread keeps its place in the list")

	sent, carried = importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, prompt.Content)
	assert.False(t, carried)
	assert.Equal(t, "How many are left?", sent)
}

func TestImportedTranscriptPromptLeavesOtherThreadsAlone(t *testing.T) {
	agent := &model.AgentConfig{ID: uuid.New(), OrgId: uuid.New()}
	thread := model.AgentConvoThread{AgentConfigId: agent.ID}
	require.NoError(t, database.DB.Create(&thread).Error)
	newPrompt(t, thread, agent, "an earlier message")
	prompt := newPrompt(t, thread, agent, "hello")

	sent, carried := importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, "hello")
	assert.False(t, carried)
	assert.Equal(t, "hello", sent)

	sent, carried = importedTranscriptPrompt(database.DB, uuid.New(), prompt.ID, "hello")
	assert.False(t, carried, "a thread that is gone")
	assert.Equal(t, "hello", sent)
}

func TestImportedTranscriptPromptKeepsTheNewestWithinTheLimit(t *testing.T) {
	block := strings.Repeat("é", 10*1024) // 20 KiB each
	thread, agent := importedThreadWith(t,
		model.ImportedMessage{Role: "user", Content: "OLDEST " + block},
		model.ImportedMessage{Role: "assistant", Content: "MIDDLE " + block},
		model.ImportedMessage{Role: "user", Content: "NEWEST " + block},
	)
	prompt := newPrompt(t, thread, agent, "continue")

	sent, carried := importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, "continue")
	require.True(t, carried)
	assert.Contains(t, sent, "the earliest were left out for length")
	assert.NotContains(t, sent, "OLDEST")
	assert.Less(t, strings.Index(sent, "MIDDLE"), strings.Index(sent, "NEWEST"), "oldest first")
	assert.Less(t, len(sent), importedTranscriptMaxBytes+1024)
	assert.True(t, strings.HasSuffix(sent, "\n\ncontinue"))
}

func TestImportedTranscriptPromptCutsOneOverlongMessage(t *testing.T) {
	thread, agent := importedThreadWith(t,
		model.ImportedMessage{Role: "user", Content: "short question"},
		model.ImportedMessage{Role: "assistant", Content: strings.Repeat("é", 40*1024)}, // 80 KiB
	)
	prompt := newPrompt(t, thread, agent, "continue")

	sent, carried := importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, "continue")
	require.True(t, carried)
	assert.Contains(t, sent, "[message cut for length]")
	assert.NotContains(t, sent, "short question")
	assert.True(t, utf8.ValidString(sent), "cut between characters")
	assert.Less(t, len(sent), importedTranscriptMaxBytes+1024)
}

func TestImportedTranscriptPromptAfterClearedHistory(t *testing.T) {
	thread, agent := importedThreadWith(t, model.ImportedMessage{Role: "user", Content: "gone soon"})
	require.NoError(t, database.DB.Where("agent_convo_thread_id = ?", thread.ID).Delete(&model.AgentMessageLog{}).Error)
	prompt := newPrompt(t, thread, agent, "fresh start")

	sent, carried := importedTranscriptPrompt(database.DB, thread.ID, prompt.ID, "fresh start")
	assert.Equal(t, "fresh start", sent, "nothing to carry")
	assert.True(t, carried, "and the mark is cleared after the run")
}
