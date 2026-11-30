package agentruntime

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sync"

	"github.com/google/uuid"
)

// logf calls log.Printf only when RUN_ENV == "DEV". Thus, logf does not write production logs.
func logf(format string, args ...any) {
	if os.Getenv("RUN_ENV") == "DEV" {
		log.Printf(format, args...)
	}
}

// eventBufferSize is how many events one subscriber can fall behind by before
// the bus starts dropping its events.
const eventBufferSize = 256

type eventSubscriber struct {
	events chan string
}

// eventBus sends thread events to the SSE subscribers in this process. A run
// publishes every new message-log row id to its thread, and its streamed
// assistant text as a DeltaEvent.
//
// Delivery is best effort. A subscriber whose buffer is full loses the event:
// a publisher never waits. A lost row id is found again by the subscriber's
// catch-up query, and a lost delta costs only a moment of live display.
var eventBus = struct {
	mu      sync.Mutex
	threads map[uuid.UUID]map[*eventSubscriber]struct{}
}{threads: map[uuid.UUID]map[*eventSubscriber]struct{}{}}

func publishPayload(threadID uuid.UUID, payload string) {
	// The send happens under the lock, so it cannot race the close in cancel.
	eventBus.mu.Lock()
	defer eventBus.mu.Unlock()
	for sub := range eventBus.threads[threadID] {
		select {
		case sub.events <- payload:
		default:
			logf("agentruntime eventbus: subscriber of thread %s is behind, event dropped", threadID)
		}
	}
}

// PublishEvent sends a new message-log row id to the thread's subscribers.
// The row already exists in the database, and clients get it from /messages
// after they reconnect.
func PublishEvent(_ context.Context, threadID, rowID uuid.UUID) {
	publishPayload(threadID, rowID.String())
}

// SubscribeEvents returns the thread's events: each one is a row id, or the
// JSON of a DeltaEvent (see IsDeltaPayload). The caller must call cancel after
// use; cancel closes the channel and may be called more than once.
func SubscribeEvents(threadID uuid.UUID) (events <-chan string, cancel func()) {
	sub := &eventSubscriber{events: make(chan string, eventBufferSize)}

	eventBus.mu.Lock()
	subs := eventBus.threads[threadID]
	if subs == nil {
		subs = map[*eventSubscriber]struct{}{}
		eventBus.threads[threadID] = subs
	}
	subs[sub] = struct{}{}
	eventBus.mu.Unlock()

	var once sync.Once
	cancel = func() {
		once.Do(func() {
			eventBus.mu.Lock()
			defer eventBus.mu.Unlock()
			delete(eventBus.threads[threadID], sub)
			if len(eventBus.threads[threadID]) == 0 {
				delete(eventBus.threads, threadID)
			}
			close(sub.events)
		})
	}
	return sub.events, cancel
}

// DeltaEvent is assistant text that streams before its row is stored.
// It travels on the thread event bus as JSON; a row id is a bare UUID, so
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

// IsDeltaPayload reports whether a thread event payload is a
// DeltaEvent rather than a row id.
func IsDeltaPayload(payload string) bool {
	return len(payload) > 0 && payload[0] == '{'
}

// PublishDelta sends streamed assistant text to the thread's subscribers.
// A delta is never stored: the assistant_text row that follows carries the
// whole text, so a lost delta costs only a moment of live display.
func PublishDelta(_ context.Context, threadID uuid.UUID, ev DeltaEvent) {
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	publishPayload(threadID, string(body))
}
