package model

import (
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type KVStore struct {
	Key      string     `gorm:"type:string;size:300;primaryKey"`
	Value    string     `gorm:"type:text"`
	ExpireAt *time.Time `gorm:"type:timestamptz"`
}

func KVGet(db *gorm.DB, key string) (KVStore, error) {

	rec := KVStore{}
	// ExpireAt is stored in a `timestamp` (no timezone) column, so its
	// correctness depends on every comparison using the same UTC-normalized
	// clock rather than trusting the process's local timezone.
	now := time.Now().UTC()

	err := db.Where("(key = ? and expire_at > ?) or (key = ? and expire_at is NULL)", key, now, key).First(&rec).Error

	return rec, err
}

func KVSet(db *gorm.DB, key string, value string, expireAt *time.Time) error {

	if len(key) > 300 {
		return fmt.Errorf("key exceeds max length %s", key)
	}

	// Normalize to UTC before it ever reaches the `timestamp` (no timezone)
	// column - see the comment on KVGet's `now`.
	if expireAt != nil {
		utcExpireAt := expireAt.UTC()
		expireAt = &utcExpireAt
	}

	rec := KVStore{
		Key:      key,
		Value:    value,
		ExpireAt: expireAt,
	}

	result := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "expire_at"}),
	}).Create(&rec)

	return result.Error
}

func KVDel(db *gorm.DB, key string) error {
	return db.Where("key = ?", key).Delete(&KVStore{}).Error
}

// kvEscapeLike escapes LIKE metacharacters so a prefix matches literally
// (kv keys routinely contain underscores, which LIKE treats as wildcards).
func kvEscapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// kvByPrefix scopes a query to unexpired keys starting with prefix.
func kvByPrefix(db *gorm.DB, prefix string) *gorm.DB {
	return db.Model(&KVStore{}).
		Where(`key LIKE ? ESCAPE '\'`, kvEscapeLike(prefix)+"%").
		Where("expire_at > ? OR expire_at IS NULL", time.Now().UTC())
}

// KVEntriesByPrefix returns up to limit unexpired entries whose key starts
// with prefix.
func KVEntriesByPrefix(db *gorm.DB, prefix string, limit int) ([]KVStore, error) {
	var entries []KVStore
	err := kvByPrefix(db, prefix).Limit(limit).Find(&entries).Error
	return entries, err
}

// KVCountByPrefix counts the unexpired keys that start with prefix.
func KVCountByPrefix(db *gorm.DB, prefix string) (int64, error) {
	var count int64
	err := kvByPrefix(db, prefix).Count(&count).Error
	return count, err
}

// KVTryDelete deletes key and reports whether this call removed it. Exactly
// one of any set of concurrent callers gets true, so it doubles as an atomic
// claim on the key.
func KVTryDelete(db *gorm.DB, key string) (bool, error) {
	res := db.Where("key = ?", key).Delete(&KVStore{})
	return res.RowsAffected == 1, res.Error
}

func CheckExpire(db *gorm.DB) {
	for {

		res := db.Where("expire_at < ?", time.Now().UTC()).Delete(&KVStore{})

		if res.Error != nil {
			log.Println("problem expiring keys in store", res.Error)
		} else {
			log.Println("Ran Key Expiration Loop")
		}
		// do some job
		// fmt.Println(time.Now().UTC())
		time.Sleep(60 * 1000 * time.Millisecond)
	}
}
