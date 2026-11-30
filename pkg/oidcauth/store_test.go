package oidcauth

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMain(m *testing.M) {
	if _, err := testhelper.InitializeTestDatabase(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func newTestGormStore(t *testing.T) *GormTransactionStore {
	t.Helper()
	store, err := NewGormTransactionStore(database.DB)
	require.NoError(t, err)
	return store
}

func TestNewGormTransactionStoreRejectsNilDB(t *testing.T) {
	_, err := NewGormTransactionStore(nil)
	require.ErrorIs(t, err, ErrInvalidConfiguration)
}

func TestGormTransactionStorePutTake(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	want := Transaction{Provider: "google", Intent: "login", Nonce: "n", PKCEVerifier: "v", BrowserBindingHash: "h", CreatedAt: 42}

	require.NoError(t, store.Put(ctx, "state-put-take", want, time.Minute))

	got, err := store.Take(ctx, "state-put-take")
	require.NoError(t, err)
	require.Equal(t, want, got)

	_, err = store.Take(ctx, "state-put-take")
	require.ErrorIs(t, err, ErrInvalidState)
}

func TestGormTransactionStorePutDuplicate(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	require.NoError(t, store.Put(ctx, "state-dup", Transaction{Nonce: "first"}, time.Minute))
	require.ErrorIs(t, store.Put(ctx, "state-dup", Transaction{Nonce: "second"}, time.Minute), ErrStateAlreadyExists)

	got, err := store.Take(ctx, "state-dup")
	require.NoError(t, err)
	require.Equal(t, "first", got.Nonce)
}

func TestGormTransactionStoreRejectsEmptyStateOrTTL(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	require.ErrorIs(t, store.Put(ctx, "", Transaction{}, time.Minute), ErrInvalidConfiguration)
	require.ErrorIs(t, store.Put(ctx, "state-ttl", Transaction{}, 0), ErrInvalidConfiguration)
	_, err := store.Take(ctx, "")
	require.ErrorIs(t, err, ErrInvalidState)
}

func TestGormTransactionStoreExpiredIsInvalid(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	require.NoError(t, store.Put(ctx, "state-expired", Transaction{}, time.Millisecond))
	time.Sleep(20 * time.Millisecond)
	_, err := store.Take(ctx, "state-expired")
	require.ErrorIs(t, err, ErrInvalidState)
}

func TestGormTransactionStorePutReplacesExpired(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, database.DB.Create(&model.KVStore{Key: store.key("state-stale"), Value: `{"nonce":"stale"}`, ExpireAt: &past}).Error)

	require.NoError(t, store.Put(ctx, "state-stale", Transaction{Nonce: "fresh"}, time.Minute))

	got, err := store.Take(ctx, "state-stale")
	require.NoError(t, err)
	require.Equal(t, "fresh", got.Nonce)
}

// Two callbacks that arrive together with one state must not both succeed.
func TestGormTransactionStoreTakeIsSingleUse(t *testing.T) {
	store := newTestGormStore(t)
	ctx := context.Background()
	require.NoError(t, store.Put(ctx, "state-race", Transaction{Nonce: "n"}, time.Minute))

	const callers = 20
	var wg sync.WaitGroup
	results := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.Take(ctx, "state-race")
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	succeeded, invalid := 0, 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrInvalidState):
			invalid++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, succeeded)
	require.Equal(t, callers-1, invalid)
}

type captureLogger struct {
	level logger.LogLevel
	mu    *sync.Mutex
	lines *[]string
}

func (l captureLogger) LogMode(level logger.LogLevel) logger.Interface {
	l.level = level
	return l
}
func (l captureLogger) Info(context.Context, string, ...any)  {}
func (l captureLogger) Warn(context.Context, string, ...any)  {}
func (l captureLogger) Error(context.Context, string, ...any) {}
func (l captureLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	if l.level <= logger.Silent {
		return
	}
	sql, _ := fc()
	l.mu.Lock()
	*l.lines = append(*l.lines, sql)
	l.mu.Unlock()
}

// The nonce and the PKCE verifier must not reach the database logger, which
// prints the values of slow and failed statements.
func TestGormTransactionStoreKeepsStatementsOutOfTheLog(t *testing.T) {
	capture := captureLogger{level: logger.Info, mu: &sync.Mutex{}, lines: &[]string{}}
	store, err := NewGormTransactionStore(database.DB.Session(&gorm.Session{Logger: capture}))
	require.NoError(t, err)
	ctx := context.Background()

	require.NoError(t, store.Put(ctx, "state-logged", Transaction{Nonce: "secret-nonce", PKCEVerifier: "secret-verifier"}, time.Minute))
	_, err = store.Take(ctx, "state-logged")
	require.NoError(t, err)

	capture.mu.Lock()
	logged := strings.Join(*capture.lines, "\n")
	capture.mu.Unlock()
	require.NotContains(t, logged, "secret-")
	require.NotContains(t, logged, "oidc:transaction:")
}
