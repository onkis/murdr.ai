package testhelper

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"tiga-bot/pkg/cache"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/util"

	"gorm.io/gorm"
)

// InitializeTestDatabase points database.DB at a new, migrated database file
// in a temporary directory. Each test binary (one per package) gets its own
// file, so packages can run in parallel. The directory is left for the OS to
// clean up: TestMain has no hook that runs after os.Exit.
func InitializeTestDatabase() (*gorm.DB, error) {
	util.LoadEnvByPath("../../.env")

	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		log.Fatal("⛔️ Cannot run tests in production")
	}

	dir, err := os.MkdirTemp("", "tiga-bot-test-")
	if err != nil {
		return nil, fmt.Errorf("create test database directory: %w", err)
	}
	db, err := database.OpenSQLite(filepath.Join(dir, "test.db"))
	if err != nil {
		return nil, err
	}
	if old := database.DB; old != nil {
		if sqlDB, err := old.DB(); err == nil {
			sqlDB.Close()
		}
	}
	database.DB = db

	/* 📝 A new database means nothing cached still applies */
	cache.Reset()

	if err := model.AutoMigrate(db); err != nil {
		return nil, err
	}
	return db, nil
}
