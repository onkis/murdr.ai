package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestServiceStartsQueueConsumers fails when cmd/service stops starting a worker
// whose queue some route or cron job still feeds. Task 1 of the tiga-bot
// extraction removed the only consumer of the opencode-update jobs that
// POST /api/admin/update-opencode queues; this test keeps that from recurring.
func TestServiceStartsQueueConsumers(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "service.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	started := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		stmt, ok := n.(*ast.GoStmt)
		if !ok {
			return true
		}
		if sel, ok := stmt.Call.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				started[pkg.Name+"."+sel.Sel.Name] = true
			}
		}
		return true
	})
	for _, want := range []string{
		"blaxelagent.SandboxMaintenanceWorker", // queue.SANDBOX_MAINTENANCE: /api/admin/update-opencode, /api/admin/update-sandbox-software
		"blaxelagent.TmpCleanWorker",           // queue.SANDBOX_TMP_CLEAN: cron + /api/admin/clean-sandbox-tmp
		"blaxelagent.PoolDigestSyncWorker",     // queue.SANDBOX_POOL_DIGEST_SYNC: cron
		"blaxelagent.AgentContextSyncWorker",   // queue.AGENT_CONTEXT_SYNC
		"blaxelagent.SandboxReaperWorker",      // deletes sandboxes nothing refers to; nothing else does
		"agentscheduler.Worker",                // scheduled-task runs and notifications
	} {
		if !started[want] {
			t.Errorf("cmd/service does not start %s", want)
		}
	}
}
