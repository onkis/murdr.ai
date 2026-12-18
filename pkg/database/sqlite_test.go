package database_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"murdr/pkg/database"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// These tests pin the SQLite behaviour the rest of the code relies on. If a
// driver upgrade breaks one, the application breaks in the same way.

type probeItem struct {
	ID        string `gorm:"primaryKey;type:text"`
	Name      string `gorm:"type:text;size:255;uniqueIndex"`
	Settings  string `gorm:"type:text"`
	CreatedAt time.Time
	DoneAt    *time.Time
}

func openProbe(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.OpenSQLite(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&probeItem{}))
	return db
}

func TestSQLiteVersionAndJournal(t *testing.T) {
	db := openProbe(t)
	var ok bool
	require.NoError(t, db.Raw("select sqlite_version() >= '3.38'").Scan(&ok).Error)
	assert.True(t, ok, "needs RETURNING, FILTER, row values and ->>")
	var mode string
	require.NoError(t, db.Raw("pragma journal_mode").Scan(&mode).Error)
	assert.Equal(t, "wal", mode)
	var fk int
	require.NoError(t, db.Raw("pragma foreign_keys").Scan(&fk).Error)
	assert.Equal(t, 1, fk)
}

func TestSQLiteTimesCompareAcrossZones(t *testing.T) {
	db := openProbe(t)
	est := time.FixedZone("EST", -5*3600)
	later := time.Date(2026, 11, 30, 10, 0, 0, 123456000, est) // 15:00 UTC
	earlier := later.Add(-time.Hour).UTC()
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "a", CreatedAt: later}).Error)
	require.NoError(t, db.Create(&probeItem{ID: "b", Name: "b", CreatedAt: earlier, DoneAt: &earlier}).Error)

	var a probeItem
	require.NoError(t, db.First(&a, "id = ?", "a").Error)
	assert.True(t, a.CreatedAt.Equal(later))
	assert.Equal(t, time.UTC, a.CreatedAt.Location())

	var n int64
	require.NoError(t, db.Model(&probeItem{}).Where("created_at > ?", earlier).Count(&n).Error)
	assert.EqualValues(t, 1, n)
	require.NoError(t, db.Model(&probeItem{}).Where("created_at > ?", earlier.In(est)).Count(&n).Error)
	assert.EqualValues(t, 1, n, "a bound in another zone must compare as the same instant")
	require.NoError(t, db.Model(&probeItem{}).Where("(created_at, id) < (?, ?)", later, "a").Count(&n).Error)
	assert.EqualValues(t, 1, n)

	// An aggregate loses the column's declared type, so it comes back as the
	// stored text. Scan it as a string; the UTC text still sorts correctly.
	var mx string
	require.NoError(t, db.Raw("select max(created_at) from probe_items").Row().Scan(&mx))
	assert.Equal(t, "2026-11-30 15:00:00.123456+00:00", mx)

	var deleted []probeItem
	require.NoError(t, db.Clauses(clause.Returning{}).Where("id = ?", "b").Delete(&deleted).Error)
	require.Len(t, deleted, 1)
	assert.True(t, deleted[0].CreatedAt.Equal(earlier))
	require.NotNil(t, deleted[0].DoneAt)
	assert.True(t, deleted[0].DoneAt.Equal(earlier))

	require.NoError(t, db.Create(&probeItem{ID: "z", Name: "z", CreatedAt: time.Time{}}).Error)
}

func TestSQLiteSubSecondOrdering(t *testing.T) {
	db := openProbe(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&probeItem{ID: "whole", Name: "whole", CreatedAt: base}).Error)
	require.NoError(t, db.Create(&probeItem{ID: "half", Name: "half", CreatedAt: base.Add(500 * time.Millisecond)}).Error)
	require.NoError(t, db.Create(&probeItem{ID: "micro", Name: "micro", CreatedAt: base.Add(time.Microsecond)}).Error)
	var ids []string
	require.NoError(t, db.Model(&probeItem{}).Order("created_at").Pluck("id", &ids).Error)
	assert.Equal(t, []string{"whole", "micro", "half"}, ids)
}

