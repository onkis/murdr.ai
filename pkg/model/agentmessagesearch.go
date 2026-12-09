package model

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Conversation search: a full-text index over the text of agent threads.
//
// agent_message_search is an FTS5 table with the trigram tokenizer, so a
// query matches any substring of three or more characters, whatever its
// case. It is contentless: the text stays in agent_message_logs only, and
// snippets are cut from there.
//
// agent_message_search_docs maps an index row to its message. Its integer
// key is the index rowid. agent_message_logs has a text key, and SQLite may
// renumber the implicit rowid of such a table in VACUUM (the backup is a
// VACUUM INTO), so the index must not use that rowid.
//
// Triggers on agent_message_logs keep both tables current, including for the
// hard deletes of "clear history" and thread delete. Only prompts and
// finished assistant text are indexed. Tool rows are left out on purpose:
// their titles can hold secrets, which is why the page hides them too.

// agentMessageSearchable is the SQL test for a row that belongs in the
// index; %s is the row's name (NEW in a trigger, an alias in a query).
const agentMessageSearchable = `(%[1]s.content <> '' AND (
	COALESCE(%[1]s.kind, '') IN ('` + OH_MSG_KIND_USER_PROMPT + `', '` + OH_MSG_KIND_ASSISTANT_TEXT + `')
	OR (COALESCE(%[1]s.kind, '') = '' AND %[1]s.role IN ('` + OH_MSG_ROLE_USER + `', '` + OH_MSG_ROLE_ASSISTANT + `'))
))`

func agentMessageSearchableSQL(row string) string {
	return strings.ReplaceAll(agentMessageSearchable, "%[1]s", row)
}

// agentMessageSearchUnindex removes one message from the index.
const agentMessageSearchUnindex = `
	DELETE FROM agent_message_search
		WHERE rowid IN (SELECT id FROM agent_message_search_docs WHERE message_id = %[1]s.id);
	DELETE FROM agent_message_search_docs WHERE message_id = %[1]s.id;`

// MigrateAgentMessageSearch creates the search index and its triggers, and
// indexes messages written before the index existed. It is safe to run at
// every start.
func MigrateAgentMessageSearch(db *gorm.DB) error {
	unindexOld := strings.ReplaceAll(agentMessageSearchUnindex, "%[1]s", "OLD")
	// Reindex clears the row first, so a second insert of one message id
	// (an upsert, say) replaces its entry.
	reindexNew := strings.ReplaceAll(agentMessageSearchUnindex, "%[1]s", "NEW") + `
	INSERT INTO agent_message_search_docs (message_id, agent_config_id)
		SELECT NEW.id, NEW.agent_config_id WHERE ` + agentMessageSearchableSQL("NEW") + `;
	INSERT INTO agent_message_search (rowid, content)
		SELECT id, NEW.content FROM agent_message_search_docs WHERE message_id = NEW.id;`

	statements := []string{
		`CREATE TABLE IF NOT EXISTS agent_message_search_docs (
			id INTEGER PRIMARY KEY,
			message_id TEXT NOT NULL UNIQUE,
			agent_config_id TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS agent_message_search_docs_agent
			ON agent_message_search_docs (agent_config_id)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS agent_message_search
			USING fts5(content, tokenize='trigram', content='', contentless_delete=1)`,
		// Dropped and created again so a changed definition takes effect.
		`DROP TRIGGER IF EXISTS agent_message_search_insert`,
		`CREATE TRIGGER agent_message_search_insert AFTER INSERT ON agent_message_logs
			BEGIN` + reindexNew + `
			END`,
		`DROP TRIGGER IF EXISTS agent_message_search_update`,
		`CREATE TRIGGER agent_message_search_update
			AFTER UPDATE OF content, kind, role, agent_config_id ON agent_message_logs
			BEGIN` + reindexNew + `
			END`,
		`DROP TRIGGER IF EXISTS agent_message_search_delete`,
		`CREATE TRIGGER agent_message_search_delete AFTER DELETE ON agent_message_logs
			BEGIN` + unindexOld + `
			END`,
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, statement := range statements {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		return backfillAgentMessageSearch(tx)
	})
}

