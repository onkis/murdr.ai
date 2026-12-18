package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseServer(t *testing.T) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "server.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return fset, file
}

func selectorName(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return pkg.Name + "." + sel.Sel.Name
}

// TestServerStartsQueueConsumers fails when cmd/server stops starting a worker
// whose queue some route or cron job still feeds. An earlier refactor removed
// the only consumer of a maintenance queue; this test keeps that from recurring.
func TestServerStartsQueueConsumers(t *testing.T) {
	_, file := parseServer(t)
	started := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if stmt, ok := n.(*ast.GoStmt); ok {
			started[selectorName(stmt.Call)] = true
		}
		return true
	})
	for _, want := range []string{
		"agentruntime.SandboxMaintenanceWorker", // queue.SANDBOX_MAINTENANCE: /api/admin/update-sandbox-software
		"agentruntime.TmpCleanWorker",           // queue.SANDBOX_TMP_CLEAN: cron + /api/admin/clean-sandbox-tmp
		"agentruntime.PoolDigestSyncWorker",     // queue.SANDBOX_POOL_DIGEST_SYNC: cron
		"agentruntime.AgentContextSyncWorker",   // queue.AGENT_CONTEXT_SYNC
		"agentruntime.SandboxReaperWorker",      // deletes sandboxes nothing refers to; nothing else does
		"agentruntime.PoolFillerWorker",         // keeps the warm sandbox pool full
		"agentscheduler.Worker",                 // scheduled-task runs and notifications
		"model.CheckExpire",                     // expires kv_stores rows and sessions
	} {
		if !started[want] {
			t.Errorf("cmd/server does not start %s", want)
		}
	}
}

// TestServerStartupOrder pins the order the one process starts in. The schema
// must exist before anything reads it, and the runs a previous process left
// behind must be recovered before a worker or an HTTP request can launch a
// new one (see the comment at RecoverStuckRuns in server.go).
func TestServerStartupOrder(t *testing.T) {
	fset, file := parseServer(t)
	position := map[string]int{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := selectorName(call)
		if _, seen := position[name]; name != "" && !seen {
			position[name] = fset.Position(call.Pos()).Offset
		}
		return true
	})
	// The sandbox instance id is stored in the database, so the database
	// must be open and migrated before anything talks to the sandbox engine.
	order := []string{
		"database.ConnectDB",
		"model.AutoMigrate",
		"agentruntime.CheckSandboxEngine",
		"agentruntime.ReconcileSandboxNetworks",
		"setup.BootstrapFromEnv",
		"middleware.InitSession",
		"queue.ReviveInterruptedJobs",
		"agentruntime.RecoverStuckRuns",
		"agentruntime.RecreateLegacySandboxes",
		"cronjobs.TimeBasedJobProducer",
		"agentscheduler.Worker",
		"router.Initialize",
		"app.Listen",
		"database.Close",
	}
	previous := -1
	for _, name := range order {
		at, ok := position[name]
		if !ok {
			t.Fatalf("server.go does not call %s", name)
		}
		if at < previous {
			t.Errorf("%s is called too early", name)
		}
		previous = at
	}
}

// A backup run against a data directory with no database (wrong directory,
// MURDR_DATA_DIR not set) must fail, not create an empty database and copy it.
func TestBackupRefusesWhenThereIsNoDatabase(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	t.Setenv("MURDR_DATA_DIR", dataDir)
	t.Setenv("TIGA_DATA_DIR", "")
	dest := filepath.Join(t.TempDir(), "copy.db")

	err := runBackup([]string{dest})

	if err == nil || !strings.Contains(err.Error(), "no database") {
		t.Fatalf("expected a \"no database\" error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dataDir, "murdr.db")); statErr == nil {
		t.Fatal("backup created a database file")
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Fatal("backup wrote a copy of nothing")
	}
}
