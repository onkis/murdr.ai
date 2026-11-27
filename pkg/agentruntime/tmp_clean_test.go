package agentruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// seedTmpCleanConfig creates an agent config with the sandbox name and removes it after the test.
func seedTmpCleanConfig(t *testing.T, sandbox string) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId:  uuid.New(),
		UserId: uuid.New(),
		Name:   "tmp-clean-test",
		Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{
			SandboxName: sandbox,
		},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	t.Cleanup(func() { database.DB.Exec("DELETE FROM agent_configs WHERE id = ?", cfg.ID) })
	return cfg
}

// seedTmpCleanMessage creates a message-log row for the config and removes it after the test.
func seedTmpCleanMessage(t *testing.T, cfg model.AgentConfig, role, kind, status string, createdAt time.Time) {
	t.Helper()
	row := model.AgentMessageLog{
		OrgId:              cfg.OrgId,
		UserId:             cfg.UserId,
		AgentConfigId:      cfg.ID,
		AgentConvoThreadId: uuid.New(),
		Role:               role,
		Kind:               kind,
		Content:            "work",
		Status:             status,
		CreatedAt:          createdAt,
	}
	require.NoError(t, database.DB.Create(&row).Error)
	t.Cleanup(func() { database.DB.Exec("DELETE FROM agent_message_logs WHERE id = ?", row.ID) })
}

// tmpCleanCall records one runTmpCleanProcess call.
type tmpCleanCall struct {
	sandbox  string
	procName string
	cmd      string
}

// stubRunTmpCleanProcess records calls instead of calling the sandbox. Each call returns errs[sandbox].
func stubRunTmpCleanProcess(t *testing.T, errs map[string]error) *[]tmpCleanCall {
	t.Helper()
	calls := &[]tmpCleanCall{}
	prev := runTmpCleanProcess
	runTmpCleanProcess = func(ctx context.Context, sandbox, procName, cmd string) error {
		*calls = append(*calls, tmpCleanCall{sandbox: sandbox, procName: procName, cmd: cmd})
		return errs[sandbox]
	}
	t.Cleanup(func() { runTmpCleanProcess = prev })
	return calls
}

// TestTmpCleanCmd guards the wipe command. -mindepth 1 keeps /tmp itself, the pair
// with -maxdepth 1 selects each direct entry including dot files, and -- protects
// a name with a leading dash.
func TestTmpCleanCmd(t *testing.T) {
	want := `find /tmp -mindepth 1 -maxdepth 1 -ignore_readdir_race -exec rm -rf -- {} +`
	if tmpCleanCmd != want {
		t.Fatalf("tmpCleanCmd = %q, want %q", tmpCleanCmd, want)
	}
}

// TestTmpCleanTargetsRequiresRecentAssistantOutput checks the fleet enumeration.
// Two recently active configs that share one sandbox produce one target. Old assistant output,
// recent user output, and a config without a sandbox produce no target.
// The assertions use contains-style checks because the shared test database holds other rows.
func TestTmpCleanTargetsRequiresRecentAssistantOutput(t *testing.T) {
	now := time.Now()
	shared := "oh-tmpclean-" + uuid.NewString()[:8]
	sharedCfgA := seedTmpCleanConfig(t, shared)
	sharedCfgB := seedTmpCleanConfig(t, shared)
	seedTmpCleanMessage(t, sharedCfgA, model.OH_MSG_ROLE_ASSISTANT,
		model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_STATUS_COMPLETED, now.Add(-23*time.Hour))
	seedTmpCleanMessage(t, sharedCfgB, model.OH_MSG_ROLE_ASSISTANT,
		model.OH_MSG_KIND_TOOL_USE, model.OH_MSG_STATUS_COMPLETED, now)

	old := "oh-tmpclean-" + uuid.NewString()[:8]
	oldCfg := seedTmpCleanConfig(t, old)
	seedTmpCleanMessage(t, oldCfg, model.OH_MSG_ROLE_ASSISTANT,
		model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_STATUS_COMPLETED, now.Add(-25*time.Hour))

	userOnly := "oh-tmpclean-" + uuid.NewString()[:8]
	userCfg := seedTmpCleanConfig(t, userOnly)
	seedTmpCleanMessage(t, userCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_COMPLETED, now)

	emptyCfg := seedTmpCleanConfig(t, "")
	seedTmpCleanMessage(t, emptyCfg, model.OH_MSG_ROLE_ASSISTANT,
		model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_STATUS_COMPLETED, now)

	targets, err := tmpCleanTargets()
	require.NoError(t, err)

	count := 0
	for _, name := range targets {
		if name == shared {
			count++
		}
		if name == "" {
			t.Fatal("targets must not contain an empty sandbox name")
		}
		if name == old {
			t.Fatalf("targets must not contain sandbox %q with only old assistant output", old)
		}
		if name == userOnly {
			t.Fatalf("targets must not contain sandbox %q with only user output", userOnly)
		}
	}
	if count != 1 {
		t.Fatalf("targets contain %q %d times, want exactly 1", shared, count)
	}
}