func TestSQLiteUniqueViolation(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "same"}).Error)

	err := db.Create(&probeItem{ID: "b", Name: "same"}).Error
	assert.True(t, database.IsUniqueViolation(err))
	assert.True(t, database.IsUniqueViolation(err, "name"))
	assert.False(t, database.IsUniqueViolation(err, "settings"))

	err = db.Create(&probeItem{ID: "a", Name: "other"}).Error
	assert.True(t, database.IsUniqueViolation(err, "id"), "primary key")

	assert.False(t, database.IsUniqueViolation(nil))
	assert.False(t, database.IsUniqueViolation(gorm.ErrRecordNotFound))

	res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&probeItem{ID: "a", Name: "y"})
	require.NoError(t, res.Error)
	assert.EqualValues(t, 0, res.RowsAffected)

	require.NoError(t, db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"name"}),
	}).Create(&probeItem{ID: "a", Name: "updated"}).Error)
	var a probeItem
	require.NoError(t, db.First(&a, "id = ?", "a").Error)
	assert.Equal(t, "updated", a.Name)
}

func TestSQLiteJSONAndQueryFeatures(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "Alpha", Settings: `{"model":"m1","on":true,"n":{"x":1}}`}).Error)

	var model string
	require.NoError(t, db.Raw("select settings ->> 'model' from probe_items").Scan(&model).Error)
	assert.Equal(t, "m1", model)

	var n int64
	require.NoError(t, db.Model(&probeItem{}).Where("COALESCE(settings ->> 'on', 0) = 1").Count(&n).Error)
	assert.EqualValues(t, 1, n, "a JSON true reads as 1")
	require.NoError(t, db.Model(&probeItem{}).Where("COALESCE(settings ->> 'missing', 0) = 0").Count(&n).Error)
	assert.EqualValues(t, 1, n, "a missing key reads as false")

	require.NoError(t, db.Exec(
		"update probe_items set settings = json_set(settings, '$.model', ?, '$.on', json(?), '$.limit', ?)",
		"m2", "false", 5).Error)
	var settings string
	require.NoError(t, db.Raw("select settings from probe_items").Scan(&settings).Error)
	assert.JSONEq(t, `{"model":"m2","on":false,"n":{"x":1},"limit":5}`, settings)

	require.NoError(t, db.Exec("update probe_items set settings = json_patch(COALESCE(settings,'{}'), ?)", `{"on":true}`).Error)
	require.NoError(t, db.Raw("select settings from probe_items").Scan(&settings).Error)
	assert.JSONEq(t, `{"model":"m2","on":true,"n":{"x":1},"limit":5}`, settings)

	require.NoError(t, db.Raw("select count(*) filter (where name = 'Alpha') from probe_items").Scan(&n).Error)
	assert.EqualValues(t, 1, n)
	require.NoError(t, db.Raw("select count(*) from (select row_number() over (partition by name order by created_at desc) rn from probe_items) where rn = 1").Scan(&n).Error)
	assert.EqualValues(t, 1, n)
	require.NoError(t, db.Model(&probeItem{}).Where("name LIKE ?", "%ALP%").Count(&n).Error)
	assert.EqualValues(t, 1, n, "LIKE ignores ASCII case")

	var ids []string
	require.NoError(t, db.Raw("update probe_items set name = 'claimed' where id = (select id from probe_items order by created_at limit 1) returning id").Scan(&ids).Error)
	assert.Equal(t, []string{"a"}, ids)
}

func TestSQLiteNumericLookingTextStaysText(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "007"}).Error)
	var a probeItem
	require.NoError(t, db.First(&a, "id = ?", "a").Error)
	assert.Equal(t, "007", a.Name)
}