// backfillAgentMessageSearch indexes the searchable messages that have no
// index entry. New doc rows get ids above the previous maximum, which is how
// the second statement finds them.
func backfillAgentMessageSearch(tx *gorm.DB) error {
	var maxID int64
	if err := tx.Raw(`SELECT COALESCE(MAX(id), 0) FROM agent_message_search_docs`).Scan(&maxID).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		INSERT INTO agent_message_search_docs (message_id, agent_config_id)
			SELECT m.id, m.agent_config_id FROM agent_message_logs m
			WHERE ` + agentMessageSearchableSQL("m") + `
			AND NOT EXISTS (SELECT 1 FROM agent_message_search_docs d WHERE d.message_id = m.id)
			ORDER BY m.created_at`).Error; err != nil {
		return err
	}
	return tx.Exec(`
		INSERT INTO agent_message_search (rowid, content)
			SELECT d.id, m.content FROM agent_message_search_docs d
			JOIN agent_message_logs m ON m.id = d.message_id
			WHERE d.id > ?`, maxID).Error
}

const (
	// agentSearchMaxQueryRunes bounds the query a user can send.
	agentSearchMaxQueryRunes = 200
	// agentSearchMaxHits bounds the matching messages one search reads.
	agentSearchMaxHits = 200
	// agentSearchMatchesPerThread is how many snippets a thread shows.
	agentSearchMatchesPerThread = 3
	// agentSearchSnippetRunes is the length of a snippet, and
	// agentSearchSnippetLead how much of it comes before the match.
	agentSearchSnippetRunes = 160
	agentSearchSnippetLead  = 50
	// The trigram tokenizer cannot match a term shorter than this.
	agentSearchMinIndexedTermRunes = 3
)

// AgentThreadSearchMatch is one message that matched a search.
type AgentThreadSearchMatch struct {
	MessageID uuid.UUID `json:"message_id"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	Snippet   string    `json:"snippet"`
}

