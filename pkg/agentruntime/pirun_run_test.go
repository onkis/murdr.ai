package agentruntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

// piTranscript is what one `pi --mode json` run writes for a prompt that makes
// one tool call: the stream of a real run on 2026-11-27, with the long fields
// cut. The warning is on stderr, which shares the stream.
const piTranscript = `Warning: No project session found with id 'SESSION'; creating a new session with that id.
{"type":"session","version":3,"id":"SESSION","timestamp":"2026-11-27T22:17:16.320Z","cwd":"/home/workspace"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_start","message":{"role":"system","content":"","sections":{"preamble":"You are a coding assistant"}}}
{"type":"message_end","message":{"role":"system","content":"","sections":{"preamble":"You are a coding assistant"}}}
{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"Run echo hi, then say done."}]}}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Run echo hi, then say done."}]}}
{"type":"message_start","message":{"role":"assistant","content":[],"stopReason":"pending"}}
{"type":"message_update","assistantMessageEvent":{"type":"toolcall_start","contentIndex":1,"id":"call_1","toolName":"bash"}}
{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":1,"delta":"{\"command\":\"echo hi\"}"}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":""},{"type":"toolCall","id":"call_1","name":"bash","arguments":{"command":"echo hi"}}],"stopReason":"toolUse"}}
{"type":"tool_execution_start","toolCallId":"call_1","toolName":"bash","args":{"command":"echo hi","timeout":10}}
{"type":"tool_execution_update","toolCallId":"call_1","toolName":"bash","args":{"command":"echo hi"},"partialResult":{"content":[{"type":"text","text":"hi\n"}]}}
{"type":"tool_execution_end","toolCallId":"call_1","toolName":"bash","result":{"content":[{"type":"text","text":"hi\n"}]},"isError":false,"durationMs":74}
{"type":"message_end","message":{"role":"toolResult","toolCallId":"call_1","toolName":"bash","content":[{"type":"text","text":"hi\n"}]}}
{"type":"turn_end","message":{"role":"assistant","content":[],"usage":{"input":900,"output":20,"cacheRead":0,"cacheWrite":0,"totalTokens":920,"cost":{"total":0.001}},"stopReason":"toolUse"},"toolResults":[]}
{"type":"turn_start"}
{"type":"message_start","message":{"role":"assistant","content":[],"stopReason":"pending"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":0}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"do"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"ne"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"done"}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"}}
{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input":141,"output":5,"cacheRead":1280,"cacheWrite":0,"totalTokens":1426,"cost":{"total":0.00022}},"stopReason":"stop"},"toolResults":[]}
{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"}],"willRetry":false}
{"type":"agent_settled","aborted":false}
`

// seedPiRun stores an agent, a thread and a claimed prompt, and starts a
// process in a real sandboxd that prints transcript and exits with exitCode.
func seedPiRun(t *testing.T, transcript string, exitCode string) (*harnessRun, *SandboxClient, model.AgentConvoThread) {
	t.Helper()
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := seedClaimedPrompt(t, cfg, thread.ID, `{}`)
	bx := newClientWithSandboxd(t, cfg.Settings.SandboxName)

	file := filepath.Join(t.TempDir(), "out.jsonl")
	require.NoError(t, os.WriteFile(file, []byte(strings.ReplaceAll(transcript, "SESSION", thread.ID.String())), 0o600))
	procName := runProcPrefix + RunnerPi + "-" + uuid.NewString()[:8]
	require.NoError(t, bx.ExecProcess(context.Background(), cfg.Settings.SandboxName, procName, "cat "+file+"; exit "+exitCode, nil, 0, ""))
	waitDone(t, bx, cfg.Settings.SandboxName, procName)

	return &harnessRun{db: database.DB, cfg: &cfg, h: harnessForProcess(procName),
		threadID: thread.ID, parentID: parent.ID, procName: procName}, bx, thread
}

func runRows(t *testing.T, parentID uuid.UUID) []model.AgentMessageLog {
	t.Helper()
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.Where("parent_user_message_id = ?", parentID).
		Order("created_at ASC").Find(&rows).Error)
	return rows
}