// TestSandboxBusy checks the active-run detection.
// Only a RUNNING user_prompt row marks a sandbox as busy.
func TestSandboxBusy(t *testing.T) {
	busyName := "oh-tmpclean-" + uuid.NewString()[:8]
	busyCfg := seedTmpCleanConfig(t, busyName)
	seedTmpCleanMessage(t, busyCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING, time.Now())

	idleName := "oh-tmpclean-" + uuid.NewString()[:8]
	idleCfg := seedTmpCleanConfig(t, idleName)
	seedTmpCleanMessage(t, idleCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_COMPLETED, time.Now())
	seedTmpCleanMessage(t, idleCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_PENDING, time.Now())

	textName := "oh-tmpclean-" + uuid.NewString()[:8]
	textCfg := seedTmpCleanConfig(t, textName)
	seedTmpCleanMessage(t, textCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_ASSISTANT_TEXT, model.OH_MSG_STATUS_RUNNING, time.Now())

	busy, err := sandboxBusy(database.DB, busyName)
	require.NoError(t, err)
	if !busy {
		t.Fatal("a RUNNING user_prompt must mark the sandbox busy")
	}

	busy, err = sandboxBusy(database.DB, idleName)
	require.NoError(t, err)
	if busy {
		t.Fatal("COMPLETED and PENDING user_prompt rows must not mark the sandbox busy")
	}

	busy, err = sandboxBusy(database.DB, textName)
	require.NoError(t, err)
	if busy {
		t.Fatal("a RUNNING row of another kind must not mark the sandbox busy")
	}
}

// TestPushTmpCleanJobDedup checks two push operations while a job is pending.
// The operations create exactly one pending job row, as in TestPushPoolDigestSyncJobDedup.
func TestPushTmpCleanJobDedup(t *testing.T) {
	db := database.DB
	countPending := func() int64 {
		var n int64
		if err := db.Table("jobs").
			Where("channel = ?", queue.SANDBOX_TMP_CLEAN).
			Where("status = ?", queue.PENDING).
			Where("started_at IS NULL").
			Where("stopped_at IS NULL").
			Count(&n).Error; err != nil {
			t.Fatalf("count jobs: %v", err)
		}
		return n
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM jobs WHERE channel = ?", queue.SANDBOX_TMP_CLEAN)
	})

	PushTmpCleanJob()
	if n := countPending(); n != 1 {
		t.Fatalf("after first push: %d pending jobs, want 1", n)
	}
	PushTmpCleanJob()
	if n := countPending(); n != 1 {
		t.Fatalf("after second push: %d pending jobs, want 1 (dedup)", n)
	}
}

// TestTmpCleanSandboxesSkipsBusyAndCollectsFailures checks the fleet loop.
// A busy sandbox gets no wipe. A missing sandbox is not a failure.
// A wipe failure names the sandbox in the returned error, and the loop continues.
func TestTmpCleanSandboxesSkipsBusyAndCollectsFailures(t *testing.T) {
	prevSleep := tmpCleanSleep
	tmpCleanSleep = 0
	t.Cleanup(func() { tmpCleanSleep = prevSleep })

	busyName := "oh-tmpclean-" + uuid.NewString()[:8]
	busyCfg := seedTmpCleanConfig(t, busyName)
	seedTmpCleanMessage(t, busyCfg, model.OH_MSG_ROLE_USER,
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING, time.Now())

	goneName := "oh-tmpclean-" + uuid.NewString()[:8]
	failName := "oh-tmpclean-" + uuid.NewString()[:8]
	okName := "oh-tmpclean-" + uuid.NewString()[:8]

	calls := stubRunTmpCleanProcess(t, map[string]error{
		goneName: ErrSandboxNotFound,
		failName: errors.New("exec exploded"),
	})

	err := tmpCleanSandboxes(database.DB, []string{busyName, goneName, failName, okName})
	if err == nil {
		t.Fatal("a wipe failure must surface as an error")
	}
	if !strings.Contains(err.Error(), failName) {
		t.Fatalf("error %q must name the failed sandbox %s", err, failName)
	}
	if strings.Contains(err.Error(), goneName) {
		t.Fatalf("error %q must not name the missing sandbox %s", err, goneName)
	}
	if strings.Contains(err.Error(), busyName) {
		t.Fatalf("error %q must not name the busy sandbox %s", err, busyName)
	}

	var okCall *tmpCleanCall
	for i := range *calls {
		c := (*calls)[i]
		if c.sandbox == busyName {
			t.Fatal("a busy sandbox must not receive a wipe")
		}
		if c.sandbox == okName {
			okCall = &c
		}
	}
	require.NotNil(t, okCall, "the idle sandbox must receive a wipe")
	if okCall.cmd != tmpCleanCmd {
		t.Fatalf("wipe used cmd %q, want tmpCleanCmd", okCall.cmd)
	}
	if want := "tmp-clean-" + shortSandboxID(okName); okCall.procName != want {
		t.Fatalf("wipe used process name %q, want %q", okCall.procName, want)
	}
}
