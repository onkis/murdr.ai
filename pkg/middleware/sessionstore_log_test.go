package middleware

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// captureLogger records every statement the database layer would log.
type captureLogger struct {
	level logger.LogLevel
	mu    *sync.Mutex
	lines *[]string
}

func newCaptureLogger() captureLogger {
	return captureLogger{level: logger.Info, mu: &sync.Mutex{}, lines: &[]string{}}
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

func (l captureLogger) logged() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(*l.lines, "\n")
}

// A session id is a bearer credential and the record holds who is signed in.
// The database logger prints the values of slow and failed statements, so the
// session storage must keep its statements out of it.
func TestSessionStorageKeepsStatementsOutOfTheLog(t *testing.T) {
	capture := newCaptureLogger()
	s := NewGormSessionStorage(database.DB.Session(&gorm.Session{Logger: capture}))

	require.NoError(t, s.Set("secret-session-id", []byte("secret-session-data"), time.Hour))
	_, err := s.Get("secret-session-id")
	require.NoError(t, err)
	require.NoError(t, s.Delete("secret-session-id"))

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.GetWithContext(cancelled, "secret-session-id")
	require.Error(t, err, "a failed read must still return its error")

	require.NotContains(t, capture.logged(), "secret-session")
}
