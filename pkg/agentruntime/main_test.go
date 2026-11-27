package agentruntime

import (
	"os"
	"testing"

	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
)

// TestMain starts the shared test Postgres for tests that use the database.
// The streamparser, sandbox client, and attachment rendering tests do not use database.DB.
// A database connection failure does not affect these tests. This behavior matches TestMain in the handlers package.
func TestMain(m *testing.M) {
	testhelper.InitializeTestDatabase()
	// No test may start a real run: queue kicks are no-ops unless a test
	// installs a recorder (see recordKicks).
	ThreadRunnerKicker = func(uuid.UUID) {}
	code := m.Run()
	if afterAllTests != nil {
		afterAllTests()
	}
	os.Exit(code)
}

// afterAllTests runs once after every test finishes. The sandbox_integration build sets it
// to print the run summary.
var afterAllTests func()
