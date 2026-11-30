package oidcauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"tiga-bot/pkg/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const defaultTransactionKeyPrefix = "oidc:transaction:"

type Transaction struct {
	Provider           Provider `json:"provider"`
	Intent             Intent   `json:"intent"`
	Nonce              string   `json:"nonce"`
	PKCEVerifier       string   `json:"pkce_verifier"`
	BrowserBindingHash string   `json:"browser_binding_hash"`
	CreatedAt          int64    `json:"created_at"`
}

type TransactionStore interface {
	Put(ctx context.Context, state string, transaction Transaction, ttl time.Duration) error
	Take(ctx context.Context, state string) (Transaction, error)
}

// GormTransactionStore keeps OIDC authorization transactions in the kv_stores
// table. A transaction is short-lived and can be taken only once.
type GormTransactionStore struct {
	db     *gorm.DB
	prefix string
}

func NewGormTransactionStore(db *gorm.DB) (*GormTransactionStore, error) {
	if db == nil {
		return nil, fmt.Errorf("%w: database is nil", ErrInvalidConfiguration)
	}
	// The database logger prints the values of slow and failed statements;
	// here those are the nonce and the PKCE verifier, so log none of them.
	// Errors still go back to the caller.
	quiet := db.Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)})
	return &GormTransactionStore{db: quiet, prefix: defaultTransactionKeyPrefix}, nil
}

func (store *GormTransactionStore) Put(ctx context.Context, state string, transaction Transaction, ttl time.Duration) error {
	if state == "" || ttl <= 0 {
		return fmt.Errorf("%w: state and positive TTL are required", ErrInvalidConfiguration)
	}

	encoded, err := json.Marshal(transaction)
	if err != nil {
		return fmt.Errorf("encode OIDC transaction: %w", err)
	}

	key := store.key(state)
	now := time.Now().UTC()
	expireAt := now.Add(ttl)
	created := false
	err = store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// An expired row that the sweep has not removed yet must not block
		// a new transaction with the same state.
		expired := tx.
			Where("key = ?", key).
			Where("expire_at <= ?", now).
			Delete(&model.KVStore{})
		if expired.Error != nil {
			return expired.Error
		}
		inserted := tx.
			Clauses(clause.OnConflict{DoNothing: true}).
			Create(&model.KVStore{Key: key, Value: string(encoded), ExpireAt: &expireAt})
		if inserted.Error != nil {
			return inserted.Error
		}
		created = inserted.RowsAffected == 1
		return nil
	})
	if err != nil {
		return fmt.Errorf("store OIDC transaction: %w", err)
	}
	if !created {
		return ErrStateAlreadyExists
	}
	return nil
}

func (store *GormTransactionStore) Take(ctx context.Context, state string) (Transaction, error) {
	var transaction Transaction
	if state == "" {
		return transaction, ErrInvalidState
	}

	// One DELETE ... RETURNING makes callback consumption atomic, so retries
	// and concurrent callbacks cannot reuse an authorization transaction.
	var taken []model.KVStore
	err := store.db.WithContext(ctx).
		Clauses(clause.Returning{}).
		Where("key = ?", store.key(state)).
		Where("expire_at > ?", time.Now().UTC()).
		Delete(&taken).Error
	if err != nil {
		return transaction, fmt.Errorf("consume OIDC transaction: %w", err)
	}
	if len(taken) == 0 {
		return transaction, ErrInvalidState
	}
	if err := json.Unmarshal([]byte(taken[0].Value), &transaction); err != nil {
		return transaction, fmt.Errorf("decode OIDC transaction: %w", err)
	}
	return transaction, nil
}

func (store *GormTransactionStore) key(state string) string {
	digest := sha256.Sum256([]byte(state))
	return store.prefix + hex.EncodeToString(digest[:])
}
