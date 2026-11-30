// Package keylock provides mutual exclusion per string key within this
// process. tiga-bot is one process, so this is enough wherever the code used
// to take a database advisory lock that had to outlive a transaction.
package keylock

import "sync"

type entry struct {
	mu   sync.Mutex
	refs int // holders plus waiters; the entry is deleted at zero
}

var (
	mu    sync.Mutex
	locks = map[string]*entry{}
)

// Lock waits for key and returns the function that releases it. Calling the
// returned function more than once is harmless.
func Lock(key string) (unlock func()) {
	mu.Lock()
	e := locks[key]
	if e == nil {
		e = &entry{}
		locks[key] = e
	}
	e.refs++
	mu.Unlock()

	e.mu.Lock()
	return releaser(key, e)
}

// TryLock takes key only if nobody holds it.
func TryLock(key string) (unlock func(), ok bool) {
	mu.Lock()
	defer mu.Unlock()
	e := locks[key]
	if e == nil {
		e = &entry{}
		locks[key] = e
	}
	if !e.mu.TryLock() {
		if e.refs == 0 {
			delete(locks, key)
		}
		return func() {}, false
	}
	e.refs++
	return releaser(key, e), true
}

func releaser(key string, e *entry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Unlock()
			mu.Lock()
			e.refs--
			if e.refs == 0 {
				delete(locks, key)
			}
			mu.Unlock()
		})
	}
}
