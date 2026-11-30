package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	if _, err := testhelper.InitializeTestDatabase(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestSessionStorageRoundTrip(t *testing.T) {
	s := NewGormSessionStorage(database.DB)
	require.NoError(t, s.Set("k1", []byte{0x00, 0xff, 0x10}, time.Hour))
	got, err := s.Get("k1")
	require.NoError(t, err)
	require.Equal(t, []byte{0x00, 0xff, 0x10}, got)

	require.NoError(t, s.Set("k1", []byte("v2"), time.Hour))
	got, err = s.Get("k1")
	require.NoError(t, err)
	require.Equal(t, []byte("v2"), got)

	require.NoError(t, s.Delete("k1"))
	got, err = s.Get("k1")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestSessionStorageMissingKeyIsNilNil(t *testing.T) {
	got, err := NewGormSessionStorage(database.DB).Get("nope")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestSessionStorageExpiredReadsAsMissing(t *testing.T) {
	past := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, database.DB.Create(&model.Session{Key: "old", Data: []byte("x"), ExpireAt: &past}).Error)

	got, err := NewGormSessionStorage(database.DB).Get("old")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestSessionStorageZeroTTLNeverExpires(t *testing.T) {
	s := NewGormSessionStorage(database.DB)
	require.NoError(t, s.Set("forever", []byte("v"), 0))

	var row model.Session
	require.NoError(t, database.DB.Where("key = ?", "forever").First(&row).Error)
	require.Nil(t, row.ExpireAt)

	got, err := s.Get("forever")
	require.NoError(t, err)
	require.Equal(t, []byte("v"), got)
}

func TestSessionStorageReset(t *testing.T) {
	s := NewGormSessionStorage(database.DB)
	require.NoError(t, s.Set("r1", []byte("v"), time.Hour))
	require.NoError(t, s.Reset())
	got, err := s.Get("r1")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestDeleteExpiredSessions(t *testing.T) {
	require.NoError(t, database.DB.Where("1 = 1").Delete(&model.Session{}).Error)
	past := time.Now().UTC().Add(-time.Minute)
	future := time.Now().UTC().Add(time.Hour)
	rows := []model.Session{
		{Key: "expired", Data: []byte("a"), ExpireAt: &past},
		{Key: "live", Data: []byte("b"), ExpireAt: &future},
		{Key: "no-expiry", Data: []byte("c")},
	}
	require.NoError(t, database.DB.Create(&rows).Error)

	require.NoError(t, model.DeleteExpiredSessions(database.DB))

	var keys []string
	require.NoError(t, database.DB.Model(&model.Session{}).Order("key").Pluck("key", &keys).Error)
	require.Equal(t, []string{"live", "no-expiry"}, keys)
}

// failingStorage is a session storage whose backing database is down.
type failingStorage struct{}

var errStorageDown = errors.New("db down")

func (failingStorage) Get(string) ([]byte, error) { return nil, errStorageDown }
func (failingStorage) GetWithContext(context.Context, string) ([]byte, error) {
	return nil, errStorageDown
}
func (failingStorage) Set(string, []byte, time.Duration) error { return errStorageDown }
func (failingStorage) SetWithContext(context.Context, string, []byte, time.Duration) error {
	return errStorageDown
}
func (failingStorage) Delete(string) error                             { return errStorageDown }
func (failingStorage) DeleteWithContext(context.Context, string) error { return errStorageDown }
func (failingStorage) Reset() error                                    { return errStorageDown }
func (failingStorage) ResetWithContext(context.Context) error          { return errStorageDown }
func (failingStorage) Close() error                                    { return nil }

// A database error while loading a session must fail that one request, not
// end the process: the process also runs every background worker.
func TestGetSessionReturnsErrorWhenStorageFails(t *testing.T) {
	prev := SessionStore
	SessionStore = session.NewStore(session.Config{
		Storage:   failingStorage{},
		Extractor: extractors.FromCookie(SessionCookieName),
	})
	t.Cleanup(func() { SessionStore = prev })

	var gotErr error
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		sess, err := GetSession(c)
		gotErr = err
		if err != nil {
			return err
		}
		sess.Release()
		return c.SendString("ok")
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "0195e9c1-5b6a-7c3e-9d2f-1a2b3c4d5e6f"})
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	require.Error(t, gotErr)
	require.Equal(t, fiber.StatusInternalServerError, res.StatusCode)
}
