// Package cache is a small in-memory cache with a time limit on every entry.
// It holds short-lived answers that can always be computed again from the
// database, so it starts empty after a restart and is shared by the whole
// process.
package cache

import (
	"sync"
	"time"
)

// sweepInterval is how often Set removes the expired entries that nobody
// read again.
const sweepInterval = time.Minute

type entry struct {
	value   string
	expires time.Time
}

var (
	mu        sync.Mutex
	entries   = map[string]entry{}
	lastSweep = time.Now()
)

// Get returns the value stored under key, or false when there is none or it
// has expired.
func Get(key string) (string, bool) {
	mu.Lock()
	defer mu.Unlock()
	e, ok := entries[key]
	if !ok {
		return "", false
	}
	if !time.Now().Before(e.expires) {
		delete(entries, key)
		return "", false
	}
	return e.value, true
}

// Exists reports whether Get would find a value under key.
func Exists(key string) bool {
	_, ok := Get(key)
	return ok
}

// Set stores value under key for ttl, replacing any earlier value.
func Set(key, value string, ttl time.Duration) {
	now := time.Now()
	mu.Lock()
	defer mu.Unlock()
	entries[key] = entry{value: value, expires: now.Add(ttl)}
	if now.Sub(lastSweep) >= sweepInterval {
		sweep(now)
	}
}

// Del removes the keys.
func Del(keys ...string) {
	mu.Lock()
	defer mu.Unlock()
	for _, key := range keys {
		delete(entries, key)
	}
}

// Reset empties the cache.
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	entries = map[string]entry{}
	lastSweep = time.Now()
}

// sweep removes every expired entry. The caller holds mu.
func sweep(now time.Time) {
	for key, e := range entries {
		if !now.Before(e.expires) {
			delete(entries, key)
		}
	}
	lastSweep = now
}

// TTL returns how long the value under key has left, or false when there is
// no live value.
func TTL(key string) (time.Duration, bool) {
	mu.Lock()
	defer mu.Unlock()
	e, ok := entries[key]
	if !ok {
		return 0, false
	}
	left := time.Until(e.expires)
	if left <= 0 {
		return 0, false
	}
	return left, true
}
