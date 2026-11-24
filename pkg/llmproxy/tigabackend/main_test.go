package tigabackend

import (
	"log"
	"os"
	"testing"

	"tiga-bot/pkg/testhelper"
)

// TestMain starts the shared test Postgres for tests that use the database
// (secrets_db_test.go). The token tests do not touch database.DB.
//
// testhelper loads the repo .env from "../../.env", which assumes a package
// two levels below the repo root; this package is three levels down, so step
// up one directory first. No test here reads files relative to the cwd.
func TestMain(m *testing.M) {
	if err := os.Chdir(".."); err != nil {
		log.Fatal(err)
	}
	testhelper.InitializeTestDatabase()
	os.Exit(m.Run())
}
