package model_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// searchFixture is one agent with its own org, so a test's searches see
// only the rows it wrote.
type searchFixture struct {
	t     *testing.T
	org   uuid.UUID
	agent uuid.UUID
	at    time.Time
}

func newSearchFixture(t *testing.T) *searchFixture {
	return &searchFixture{t: t, org: uuid.New(), agent: uuid.New(), at: time.Now().Add(-time.Hour).Truncate(time.Second)}
}

func (f *searchFixture) thread(title string) model.AgentConvoThread {
	f.t.Helper()
	thread := model.AgentConvoThread{AgentConfigId: f.agent, Title: title}
	require.NoError(f.t, database.DB.Create(&thread).Error)
	return thread
}

// message writes one row, each a second after the one before.
func (f *searchFixture) message(thread uuid.UUID, kind, role, content string) model.AgentMessageLog {
	f.t.Helper()
	f.at = f.at.Add(time.Second)
	row := model.AgentMessageLog{
		OrgId: f.org, AgentConfigId: f.agent, AgentConvoThreadId: thread,
		Kind: kind, Role: role, Content: content,
		Status: model.OH_MSG_STATUS_COMPLETED, CreatedAt: f.at,
	}
	require.NoError(f.t, database.DB.Create(&row).Error)
	return row
}

func (f *searchFixture) prompt(thread uuid.UUID, content string) model.AgentMessageLog {
	return f.message(thread, model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_ROLE_USER, content)
}

func (f *searchFixture) reply(thread uuid.UUID, content string) model.AgentMessageLog {
	return f.message(thread, model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_ROLE_ASSISTANT, content)
}

func (f *searchFixture) search(query string) model.AgentThreadSearchResults {
	f.t.Helper()
	return searchIn(f.t, database.DB, f.org, f.agent, query)
}

func searchIn(t *testing.T, db *gorm.DB, org, agent uuid.UUID, query string) model.AgentThreadSearchResults {
	t.Helper()
	results, err := model.SearchAgentMessages(db, org, agent, query)
	require.NoError(t, err)
	return results
}

func threadIDs(results model.AgentThreadSearchResults) []uuid.UUID {
	ids := []uuid.UUID{}
	for _, r := range results.Results {
		ids = append(ids, r.ThreadID)
	}
	return ids
}

func TestSearchAgentMessagesMatching(t *testing.T) {
	f := newSearchFixture(t)
	deploy := f.thread("Deploy notes")
	f.prompt(deploy.ID, "How do I restart the gvisor-sandboxd service?")
	f.reply(deploy.ID, "Run make sandbox-host, then check /home/workspace/deploy.log")
	other := f.thread("Pricing")
	f.prompt(other.ID, "What is 100% of the budget_cap?")

	cases := []struct {
		name  string
		query string
		want  []uuid.UUID
	}{
		{"part of a word", "sandbox", []uuid.UUID{deploy.ID}},
		{"any case", "GVISOR", []uuid.UUID{deploy.ID}},
		{"a path", "/home/workspace/deploy.log", []uuid.UUID{deploy.ID}},
		{"every term, across the words of one message", "restart service", []uuid.UUID{deploy.ID}},
		{"terms in different messages do not combine", "restart deploy.log", []uuid.UUID{}},
		{"a term that is nowhere", "restart kubernetes", []uuid.UUID{}},
		{"a short term", "of", []uuid.UUID{other.ID}},
		{"a short term with a long one", "OF budget", []uuid.UUID{other.ID}},
		{"percent is literal", "100%", []uuid.UUID{other.ID}},
		{"percent is literal in a short term", "0%", []uuid.UUID{other.ID}},
		{"underscore is literal", "budget_cap", []uuid.UUID{other.ID}},
		{"underscore is not a wildcard", "budget-cap", []uuid.UUID{}},
		{"underscore is not a wildcard in a short term", "_o", []uuid.UUID{}},
		{"a quote is literal", `"budget`, []uuid.UUID{}},
		{"query syntax is literal", "budget* OR restart", []uuid.UUID{}},
		{"blank", "   ", []uuid.UUID{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, threadIDs(f.search(tc.query)))
		})
	}
}

