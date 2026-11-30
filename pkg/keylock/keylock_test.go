package keylock

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLockExcludesSameKey(t *testing.T) {
	unlock := Lock("a")
	got := make(chan struct{})
	go func() {
		u := Lock("a")
		close(got)
		u()
	}()
	select {
	case <-got:
		t.Fatal("second Lock returned while the first was held")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("second Lock never returned after unlock")
	}
}

func TestDifferentKeysDoNotBlock(t *testing.T) {
	unlockA := Lock("a")
	defer unlockA()
	done := make(chan struct{})
	go func() { Lock("b")(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Lock on another key blocked")
	}
}

func TestTryLock(t *testing.T) {
	unlock := Lock("a")
	_, ok := TryLock("a")
	assert.False(t, ok)
	unlock()
	u, ok := TryLock("a")
	require.True(t, ok)
	_, ok = TryLock("a")
	assert.False(t, ok)
	u()
}

func TestUnlockIsIdempotentAndEntriesAreFreed(t *testing.T) {
	u := Lock("a")
	u()
	u() // a second call must not release someone else's hold
	u2 := Lock("a")
	_, ok := TryLock("a")
	assert.False(t, ok)
	u2()

	var wg sync.WaitGroup
	counter := 0
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer Lock("counter")()
			counter++
		}()
	}
	wg.Wait()
	assert.Equal(t, 50, counter)

	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, locks, "unused keys must not accumulate")
}
