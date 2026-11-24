package testhelper

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/util"

	"gorm.io/gorm"
)

func InitializeTestDatabase() (*gorm.DB, error) {
	util.LoadEnvByPath("../../.env")

	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		log.Fatal("⛔️ Cannot run tests in production")
	}

	testAdminDB := os.Getenv("PG_TEST_ADMIN_CONN")

	/* 📝 Connect To Database As PG Admin */
	adminDB, err := database.ConnectToDB(testAdminDB)
	if err != nil {
		return nil, fmt.Errorf("issue with postgres db conn | %w", err)
	}

	/* 📝 Recreate the test database named by PG_TEST_CONN */
	testDBName, err := testDatabaseName(os.Getenv("PG_TEST_CONN"))
	if err != nil {
		return nil, err
	}

	dropDBErr := adminDB.Exec(fmt.Sprintf(`DROP DATABASE IF EXISTS "%s";`, testDBName)).Error
	if dropDBErr != nil {
		return nil, dropDBErr
	}

	createDBErr := adminDB.Exec(fmt.Sprintf(`CREATE DATABASE "%s";`, testDBName)).Error
	if createDBErr != nil {
		return nil, createDBErr
	}

	/* 📝 Connect to test DB */
	connectResult, connectionErr := database.ConnectToTestDB()
	if connectionErr != nil {
		return nil, connectionErr
	}

	/* 📝 Run Migrations */
	migrationErr := model.AutoMigrate(connectResult.PostgresClient)
	if migrationErr != nil {
		return nil, migrationErr
	}

	return connectResult.PostgresClient, nil
}

// testDatabaseName returns the database name in the path of a postgres:// URL
// such as PG_TEST_CONN, so the test DB is whatever the connection string names.
func testDatabaseName(conn string) (string, error) {
	u, err := url.Parse(conn)
	if err != nil {
		return "", fmt.Errorf("parse PG_TEST_CONN: %w", err)
	}
	name := strings.TrimPrefix(u.Path, "/")
	if name == "" || strings.ContainsAny(name, `"/`) {
		return "", fmt.Errorf("PG_TEST_CONN must name a database, e.g. postgresql://postgres:password@127.0.0.1:5444/tiga-bot-test")
	}
	return name, nil
}
