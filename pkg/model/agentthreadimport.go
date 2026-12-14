package model

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// Importing conversations from another product as threads of an agent.
//
// The browser reads the other product's export and sends the conversations
// in the neutral shape below (see frontend/agent/pages/claudeExport.js), so
// nothing here knows an export format.

// ThreadImportSourceClaude marks a thread imported from a claude.ai export.
const ThreadImportSourceClaude = "claude"

// Limits on one import request. The browser sends an export in batches
// well inside them; they bound what one transaction writes.
const (
	ThreadImportMaxConversations = 50
	ThreadImportMaxMessages      = 5000
	threadImportMaxTitleRunes    = 120
	threadImportMaxKeyBytes      = 200
)

// threadImportMessageSource is the source_metadata of an imported row. The
// thread runner reads its "source" on a pending prompt to decide how to run
// it; an imported row is never pending, and this value names no runner.
const threadImportMessageSource = `{"source":"thread_import"}`

// ErrThreadImportInvalid means the request itself is wrong; its message
// says how, in words fit to show the user.
var ErrThreadImportInvalid = errors.New("invalid import")

// ImportedMessage is one message of a conversation to import.
type ImportedMessage struct {
	// Role is OH_MSG_ROLE_USER or OH_MSG_ROLE_ASSISTANT.
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// ImportedConversation is one conversation to import as a thread. Messages
// are in the order they were said.
type ImportedConversation struct {
	// ExternalID is the conversation's id in the product it came from.
	ExternalID string            `json:"external_id"`
	Title      string            `json:"title"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
	Messages   []ImportedMessage `json:"messages"`
}

// ThreadImportResult counts what one import did. Skipped conversations were
// imported before, or held no text.
type ThreadImportResult struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

func threadImportInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrThreadImportInvalid, fmt.Sprintf(format, args...))
}

// validateThreadImport checks a request before anything is written.
func validateThreadImport(source string, conversations []ImportedConversation) error {
	if source != ThreadImportSourceClaude {
		return threadImportInvalid("unknown source %q", source)
	}
	if len(conversations) > ThreadImportMaxConversations {
		return threadImportInvalid("more than %d conversations in one request", ThreadImportMaxConversations)
	}
	messages := 0
	seen := map[string]bool{}
	for i, c := range conversations {
		if c.ExternalID == "" || len(c.ExternalID) > threadImportMaxKeyBytes {
			return threadImportInvalid("conversation %d has no usable id", i+1)
		}
		if seen[c.ExternalID] {
			return threadImportInvalid("conversation %q is in the request twice", c.ExternalID)
		}
		seen[c.ExternalID] = true
		if c.CreatedAt.IsZero() {
			return threadImportInvalid("conversation %d has no date", i+1)
		}
		messages += len(c.Messages)
		for _, m := range c.Messages {
			if m.Role != OH_MSG_ROLE_USER && m.Role != OH_MSG_ROLE_ASSISTANT {
				return threadImportInvalid("conversation %d has a message with role %q", i+1, m.Role)
			}
			if m.CreatedAt.IsZero() {
				return threadImportInvalid("conversation %d has a message with no date", i+1)
			}
		}
	}
	if messages > ThreadImportMaxMessages {
		return threadImportInvalid("more than %d messages in one request", ThreadImportMaxMessages)
	}
	return nil
}

// ImportAgentThreads adds each conversation to the agent as a thread of
// finished turns. A conversation the agent already has from this source is
// left alone, so sending an export twice, or again after a failure, is safe.
// The caller must already have checked that the user may use the agent.
//
// Nothing here starts a run: every row is written completed, which is what
// keeps the workers that look for pending and running prompts away from it.
func ImportAgentThreads(db *gorm.DB, agent *AgentConfig, userID uuid.UUID, source string, conversations []ImportedConversation) (ThreadImportResult, error) {
	var result ThreadImportResult
	if err := validateThreadImport(source, conversations); err != nil {
		return result, err
	}
	if len(conversations) == 0 {
		return result, nil
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		result = ThreadImportResult{}
		keys := make([]string, len(conversations))
		for i, c := range conversations {
			keys[i] = c.ExternalID
		}
		var existing []string
		if err := tx.Model(&AgentConvoThread{}).
			Where("agent_config_id = ?", agent.ID).
			Where("import_source = ?", source).
			Where("import_key IN ?", keys).
			Pluck("import_key", &existing).Error; err != nil {
			return err
		}
		have := map[string]bool{}
		for _, key := range existing {
			have[key] = true
		}

		for _, c := range conversations {
			rows := importedMessageRows(agent, userID, c)
			if have[c.ExternalID] || len(rows) == 0 {
				result.Skipped++
				continue
			}
			thread := AgentConvoThread{
				ID:                   uuid.New(),
				AgentConfigId:        agent.ID,
				Title:                importedThreadTitle(c, rows),
				ImportSource:         source,
				ImportKey:            c.ExternalID,
				ImportContextPending: true,
				CreatedAt:            c.CreatedAt.UTC(),
				// The thread sorts by when the conversation was last active,
				// not by when it was imported.
				UpdatedAt: rows[len(rows)-1].CreatedAt,
			}
			if err := tx.Create(&thread).Error; err != nil {
				return err
			}
			for i := range rows {
				rows[i].AgentConvoThreadId = thread.ID
			}
			if err := tx.CreateInBatches(rows, 100).Error; err != nil {
				return err
			}
			result.Imported++
		}
		return nil
	})
	return result, err
}

// importedMessageRows turns a conversation's messages into message rows:
// each user message a finished prompt, each assistant message a finished
// reply under the prompt before it. Blank messages are left out.
func importedMessageRows(agent *AgentConfig, userID uuid.UUID, c ImportedConversation) []AgentMessageLog {
	rows := make([]AgentMessageLog, 0, len(c.Messages))
	var prompt *uuid.UUID
	var last time.Time
	for _, m := range c.Messages {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		// Rows of a thread are read in time order, so no two may share a
		// time and none may come before the one it follows.
		at := m.CreatedAt.UTC().Truncate(time.Millisecond)
		if !at.After(last) {
			at = last.Add(time.Millisecond)
		}
		last = at
		row := AgentMessageLog{
			ID:             uuid.New(),
			OrgId:          agent.OrgId,
			UserId:         userID,
			AgentConfigId:  agent.ID,
			Role:           m.Role,
			Content:        content,
			Status:         OH_MSG_STATUS_COMPLETED,
			CreatedAt:      at,
			UpdatedAt:      at,
			CompletedAt:    &at,
			SourceMetadata: datatypes.JSON(threadImportMessageSource),
		}
		if m.Role == OH_MSG_ROLE_USER {
			row.Kind = OH_MSG_KIND_USER_PROMPT
			id := row.ID
			prompt = &id
		} else {
			row.Kind = OH_MSG_KIND_ASSISTANT_TEXT
			row.ParentUserMessageID = prompt
		}
		rows = append(rows, row)
	}
	return rows
}

// importedThreadTitle is the conversation's own title, or the first line of
// its first message when it has none.
func importedThreadTitle(c ImportedConversation, rows []AgentMessageLog) string {
	title := strings.TrimSpace(c.Title)
	if title == "" {
		title = rows[0].Content
	}
	if i := strings.IndexByte(title, '\n'); i >= 0 {
		title = strings.TrimSpace(title[:i])
	}
	if utf8.RuneCountInString(title) > threadImportMaxTitleRunes {
		title = strings.TrimSpace(string([]rune(title)[:threadImportMaxTitleRunes]))
	}
	return title
}
