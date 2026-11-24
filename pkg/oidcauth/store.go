package oidcauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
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

type RedisTransactionStore struct {
	client *redis.Client
	prefix string
}

func NewRedisTransactionStore(client *redis.Client) (*RedisTransactionStore, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: Redis client is nil", ErrInvalidConfiguration)
	}
	return &RedisTransactionStore{client: client, prefix: defaultTransactionKeyPrefix}, nil
}

func (store *RedisTransactionStore) Put(ctx context.Context, state string, transaction Transaction, ttl time.Duration) error {
	if state == "" || ttl <= 0 {
		return fmt.Errorf("%w: state and positive TTL are required", ErrInvalidConfiguration)
	}

	encoded, err := json.Marshal(transaction)
	if err != nil {
		return fmt.Errorf("encode OIDC transaction: %w", err)
	}

	created, err := store.client.SetNX(ctx, store.key(state), encoded, ttl).Result()
	if err != nil {
		return fmt.Errorf("store OIDC transaction: %w", err)
	}
	if !created {
		return ErrStateAlreadyExists
	}
	return nil
}

func (store *RedisTransactionStore) Take(ctx context.Context, state string) (Transaction, error) {
	var transaction Transaction
	if state == "" {
		return transaction, ErrInvalidState
	}

	// GETDEL makes callback consumption atomic, so retries and concurrent
	// callbacks cannot reuse an authorization transaction.
	encoded, err := store.client.GetDel(ctx, store.key(state)).Bytes()
	if errors.Is(err, redis.Nil) {
		return transaction, ErrInvalidState
	}
	if err != nil {
		return transaction, fmt.Errorf("consume OIDC transaction: %w", err)
	}
	if err := json.Unmarshal(encoded, &transaction); err != nil {
		return transaction, fmt.Errorf("decode OIDC transaction: %w", err)
	}
	return transaction, nil
}

func (store *RedisTransactionStore) key(state string) string {
	digest := sha256.Sum256([]byte(state))
	return store.prefix + hex.EncodeToString(digest[:])
}
