package handlers_test

import (
	"os"
	"testing"
	"tiga-bot/pkg/testhelper"
)

func TestMain(m *testing.M) {
	// Setup code: run before all tests
	setup()

	// Run the tests
	exitVal := m.Run()

	// Exit with the appropriate exit value
	os.Exit(exitVal)
}

func setup() {
	testhelper.InitializeTestDatabase()
}
