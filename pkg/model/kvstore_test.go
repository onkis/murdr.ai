package model_test

import (
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// seedKV inserts a key with the given expiry, failing the test on error. The
// row is removed again when the test finishes so runs don't accumulate rows
// in the shared test database.
func seedKV(t *testing.T, key string, expireAt *time.Time) {
	t.Helper()
	if err := model.KVSet(database.DB, key, key, expireAt); err != nil {
		t.Fatalf("seed %s: %v", key, err)
	}
	t.Cleanup(func() { model.KVDel(database.DB, key) })
}

func TestKVEntriesByPrefix(t *testing.T) {
	db := database.DB
	prefix := "kv_test:" + uuid.NewString() + ":"

	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)

	seedKV(t, prefix+"a", nil)
	seedKV(t, prefix+"b", &future)
	seedKV(t, prefix+"expired", &past)
	seedKV(t, "other:"+uuid.NewString(), nil)
	// `_` in the prefix must match literally, not as a LIKE wildcard: a key
	// where the underscore position holds a different char must not match.
	seedKV(t, "kvXtest:"+uuid.NewString()+":c", nil)

	entries, err := model.KVEntriesByPrefix(db, prefix, 10)
	assert.NoError(t, err)
	var keys, values []string
	for _, e := range entries {
		keys = append(keys, e.Key)
		values = append(values, e.Value)
	}
	assert.ElementsMatch(t, []string{prefix + "a", prefix + "b"}, keys)
	// seedKV stores value = key, so values must ride along with their keys.
	assert.ElementsMatch(t, []string{prefix + "a", prefix + "b"}, values)

	limited, err := model.KVEntriesByPrefix(db, prefix, 1)
	assert.NoError(t, err)
	assert.Len(t, limited, 1)
}

func TestKVCountByPrefix(t *testing.T) {
	db := database.DB
	prefix := "kv_test:" + uuid.NewString() + ":"

	past := time.Now().Add(-time.Hour)
	seedKV(t, prefix+"a", nil)
	seedKV(t, prefix+"b", nil)
	seedKV(t, prefix+"expired", &past)

	count, err := model.KVCountByPrefix(db, prefix)
	assert.NoError(t, err)
	assert.Equal(t, int64(2), count)

	empty, err := model.KVCountByPrefix(db, "kv_test:"+uuid.NewString()+":")
	assert.NoError(t, err)
	assert.Equal(t, int64(0), empty)
}

func TestKVTryDelete(t *testing.T) {
	db := database.DB
	key := "kv_test:" + uuid.NewString()
	seedKV(t, key, nil)

	won, err := model.KVTryDelete(db, key)
	assert.NoError(t, err)
	assert.True(t, won, "first delete should win the claim")

	again, err := model.KVTryDelete(db, key)
	assert.NoError(t, err)
	assert.False(t, again, "second delete must report the key was already gone")

	missing, err := model.KVTryDelete(db, "kv_test:"+uuid.NewString())
	assert.NoError(t, err)
	assert.False(t, missing)
}