// AgentThreadSearchResult is one thread with messages that matched.
type AgentThreadSearchResult struct {
	ThreadID  uuid.UUID `json:"thread_id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
	// MatchCount counts the matching messages read for this thread; Matches
	// holds the newest few.
	MatchCount int                      `json:"match_count"`
	Matches    []AgentThreadSearchMatch `json:"matches"`
}

// AgentThreadSearchResults is the answer to one search. Truncated means more
// messages matched than the search read, so older matches are missing.
type AgentThreadSearchResults struct {
	Results   []AgentThreadSearchResult `json:"results"`
	Truncated bool                      `json:"truncated"`
}

// AgentSearchTerms splits a search query into its terms. A message matches
// when it contains every term.
func AgentSearchTerms(query string) []string {
	if runes := []rune(query); len(runes) > agentSearchMaxQueryRunes {
		query = string(runes[:agentSearchMaxQueryRunes])
	}
	return strings.Fields(query)
}

// SearchAgentMessages finds the agent's threads whose conversation contains
// every term of query, threads with the newest match first. The caller must
// already have checked that the user may see the agent.
func SearchAgentMessages(db *gorm.DB, orgID, agentID uuid.UUID, query string) (AgentThreadSearchResults, error) {
	out := AgentThreadSearchResults{Results: []AgentThreadSearchResult{}}
	terms := AgentSearchTerms(query)
	if len(terms) == 0 {
		return out, nil
	}

	type hit struct {
		MessageID uuid.UUID
		ThreadID  uuid.UUID
		Role      string
		Content   string
		CreatedAt time.Time
	}
	var hits []hit
	q := agentSearchQuery(db, orgID, agentID, terms).
		Select("m.id AS message_id, m.agent_convo_thread_id AS thread_id, m.role, m.content, m.created_at").
		Order("m.created_at DESC").
		Limit(agentSearchMaxHits + 1)
	if err := q.Scan(&hits).Error; err != nil {
		return out, err
	}
	if len(hits) > agentSearchMaxHits {
		hits = hits[:agentSearchMaxHits]
		out.Truncated = true
	}
	if len(hits) == 0 {
		return out, nil
	}

	byThread := map[uuid.UUID]int{}
	for _, h := range hits {
		i, seen := byThread[h.ThreadID]
		if !seen {
			i = len(out.Results)
			byThread[h.ThreadID] = i
			out.Results = append(out.Results, AgentThreadSearchResult{ThreadID: h.ThreadID})
		}
		r := &out.Results[i]
		r.MatchCount++
		if len(r.Matches) < agentSearchMatchesPerThread {
			r.Matches = append(r.Matches, AgentThreadSearchMatch{
				MessageID: h.MessageID,
				Role:      h.Role,
				CreatedAt: h.CreatedAt,
				Snippet:   agentSearchSnippet(h.Content, terms),
			})
		}
	}

	threadIDs := make([]uuid.UUID, 0, len(out.Results))
	for _, r := range out.Results {
		threadIDs = append(threadIDs, r.ThreadID)
	}
	var threads []AgentConvoThread
	if err := db.
		Where("id IN ?", threadIDs).
		Where("agent_config_id = ?", agentID).
		Find(&threads).Error; err != nil {
		return out, err
	}
	for _, t := range threads {
		r := &out.Results[byThread[t.ID]]
		r.Title = t.Title
		r.UpdatedAt = t.UpdatedAt
	}
	return out, nil
}

// agentSearchQuery selects, as m, the agent's messages that contain every
// term. It uses the index when every term is long enough for it and scans
// the agent's messages otherwise.
func agentSearchQuery(db *gorm.DB, orgID, agentID uuid.UUID, terms []string) *gorm.DB {
	indexed := true
	for _, term := range terms {
		if utf8.RuneCountInString(term) < agentSearchMinIndexedTermRunes {
			indexed = false
		}
	}
	if indexed {
		// Each term is a quoted string, so no character in it is query
		// syntax; a quote inside one is doubled.
		quoted := make([]string, len(terms))
		for i, term := range terms {
			quoted[i] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		}
		return db.
			Table("agent_message_search").
			Joins("JOIN agent_message_search_docs d ON d.id = agent_message_search.rowid").
			Joins("JOIN agent_message_logs m ON m.id = d.message_id").
			Where("agent_message_search MATCH ?", strings.Join(quoted, " ")).
			Where("d.agent_config_id = ?", agentID).
			Where("m.org_id = ?", orgID)
	}

	q := db.
		Table("agent_message_logs m").
		Where("m.agent_config_id = ?", agentID).
		Where("m.org_id = ?", orgID).
		Where(agentMessageSearchableSQL("m"))
	for _, term := range terms {
		q = q.Where(`m.content LIKE ? ESCAPE '\'`, "%"+escapeLike(term)+"%")
	}
	return q
}

// agentSearchSnippet cuts the part of content around the first place a term
// appears, on one line.
func agentSearchSnippet(content string, terms []string) string {
	lower := strings.Map(unicode.ToLower, content)
	at := -1
	for _, term := range terms {
		i := strings.Index(lower, strings.Map(unicode.ToLower, term))
		if i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	// Lowering keeps the number of runes but not of bytes, so the position
	// is carried over as a rune count.
	runes := []rune(content)
	start := 0
	if at > 0 {
		start = max(utf8.RuneCountInString(lower[:at])-agentSearchSnippetLead, 0)
	}
	end := min(start+agentSearchSnippetRunes, len(runes))
	snippet := strings.Join(strings.Fields(string(runes[start:end])), " ")
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += "…"
	}
	return snippet
}
