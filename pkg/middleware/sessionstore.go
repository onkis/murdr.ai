package middleware

import (
	"context"
	"errors"
	"time"

	"tiga-bot/pkg/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// GormSessionStorage keeps Fiber session records in the sessions table, so a
// session outlives a restart. It implements fiber.Storage.
//
// Expiry is compared in UTC on every read; model.DeleteExpiredSessions only
// reclaims the space.
type GormSessionStorage struct {
	db *gorm.DB
}

// NewGormSessionStorage returns a storage on db that logs none of its
// statements. The database logger prints the values of slow and failed
// statements, and here those are session ids (bearer credentials) and session
// contents. Errors still go back to the caller.
func NewGormSessionStorage(db *gorm.DB) *GormSessionStorage {
	return &GormSessionStorage{db: db.Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)})}
}

func (s *GormSessionStorage) Get(key string) ([]byte, error) {
	return s.GetWithContext(context.Background(), key)
}

// GetWithContext returns nil, nil for a key that is missing or expired.
func (s *GormSessionStorage) GetWithContext(ctx context.Context, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	var row model.Session
	err := s.db.WithContext(ctx).
		Where("key = ?", key).
		Where("expire_at IS NULL OR expire_at > ?", time.Now().UTC()).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.Data, nil
}

func (s *GormSessionStorage) Set(key string, val []byte, exp time.Duration) error {
	return s.SetWithContext(context.Background(), key, val, exp)
}

// SetWithContext stores val under key. An exp of zero means no expiry.
func (s *GormSessionStorage) SetWithContext(ctx context.Context, key string, val []byte, exp time.Duration) error {
	if key == "" || len(val) == 0 {
		return nil
	}
	row := model.Session{Key: key, Data: val}
	if exp > 0 {
		expireAt := time.Now().UTC().Add(exp)
		row.ExpireAt = &expireAt
	}
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"data", "expire_at"}),
	}).Create(&row).Error
}

func (s *GormSessionStorage) Delete(key string) error {
	return s.DeleteWithContext(context.Background(), key)
}

func (s *GormSessionStorage) DeleteWithContext(ctx context.Context, key string) error {
	if key == "" {
		return nil
	}
	return s.db.WithContext(ctx).Where("key = ?", key).Delete(&model.Session{}).Error
}

func (s *GormSessionStorage) Reset() error {
	return s.ResetWithContext(context.Background())
}

// ResetWithContext deletes every session.
func (s *GormSessionStorage) ResetWithContext(ctx context.Context) error {
	return s.db.WithContext(ctx).Where("1 = 1").Delete(&model.Session{}).Error
}

// Close does nothing: the connection pool belongs to the application.
func (s *GormSessionStorage) Close() error {
	return nil
}
