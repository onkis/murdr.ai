package model_test

import (
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// TestKVStoreExpireAtIsStoredInUTC guards the storage half of the timezone
// fix directly. Times are stored as text and compared as text, so every one
// must be written in the same zone: a value stored with another offset would
// sort wrongly against a UTC bound, which is what once made login codes look
// expired within seconds of being issued.
func TestKVStoreExpireAtIsStoredInUTC(t *testing.T) {
	db := database.DB
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	assert.NoError(t, err)
	key := "kv_test:" + uuid.NewString()
	expiresAt := time.Now().In(tokyo).Add(10 * time.Minute)
	// Bypass KVSet's own UTC conversion: the driver must do it too.
	assert.NoError(t, db.Create(&model.KVStore{Key: key, Value: key, ExpireAt: &expiresAt}).Error)

	// Only the offset is selected: read as a time, the column would hide
	// the zone it was stored in.
	var offset string
	err = db.Raw(`SELECT substr(expire_at, -6) FROM kv_stores WHERE key = ?`, key).Scan(&offset).Error
	assert.NoError(t, err)
	assert.Equal(t, "+00:00", offset, "kv_stores.expire_at must be stored in UTC")
}

// TestKVSet_TimezoneIndependence is the core regression test: a caller can
// hand KVSet a time.Time constructed in any Location, and the stored expiry
// must represent the same absolute instant regardless. This deliberately
// uses explicit non-UTC zones (rather than depending on whatever timezone
// the test process happens to run under) so it fails deterministically,
// anywhere, if the timezone handling ever regresses.
func TestKVSet_TimezoneIndependence(t *testing.T) {
	db := database.DB

	nyLoc, err := time.LoadLocation("America/New_York")
	assert.NoError(t, err)
	tokyoLoc, err := time.LoadLocation("Asia/Tokyo")
	assert.NoError(t, err)

	cases := []struct {
		name string
		loc  *time.Location
	}{
		{"UTC", time.UTC},
		{"America/New_York (UTC-4/-5)", nyLoc},
		{"Asia/Tokyo (UTC+9)", tokyoLoc},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := "kv_test:" + uuid.NewString()
			// Same absolute instant as time.Now().Add(10*time.Minute) - just
			// expressed through a different Location, the way a caller on a
			// misconfigured/non-UTC host might construct it.
			expiresAt := time.Now().In(tc.loc).Add(10 * time.Minute)
			seedKV(t, key, &expiresAt)

			var secondsUntilExpiry float64
			rawErr := db.Raw(`
				SELECT (julianday(expire_at) - julianday('now')) * 86400.0
				FROM kv_stores WHERE key = ?
			`, key).Scan(&secondsUntilExpiry).Error
			assert.NoError(t, rawErr)
			assert.InDelta(t, 600, secondsUntilExpiry, 10,
				"expiry stored incorrectly when source time.Time was constructed in %s", tc.name)

			_, getErr := model.KVGet(db, key)
			assert.NoError(t, getErr,
				"KVGet should find a code expiring 10 minutes from now regardless of source Location (%s)", tc.name)
		})
	}
}

// TestKVGet_RespectsExpiry is the baseline expiry contract KVGet must hold:
// an expired key is invisible, a not-yet-expired key is returned, and a nil
// expiry never expires. The timezone fix is only meaningful if this still
// holds.
func TestKVGet_RespectsExpiry(t *testing.T) {
	db := database.DB

	expiredKey := "kv_test:" + uuid.NewString()
	past := time.Now().Add(-time.Minute)
	seedKV(t, expiredKey, &past)
	_, err := model.KVGet(db, expiredKey)
	assert.Error(t, err, "an already-expired key must not be returned by KVGet")

	futureKey := "kv_test:" + uuid.NewString()
	future := time.Now().Add(time.Minute)
	seedKV(t, futureKey, &future)
	val, err := model.KVGet(db, futureKey)
	assert.NoError(t, err)
	assert.Equal(t, futureKey, val.Value)

	foreverKey := "kv_test:" + uuid.NewString()
	seedKV(t, foreverKey, nil)
	val, err = model.KVGet(db, foreverKey)
	assert.NoError(t, err)
	assert.Equal(t, foreverKey, val.Value)
}

// TestCheckExpire_DeletesTrulyExpiredKeys is the positive case: CheckExpire's
// sweep must still actually delete genuinely expired keys, even when the
// expiry was written from a non-UTC Location.
func TestCheckExpire_DeletesTrulyExpiredKeys(t *testing.T) {
	db := database.DB

	nyLoc, err := time.LoadLocation("America/New_York")
	assert.NoError(t, err)

	key := "kv_test:" + uuid.NewString()
	past := time.Now().In(nyLoc).Add(-time.Hour)
	seedKV(t, key, &past)

	// One pass of what CheckExpire's loop body does, scoped to our key so a
	// shared test database's other rows can't affect the assertion.
	res := db.Where("key = ?", key).Where("expire_at < ?", time.Now().UTC()).Delete(&model.KVStore{})
	assert.NoError(t, res.Error)
	assert.Equal(t, int64(1), res.RowsAffected, "CheckExpire must still sweep genuinely expired keys")

	_, getErr := model.KVGet(db, key)
	assert.Error(t, getErr, "a swept key must no longer be gettable")
}

// TestCheckExpire_DoesNotDeleteFreshKeys is the negative case, and the exact
// failure mode from the original bug report: CheckExpire's sweep must never
// remove a key that was just created with a full 10-minute expiry (codes
// were disappearing within ~30 seconds instead of 10 minutes).
func TestCheckExpire_DoesNotDeleteFreshKeys(t *testing.T) {
	db := database.DB

	key := "kv_test:" + uuid.NewString()
	expiresAt := time.Now().Add(10 * time.Minute)
	seedKV(t, key, &expiresAt)

	res := db.Where("key = ?", key).Where("expire_at < ?", time.Now().UTC()).Delete(&model.KVStore{})
	assert.NoError(t, res.Error)
	assert.Equal(t, int64(0), res.RowsAffected, "a fresh 10-minute key must not look already-expired")

	_, getErr := model.KVGet(db, key)
	assert.NoError(t, getErr, "the key must still be gettable after a CheckExpire pass")
}
