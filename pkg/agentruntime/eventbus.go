package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"

	"tiga-bot/pkg/database"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// logf calls log.Printf only when RUN_ENV == "DEV". Thus, logf does not write production logs.
func logf(format string, args ...any) {
	if os.Getenv("RUN_ENV") == "DEV" {
		log.Printf(format, args...)
	}
}

// The event bus uses this channel name:
//
//	openhands:thread:<thread_id>:events
//
// Each run uses PUBLISH to send every new message-log row id to this channel.
// Thread SSE subscribers use SUBSCRIBE and get each row by id.
// A run also sends streamed assistant text here as a DeltaEvent.
func eventsChannel(threadID uuid.UUID) string {
	return "openhands:thread:" + threadID.String() + ":events"
}

// PublishEvent sends a new message-log row id to the thread event channel.
// It logs but does not return a publish failure.
// The row already exists in postgres, and clients get it from /messages after they reconnect.
func PublishEvent(ctx context.Context, threadID, rowID uuid.UUID) {
	if database.REDIS == nil {
		return
	}
	if err := database.REDIS.Publish(ctx, eventsChannel(threadID), rowID.String()).Err(); err != nil {
		logf("agentruntime eventbus: publish event %s/%s: %v", threadID, rowID, err)
	}
}

// SubscribeEvents returns a *redis.PubSub that provides new row ids.
// The caller must Close the PubSub after use.
// The returned ReceiveMessage stream sends each row id as a string in Payload.
func SubscribeEvents(ctx context.Context, threadID uuid.UUID) (*redis.PubSub, error) {
	if database.REDIS == nil {
		return nil, errors.New("redis not initialized")
	}
	sub := database.REDIS.Subscribe(ctx, eventsChannel(threadID))
	// Receive() removes the subscription confirmation.
	// Thus, the first ReceiveMessage call gets a published message instead of a "subscribe" confirmation.
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return nil, err
	}
	return sub, nil
}

// DeltaEvent is assistant text that streams before its row is stored.
// It travels on the thread event channel as JSON; a row id is a bare UUID, so
// a subscriber tells the two apart by the first byte.
type DeltaEvent struct {
	// ParentID is the user_prompt row of the run that produces the text.
	ParentID uuid.UUID `json:"parent_user_message_id"`
	// Seq counts the deltas of one run from 1. A subscriber that joins mid-run
	// sees a gap and knows that it is missing the start of the text.
	Seq int64 `json:"seq"`
	// Text is the new text to append.
	Text string `json:"text"`
}

// IsDeltaPayload reports whether a thread event channel payload is a
// DeltaEvent rather than a row id.
func IsDeltaPayload(payload string) bool {
	return len(payload) > 0 && payload[0] == '{'
}

// PublishDelta sends streamed assistant text to the thread event channel.
// A delta is never stored: the assistant_text row that follows carries the
// whole text, so a lost delta costs only a moment of live display.
func PublishDelta(ctx context.Context, threadID uuid.UUID, ev DeltaEvent) {
	if database.REDIS == nil {
		return
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if err := database.REDIS.Publish(ctx, eventsChannel(threadID), body).Err(); err != nil {
		logf("agentruntime eventbus: publish delta %s: %v", threadID, err)
	}
}