func TestSearchAgentMessagesGroupsByThreadNewestFirst(t *testing.T) {
	f := newSearchFixture(t)
	older := f.thread("Older")
	newer := f.thread("Newer")
	f.prompt(older.ID, "invoice one")
	first := f.reply(newer.ID, "invoice two")
	f.prompt(newer.ID, "invoice three")
	f.reply(newer.ID, "invoice four")
	newest := f.prompt(newer.ID, "invoice five")

	results := f.search("invoice")
	require.Equal(t, []uuid.UUID{newer.ID, older.ID}, threadIDs(results))
	assert.False(t, results.Truncated)

	got := results.Results[0]
	assert.Equal(t, "Newer", got.Title)
	assert.False(t, got.UpdatedAt.IsZero())
	assert.Equal(t, 4, got.MatchCount)
	require.Len(t, got.Matches, 3, "a thread shows its newest few matches")
	assert.Equal(t, newest.ID, got.Matches[0].MessageID)
	assert.Equal(t, model.OH_MSG_ROLE_USER, got.Matches[0].Role)
	assert.Equal(t, "invoice five", got.Matches[0].Snippet)
	for _, m := range got.Matches {
		assert.NotEqual(t, first.ID, m.MessageID, "the oldest match is counted but not shown")
	}
	assert.Equal(t, 1, results.Results[1].MatchCount)
}

func TestSearchAgentMessagesIndexesConversationTextOnly(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Kinds")
	f.message(thread.ID, model.OH_MSG_KIND_TOOL_USE, model.OH_MSG_ROLE_ASSISTANT, "bash — export TOKEN=zebrasecret")
	f.message(thread.ID, model.OH_MSG_KIND_ERROR, model.OH_MSG_ROLE_ERROR, "zebrasecret failed")
	f.message(thread.ID, model.OH_MSG_KIND_FILE_UPLOAD, model.OH_MSG_ROLE_USER, "uploaded zebrasecret.txt")
	assert.Empty(t, f.search("zebrasecret").Results, "indexed search")
	assert.Empty(t, f.search("zebrasecret t").Results, "scan for a short term")

	legacy := f.message(thread.ID, "", model.OH_MSG_ROLE_ASSISTANT, "a zebrasecret from before kinds")
	results := f.search("zebrasecret")
	require.Len(t, results.Results, 1)
	assert.Equal(t, legacy.ID, results.Results[0].Matches[0].MessageID)
}

func TestSearchAgentMessagesScopedToAgentAndOrg(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Mine")
	f.prompt(thread.ID, "the quarterly platypus report")

	other := newSearchFixture(t)
	other.prompt(other.thread("Theirs").ID, "another platypus")

	for _, query := range []string{"platypus", "platypus a"} {
		assert.Equal(t, []uuid.UUID{thread.ID}, threadIDs(f.search(query)), query)
		assert.Empty(t, searchIn(t, database.DB, other.org, f.agent, query).Results, "another org: "+query)
		assert.Empty(t, searchIn(t, database.DB, f.org, uuid.New(), query).Results, "another agent: "+query)
	}
}

func TestSearchAgentMessagesFollowsChanges(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Changes")
	row := f.prompt(thread.ID, "the walrus plan")
	keep := f.thread("Kept")
	f.prompt(keep.ID, "a second walrus")

	require.NoError(t, database.DB.Model(&row).Update("content", "the narwhal plan").Error)
	assert.Equal(t, []uuid.UUID{keep.ID}, threadIDs(f.search("walrus")))
	assert.Equal(t, []uuid.UUID{thread.ID}, threadIDs(f.search("narwhal")))

	// A change to another column leaves the entry alone.
	require.NoError(t, database.DB.Model(&row).Update("status", model.OH_MSG_STATUS_ERRORED).Error)
	assert.Equal(t, []uuid.UUID{thread.ID}, threadIDs(f.search("narwhal")))

	// A row that stops being conversation text leaves the index.
	require.NoError(t, database.DB.Model(&row).Update("kind", model.OH_MSG_KIND_TOOL_USE).Error)
	assert.Empty(t, f.search("narwhal").Results)

	// "Clear history" deletes a thread's rows.
	require.NoError(t, database.DB.Where("agent_convo_thread_id = ?", keep.ID).Delete(&model.AgentMessageLog{}).Error)
	assert.Empty(t, f.search("walrus").Results)

	var docs int64
	require.NoError(t, database.DB.Table("agent_message_search_docs").Where("agent_config_id = ?", f.agent).Count(&docs).Error)
	assert.Zero(t, docs, "no index entry outlives its message")
}

