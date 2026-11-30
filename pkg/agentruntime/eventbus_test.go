package agentruntime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func receiveEvent(t *testing.T, events <-chan string) string {
	t.Helper()
	select {
	case payload, ok := <-events:
		require.True(t, ok, "event channel closed")
		return payload
	case <-time.After(time.Second):
		t.Fatal("no event within 1s")
		return ""
	}
}

func requireNoEvent(t *testing.T, events <-chan string) {
	t.Helper()
	select {
	case payload := <-events:
		t.Fatalf("unexpected event %q", payload)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestBusDeliversRowIDsAndDeltas(t *testing.T) {
	ctx := context.Background()
	threadID, rowID := uuid.New(), uuid.New()
	events, cancel := SubscribeEvents(threadID)
	defer cancel()

	PublishEvent(ctx, threadID, rowID)
	payload := receiveEvent(t, events)
	require.Equal(t, rowID.String(), payload)
	require.False(t, IsDeltaPayload(payload))

	want := DeltaEvent{ParentID: uuid.New(), Seq: 3, Text: "hello"}
	PublishDelta(ctx, threadID, want)
	payload = receiveEvent(t, events)
	require.True(t, IsDeltaPayload(payload))
	var got DeltaEvent
	require.NoError(t, json.Unmarshal([]byte(payload), &got))
	require.Equal(t, want, got)
}

func TestBusIsPerThread(t *testing.T) {
	events, cancel := SubscribeEvents(uuid.New())
	defer cancel()
	PublishEvent(context.Background(), uuid.New(), uuid.New())
	requireNoEvent(t, events)
}

func TestBusFanOut(t *testing.T) {
	threadID, rowID := uuid.New(), uuid.New()
	first, cancelFirst := SubscribeEvents(threadID)
	defer cancelFirst()
	second, cancelSecond := SubscribeEvents(threadID)
	defer cancelSecond()

	PublishEvent(context.Background(), threadID, rowID)
	require.Equal(t, rowID.String(), receiveEvent(t, first))
	require.Equal(t, rowID.String(), receiveEvent(t, second))
}

// A browser that stops reading must not hold up the run that publishes.
func TestBusSlowSubscriberDoesNotBlock(t *testing.T) {
	ctx := context.Background()
	threadID := uuid.New()
	_, cancelStalled := SubscribeEvents(threadID) // never read
	defer cancelStalled()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			PublishEvent(ctx, threadID, uuid.New())
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publishing blocked on a subscriber that does not read")
	}

	reading, cancelReading := SubscribeEvents(threadID)
	defer cancelReading()
	rowID := uuid.New()
	PublishEvent(ctx, threadID, rowID)
	require.Equal(t, rowID.String(), receiveEvent(t, reading))
}

func TestBusCancelIsIdempotent(t *testing.T) {
	threadID := uuid.New()
	events, cancel := SubscribeEvents(threadID)
	cancel()
	cancel()

	PublishEvent(context.Background(), threadID, uuid.New())
	PublishDelta(context.Background(), threadID, DeltaEvent{Seq: 1, Text: "x"})

	_, open := <-events
	require.False(t, open, "channel must be closed after cancel")

	eventBus.mu.Lock()
	_, tracked := eventBus.threads[threadID]
	eventBus.mu.Unlock()
	require.False(t, tracked, "a thread with no subscribers must not be kept")
}

func TestBusNoSubscribersIsNoop(t *testing.T) {
	PublishEvent(context.Background(), uuid.New(), uuid.New())
	PublishDelta(context.Background(), uuid.New(), DeltaEvent{Seq: 1, Text: "x"})
}
