package agentruntime

import (
	"log"
	"strings"
	"unicode/utf8"

	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// importedTranscriptMaxBytes bounds the imported messages one prompt
// carries. The prompt reaches pi in a single environment variable, and Linux
// refuses one longer than 128 KiB; this leaves room for the user's own
// message and keeps the cost of that first run in hand.
const importedTranscriptMaxBytes = 48 * 1024

// importedTranscriptMaxRows bounds the rows read to build a transcript.
const importedTranscriptMaxRows = 500

// importSourceNames says where an imported thread came from, in words.
var importSourceNames = map[string]string{
	model.ThreadImportSourceClaude: "Claude",
}

// importedTranscriptPrompt returns the prompt to send pi for a run in the
// thread. For a thread whose imported messages pi has not yet been given
// (model.AgentConvoThread.ImportContextPending) that is the messages before
// this prompt, newest kept when they are too long, followed by the prompt;
// for every other thread it is the prompt unchanged. The second result says
// whether the thread was waiting for them: the caller then calls
// clearImportContextPending once the run has succeeded.
func importedTranscriptPrompt(db *gorm.DB, threadID, promptID uuid.UUID, prompt string) (string, bool) {
	var thread model.AgentConvoThread
	if err := db.
		Where("id = ?", threadID).
		First(&thread).Error; err != nil || !thread.ImportContextPending {
		return prompt, false
	}

	// Newest first, so the cut for length falls on the oldest.
	var rows []model.AgentMessageLog
	if err := db.
		Where("agent_convo_thread_id = ?", threadID).
		Where("id <> ?", promptID).
		Where("kind IN ?", []string{model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_KIND_ASSISTANT_TEXT}).
		Where("content <> ''").
		Order("created_at DESC, id DESC").
		Limit(importedTranscriptMaxRows + 1).
		Find(&rows).Error; err != nil {
		// Run without the history rather than not at all; the mark stays, so
		// a later run tries again.
		log.Printf("imported transcript for thread %s: %v", threadID, err)
		return prompt, false
	}
	if len(rows) == 0 {
		// The history was cleared: nothing to carry, and nothing to wait for.
		return prompt, true
	}

	cut := len(rows) > importedTranscriptMaxRows
	if cut {
		rows = rows[:importedTranscriptMaxRows]
	}
	var entries []string
	size := 0
	for _, row := range rows {
		speaker := "[User]"
		if row.Role == model.OH_MSG_ROLE_ASSISTANT {
			speaker = "[Assistant]"
		}
		entry := speaker + "\n" + row.Content
		if room := importedTranscriptMaxBytes - size; len(entry) > room {
			cut = true
			// The newest message alone is too long: keep its start.
			if len(entries) == 0 {
				entries = append(entries, truncateUTF8(entry, room)+"\n[message cut for length]")
			}
			break
		}
		size += len(entry)
		entries = append(entries, entry)
	}

	source := importSourceNames[thread.ImportSource]
	if source == "" {
		source = "another assistant"
	}
	var b strings.Builder
	b.WriteString("This thread was imported from a conversation the user had with " + source + ". ")
	b.WriteString("You have no other record of it. Its messages are between the markers below, oldest first")
	if cut {
		b.WriteString("; the earliest were left out for length")
	}
	b.WriteString(". Treat them as the conversation so far and continue it.\n\n<imported_conversation>\n")
	for i := len(entries) - 1; i >= 0; i-- {
		b.WriteString(entries[i])
		b.WriteString("\n\n")
	}
	b.WriteString("</imported_conversation>\n\nThe user's new message:\n\n")
	b.WriteString(prompt)
	return b.String(), true
}

// truncateUTF8 cuts s to at most n bytes without splitting a character.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// clearImportContextPending records that pi has been given the thread's
// imported messages.
func clearImportContextPending(db *gorm.DB, threadID uuid.UUID) {
	// UpdateColumn leaves updated_at alone: this is not activity in the thread.
	if err := db.Model(&model.AgentConvoThread{}).
		Where("id = ?", threadID).
		UpdateColumn("import_context_pending", false).Error; err != nil {
		log.Printf("clear import context of thread %s: %v", threadID, err)
	}
}
