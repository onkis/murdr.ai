package database

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	msqlite "modernc.org/sqlite" // pure-Go driver, registered as "sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// maxOpenConns is small on purpose. SQLite has one writer at a time; a few
// connections let readers run beside it. It is not 1, so that a statement run
// on DB from inside an open transaction fails after the busy timeout instead
// of hanging for ever.
const maxOpenConns = 8

// busyTimeoutMS is how long a statement waits for the write lock.
var busyTimeoutMS = 10000

// DataDir returns the directory that holds everything the server stores,
// $MURDR_DATA_DIR (falling back to legacy $TIGA_DATA_DIR, or ./data by
// default), without creating anything.
func DataDir() string {
	dir := strings.TrimSpace(os.Getenv("MURDR_DATA_DIR"))
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv("TIGA_DATA_DIR"))
	}
	if dir == "" {
		dir = "data"
	}
	return dir
}

// DataFilePath returns the path of the database file, $MURDR_DATA_DIR/murdr.db
// (./data by default), without creating anything. For migration safety, if
// murdr.db does not exist yet and legacy tiga.db is present in DataDir(),
// DataFilePath returns the existing tiga.db path so upgrades keep their data.
func DataFilePath() string {
	dir := DataDir()
	primary := filepath.Join(dir, "murdr.db")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	legacy := filepath.Join(dir, "tiga.db")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return primary
}

// DataFile returns DataFilePath after creating its directory if needed.
func DataFile() (string, error) {
	path := DataFilePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create data directory %q: %w", dir, err)
	}
	return path, nil
}

// OpenSQLite opens (creating if needed) the database file at path.
//
//   - WAL: readers do not block the writer.
//   - _txlock=immediate: every transaction takes the write lock at BEGIN, so
//     transactions that read and then write are serialised. This replaces the
//     row locks the code used on Postgres.
//   - _timezone=UTC: times are stored as text; without one zone, string
//     comparison of two times is wrong.
//
// An aggregate or expression over a time column (MAX(created_at)) comes back
// as the stored text, not as a time.Time. The driver's _texttotime option
// would convert it, but it also rewrites any other text that looks like a
// date, such as a user named "2026-01-01".
func OpenSQLite(path string) (*gorm.DB, error) {
	q := url.Values{}
	// busy_timeout first: the pragmas run in this order, and switching to WAL
	// can itself meet a locked database.
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	q.Set("_time_format", "sqlite")
	q.Set("_timezone", "UTC")
	dsn := (&url.URL{Scheme: "file", Opaque: filepath.ToSlash(path), RawQuery: q.Encode()}).String()

	lgCfg := logger.Config{
		SlowThreshold:             time.Second,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
		// Outside DEV, do not print statement parameters.
		ParameterizedQueries: os.Getenv("RUN_ENV") != "DEV",
		Colorful:             true,
	}
	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		lgCfg.LogLevel = logger.Error
	}

	db, err := gorm.Open(sqlite.Dialector{DriverName: "sqlite", DSN: dsn}, &gorm.Config{
		Logger:  logger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), lgCfg),
		NowFunc: func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite database %q: %w", path, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get connection pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxOpenConns)
	return db, nil
}

// IsUniqueViolation reports whether err is a unique or primary-key violation.
// With columns, it must also be the constraint on those columns: SQLite's
// message names them as "table.column".
func IsUniqueViolation(err error, columns ...string) bool {
	var se *msqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	if code := se.Code(); code != sqlite3.SQLITE_CONSTRAINT_UNIQUE && code != sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return false
	}
	if len(columns) == 0 {
		return true
	}
	// "constraint failed: UNIQUE constraint failed: t.a, t.b (2067)"
	msg := se.Error()
	if i := strings.LastIndex(msg, "constraint failed: "); i >= 0 {
		msg = msg[i+len("constraint failed: "):]
	}
	if i := strings.LastIndex(msg, " ("); i >= 0 {
		msg = msg[:i]
	}
	violated := map[string]bool{}
	for _, qualified := range strings.Split(msg, ", ") {
		violated[qualified[strings.LastIndex(qualified, ".")+1:]] = true
	}
	for _, c := range columns {
		if !violated[c] {
			return false
		}
	}
	return true
}

// Backup writes a consistent copy of the database to dest, which must not
// exist. It is safe while the server is running; copying the database file
// by hand is not, because recent writes live in the separate -wal file.
func Backup(db *gorm.DB, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := db.Exec("VACUUM INTO ?", dest).Error; err != nil {
		return fmt.Errorf("backup to %s: %w", dest, err)
	}
	return nil
}
