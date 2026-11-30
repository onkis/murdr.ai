package model

import (
	"time"

	"gorm.io/gorm"
)

// Session is one browser session record, written by the session storage in
// pkg/middleware. Data is the encoded session and is opaque here.
type Session struct {
	Key      string `gorm:"primaryKey;size:300"`
	Data     []byte
	ExpireAt *time.Time `gorm:"index"`
}

// DeleteExpiredSessions removes the sessions whose expiry has passed. A
// session without an expiry is kept.
func DeleteExpiredSessions(db *gorm.DB) error {
	return db.Where("expire_at < ?", time.Now().UTC()).Delete(&Session{}).Error
}