func TestSearchAgentMessagesTruncates(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Long")
	rows := make([]model.AgentMessageLog, 205)
	for i := range rows {
		rows[i] = model.AgentMessageLog{
			OrgId: f.org, AgentConfigId: f.agent, AgentConvoThreadId: thread.ID,
			Kind: model.OH_MSG_KIND_USER_PROMPT, Role: model.OH_MSG_ROLE_USER, Content: "ping the ocelot",
			CreatedAt: f.at.Add(time.Duration(i) * time.Second),
		}
	}
	require.NoError(t, database.DB.Create(&rows).Error)

	results := f.search("ocelot")
	require.Len(t, results.Results, 1)
	assert.True(t, results.Truncated)
	assert.Equal(t, 200, results.Results[0].MatchCount)
}

func TestSearchAgentMessagesSnippet(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Snippets")
	long := strings.Repeat("lorem ipsum ", 40) + "the ÉCLAIR\nrecipe " + strings.Repeat("dolor sit ", 40)
	f.reply(thread.ID, long)

	results := f.search("éclair")
	require.Len(t, results.Results, 1)
	snippet := results.Results[0].Matches[0].Snippet
	assert.Contains(t, snippet, "the ÉCLAIR recipe", "the match, on one line")
	assert.True(t, strings.HasPrefix(snippet, "…") && strings.HasSuffix(snippet, "…"), snippet)
	assert.LessOrEqual(t, len([]rune(snippet)), 162)
}

// The index must come through a restart and a backup: MigrateAgentMessageSearch
// runs at every start, and the backup is a VACUUM INTO, which may renumber
// the rows of agent_message_logs.
func TestSearchAgentMessagesBackfillAndBackup(t *testing.T) {
	f := newSearchFixture(t)
	thread := f.thread("Backfill")
	f.prompt(thread.ID, "find the capybara")
	gone := f.prompt(thread.ID, "a deleted axolotl")
	f.reply(thread.ID, "the capybara is here")
	require.NoError(t, database.DB.Delete(&gone).Error)

	// As on an install that had messages before it had the index.
	require.NoError(t, database.DB.Exec(`DELETE FROM agent_message_search
		WHERE rowid IN (SELECT id FROM agent_message_search_docs WHERE agent_config_id = ?)`, f.agent).Error)
	require.NoError(t, database.DB.Exec(`DELETE FROM agent_message_search_docs WHERE agent_config_id = ?`, f.agent).Error)
	require.Empty(t, f.search("capybara").Results)

	require.NoError(t, model.MigrateAgentMessageSearch(database.DB))
	require.NoError(t, model.MigrateAgentMessageSearch(database.DB), "a second run changes nothing")
	results := f.search("capybara")
	require.Len(t, results.Results, 1)
	assert.Equal(t, 2, results.Results[0].MatchCount)

	dest := filepath.Join(t.TempDir(), "backup.db")
	require.NoError(t, database.Backup(database.DB, dest))
	backup, err := database.OpenSQLite(dest)
	require.NoError(t, err)
	sqlDB, err := backup.DB()
	require.NoError(t, err)
	defer sqlDB.Close()

	results = searchIn(t, backup, f.org, f.agent, "capybara")
	require.Len(t, results.Results, 1)
	assert.Equal(t, 2, results.Results[0].MatchCount)
	assert.Empty(t, searchIn(t, backup, f.org, f.agent, "axolotl").Results)
}