func TestPiRun_TranscriptBecomesRowsAndPinsTheThread(t *testing.T) {
	run, bx, thread := seedPiRun(t, piTranscript, "0")

	require.NoError(t, run.replayLogs(context.Background(), bx))
	ok := run.finalizeExit(context.Background(), bx, nil)
	assert.True(t, ok)

	rows := runRows(t, run.parentID)
	var kinds, contents []string
	for _, r := range rows {
		kinds = append(kinds, r.Kind)
		contents = append(contents, r.Content)
		assert.Equal(t, RunnerPi, r.RunnerUsed)
		assert.Equal(t, model.OH_MSG_ROLE_ASSISTANT, r.Role)
	}
	assert.Equal(t, []string{
		model.OH_MSG_KIND_STEP_START,
		model.OH_MSG_KIND_TOOL_USE,
		model.OH_MSG_KIND_RESULT,
		model.OH_MSG_KIND_STEP_START,
		model.OH_MSG_KIND_ASSISTANT_TEXT,
		model.OH_MSG_KIND_RESULT,
	}, kinds)
	assert.Equal(t, []string{"", "bash — echo hi", "", "", "done", ""}, contents,
		"the prompt, the system prompt, tool output and the stderr warning are not messages")

	// The thread now belongs to pi, whatever the agent's runner becomes later.
	var stored model.AgentConvoThread
	require.NoError(t, database.DB.Where("id = ?", thread.ID).First(&stored).Error)
	assert.Equal(t, piSessionPrefix+thread.ID.String(), stored.ExternalThreadId)
	run.cfg.Settings.Runner = RunnerOpencode
	assert.Equal(t, RunnerPi, harnessForThread(run.cfg, stored.ExternalThreadId).name())
}

func TestPiRun_ReplayAfterRestartSkipsStoredRows(t *testing.T) {
	run, bx, _ := seedPiRun(t, piTranscript, "0")
	require.NoError(t, run.replayLogs(context.Background(), bx))
	before := runRows(t, run.parentID)
	require.Len(t, before, 6)

	// A restart replays the whole output; nothing may be stored twice.
	again := *run
	again.skip = replaySkipper{remaining: len(before)}
	require.NoError(t, again.replayLogs(context.Background(), bx))
	assert.Len(t, runRows(t, run.parentID), 6)
}

func TestPiRun_FailedExitReportsWhatPiPrinted(t *testing.T) {
	run, bx, _ := seedPiRun(t, piMissingMessage+"\n", "127")

	require.NoError(t, run.replayLogs(context.Background(), bx))
	ok := run.finalizeExit(context.Background(), bx, nil)
	assert.False(t, ok)

	rows := runErrorRows(t, run.parentID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "exit_code=127")
	assert.Contains(t, rows[0].Content, "pi is not installed in this sandbox")
	assert.Equal(t, RunnerPi, rows[0].RunnerUsed)
	assert.Len(t, runRows(t, run.parentID), 1, "the diagnostic line itself is not an assistant message")
}

func TestPiRun_ModelErrorWithCleanExitStoresAnErrorRow(t *testing.T) {
	transcript := `{"type":"session","version":3,"id":"SESSION"}
{"type":"turn_start"}
{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"402 credit limit exceeded"},"toolResults":[]}
{"type":"agent_end","messages":[{"role":"assistant","content":[],"stopReason":"error","errorMessage":"402 credit limit exceeded"}],"willRetry":false}
{"type":"agent_settled","aborted":false}
`
	run, bx, _ := seedPiRun(t, transcript, "0")
	require.NoError(t, run.replayLogs(context.Background(), bx))
	run.finalizeExit(context.Background(), bx, nil)

	rows := runErrorRows(t, run.parentID)
	require.Len(t, rows, 1)
	assert.Equal(t, "Agent error: 402 credit limit exceeded", rows[0].Content)
	assert.Equal(t, model.OH_MSG_STATUS_ERRORED, rows[0].Status)
	// lastRunError is how a delegation learns that a clean exit was a failure.
	assert.Equal(t, "Agent error: 402 credit limit exceeded", lastRunError(database.DB, run.parentID))
}
