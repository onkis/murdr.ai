package cache

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCacheSetGetDel(t *testing.T) {
	Reset()
	Set("k", "v", time.Minute)
	got, ok := Get("k")
	require.True(t, ok)
	require.Equal(t, "v", got)
	require.True(t, Exists("k"))

	Del("k", "never-set")
	got, ok = Get("k")
	require.False(t, ok)
	require.Equal(t, "", got)
	require.False(t, Exists("k"))
}

func TestCacheExpires(t *testing.T) {
	Reset()
	Set("k", "v", 10*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	_, ok := Get("k")
	require.False(t, ok)
	require.False(t, Exists("k"))
}

func TestCacheOverwriteResetsTTL(t *testing.T) {
	Reset()
	Set("k", "old", 20*time.Millisecond)
	Set("k", "new", time.Minute)
	time.Sleep(40 * time.Millisecond)
	got, ok := Get("k")
	require.True(t, ok)
	require.Equal(t, "new", got)
}

func TestCacheReset(t *testing.T) {
	Set("k", "v", time.Minute)
	Reset()
	require.False(t, Exists("k"))
}

// Keys that nobody reads again (old api keys, old tokens) must not stay
// forever on a long-running instance.
func TestCacheSweepsExpiredEntries(t *testing.T) {
	Reset()
	for i := 0; i < 1000; i++ {
		Set(fmt.Sprintf("short-%d", i), "v", time.Millisecond)
	}
	Set("long", "v", time.Minute)
	time.Sleep(5 * time.Millisecond)

	mu.Lock()
	sweep(time.Now())
	remaining := len(entries)
	mu.Unlock()
	require.Equal(t, 1, remaining)
	require.True(t, Exists("long"))
}

func TestCacheSetSweepsWhenDue(t *testing.T) {
	Reset()
	Set("short", "v", time.Millisecond)
	time.Sleep(5 * time.Millisecond)

	mu.Lock()
	lastSweep = time.Now().Add(-2 * sweepInterval)
	mu.Unlock()
	Set("other", "v", time.Minute)

	mu.Lock()
	_, kept := entries["short"]
	mu.Unlock()
	require.False(t, kept)
}

func TestCacheConcurrentUse(t *testing.T) {
	Reset()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("k-%d", i%5)
			for j := 0; j < 200; j++ {
				Set(key, "v", time.Minute)
				Get(key)
				Exists(key)
				Del(key)
			}
		}(i)
	}
	wg.Wait()
}

func TestKeys(t *testing.T) {
	org := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	user := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	require.Equal(t, "agent-is-under-limit::11111111-1111-1111-1111-111111111111", AgentIsUnderLimit(org))
	require.Equal(t, "user-is-under-limit::11111111-1111-1111-1111-111111111111::22222222-2222-2222-2222-222222222222", UserIsUnderLimit(org, user))
	require.Equal(t, "live-role::11111111-1111-1111-1111-111111111111::22222222-2222-2222-2222-222222222222", LiveRole(org, user))
}

func TestCacheTTL(t *testing.T) {
	Reset()
	_, ok := TTL("missing")
	require.False(t, ok)

	Set("k", "v", time.Minute)
	ttl, ok := TTL("k")
	require.True(t, ok)
	require.Greater(t, ttl, 50*time.Second)
	require.LessOrEqual(t, ttl, time.Minute)

	Set("gone", "v", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	_, ok = TTL("gone")
	require.False(t, ok)
}
