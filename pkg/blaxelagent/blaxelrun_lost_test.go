package blaxelagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	blaxel "github.com/blaxel-ai/sdk-go"
	"github.com/blaxel-ai/sdk-go/option"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

// fakeProcessSandbox serves GET /process/{name} the way sandbox-api does:
// a known process returns its JSON, an unknown one a 404.
func fakeProcessSandbox(t *testing.T, procs map[string]string) *blaxel.SandboxInstance {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/process/")
		body, ok := procs[name]
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"process not found"}`))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	client := blaxel.NewClient()
	return client.Sandboxes.FromSession(
		blaxel.SessionWithToken{Name: "sb-test", URL: srv.URL}, option.WithMaxRetries(0))
}

func runErrorRows(t *testing.T, parentID uuid.UUID) []model.AgentMessageLog {
	t.Helper()
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.
		Where("parent_user_message_id = ? AND role = ?", parentID, model.OH_MSG_ROLE_ERROR).
		Find(&rows).Error)
	return rows
}

// A sandbox that hits its memory limit under gVisor is killed and restarted as
// a whole. The log stream then simply ends, and sandbox-api has forgotten the
// process. That must be recorded as a failed run, not a clean finish.
func TestFinalizeExit_ProcessLostAfterSandboxRestart(t *testing.T) {
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)
	inst := fakeProcessSandbox(t, map[string]string{})

	run := &opencodeRun{db: database.DB, cfg: &cfg, threadID: thread, parentID: parent.ID, procName: "scratch-opencode-lost"}
	ok := run.finalizeExit(context.Background(), inst, nil)

	assert.False(t, ok, "a lost process is a failed run even with a clean stream end")
	rows := runErrorRows(t, parent.ID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "sandbox restarted")
}

func TestFinalizeExit_CompletedProcessIsSuccess(t *testing.T) {
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)
	inst := fakeProcessSandbox(t, map[string]string{
		"scratch-opencode-done": `{"name":"scratch-opencode-done","status":"completed","exitCode":0,"pid":"12"}`,
	})

	run := &opencodeRun{db: database.DB, cfg: &cfg, threadID: thread, parentID: parent.ID, procName: "scratch-opencode-done"}
	ok := run.finalizeExit(context.Background(), inst, nil)

	assert.True(t, ok)
	assert.Empty(t, runErrorRows(t, parent.ID))
}