// Every transaction takes the write lock at BEGIN, so two transactions that
// read and then write the same rows cannot interleave.
func TestSQLiteTransactionsAreImmediate(t *testing.T) {
	t.Cleanup(database.SetBusyTimeoutForTest(100))
	db := openProbe(t)

	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- db.Transaction(func(tx *gorm.DB) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	start := time.Now()
	err := db.Transaction(func(tx *gorm.DB) error { return nil })
	close(release)
	require.NoError(t, <-done)
	require.Error(t, err, "a second BEGIN must wait for the first transaction")
	assert.Contains(t, err.Error(), "locked")
	assert.Less(t, time.Since(start), 5*time.Second)
}

type probePair struct {
	ID string `gorm:"primaryKey;type:text"`
	A  string `gorm:"type:text;uniqueIndex:idx_probe_pair,priority:1"`
	AB string `gorm:"type:text;uniqueIndex:idx_probe_pair,priority:2"`
}

func TestSQLiteUniqueViolationNamesExactColumns(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.AutoMigrate(&probePair{}))
	require.NoError(t, db.Create(&probePair{ID: "1", A: "x", AB: "y"}).Error)
	err := db.Create(&probePair{ID: "2", A: "x", AB: "y"}).Error
	assert.True(t, database.IsUniqueViolation(err, "a", "ab"))
	assert.False(t, database.IsUniqueViolation(err, "b"), "a column name that is only a substring must not match")
}

func TestBackupWritesAConsistentCopy(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "a"}).Error)
	require.NoError(t, db.Create(&probeItem{ID: "b", Name: "b"}).Error)

	dest := filepath.Join(t.TempDir(), "backup.db")
	require.NoError(t, database.Backup(db, dest))

	// Rows written after the backup are not in it.
	require.NoError(t, db.Create(&probeItem{ID: "c", Name: "c"}).Error)

	copyDB, err := database.OpenSQLite(dest)
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := copyDB.DB(); err == nil {
			sqlDB.Close()
		}
	})
	var n int64
	require.NoError(t, copyDB.Model(&probeItem{}).Count(&n).Error)
	assert.EqualValues(t, 2, n)

	err = database.Backup(db, dest)
	require.Error(t, err, "an existing file must not be overwritten")
	assert.Contains(t, err.Error(), "already exists")
}

// Text that merely looks like a date must come back as written, also through
// an expression (which has no declared column type).
func TestSQLiteDateShapedTextIsNotRewritten(t *testing.T) {
	db := openProbe(t)
	require.NoError(t, db.Create(&probeItem{ID: "a", Name: "2026-01-01"}).Error)
	var plain, viaExpr string
	require.NoError(t, db.Raw("select name from probe_items").Scan(&plain).Error)
	require.NoError(t, db.Raw("select COALESCE(name, '') from probe_items").Scan(&viaExpr).Error)
	assert.Equal(t, "2026-01-01", plain)
	assert.Equal(t, "2026-01-01", viaExpr)
}

func TestDataDirAndLegacyFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MURDR_DATA_DIR", dir)
	t.Setenv("TIGA_DATA_DIR", "")
	assert.Equal(t, filepath.Join(dir, "murdr.db"), database.DataFilePath())

	// Legacy tiga.db present while murdr.db absent -> keeps using tiga.db.
	legacyPath := filepath.Join(dir, "tiga.db")
	require.NoError(t, os.WriteFile(legacyPath, []byte("legacy"), 0o600))
	assert.Equal(t, legacyPath, database.DataFilePath())

	// Once murdr.db exists, murdr.db wins.
	primaryPath := filepath.Join(dir, "murdr.db")
	require.NoError(t, os.WriteFile(primaryPath, []byte("primary"), 0o600))
	assert.Equal(t, primaryPath, database.DataFilePath())

	// TIGA_DATA_DIR fallback when MURDR_DATA_DIR is unset.
	legacyDir := t.TempDir()
	t.Setenv("MURDR_DATA_DIR", "")
	t.Setenv("TIGA_DATA_DIR", legacyDir)
	assert.Equal(t, legacyDir, database.DataDir())
}
