package agentruntime

import (
	"context"
	"strings"

	"tiga-bot/pkg/model"
)

// This file holds the seam between a run and the agent harness that executes
// it in the sandbox. Two harnesses exist: opencode (opencoderun.go) and pi
// (pirun.go). Everything else in a run is shared: the sandbox process, the log
// stream, replay after a restart, stop, and the rows a run stores.

const (
	// RunnerOpencode and RunnerPi are the values of AgentSettings.Runner and of
	// AgentMessageLog.RunnerUsed. An empty Runner means RunnerOpencode.
	RunnerOpencode = "opencode"
	RunnerPi       = "pi"

	// piSessionPrefix marks a thread's ExternalThreadId as a pi session.
	// An opencode session ID never starts with it (those start with "ses_").
	piSessionPrefix = "pi:"

	// runProcPrefix starts the sandbox process name of every run; the harness
	// name and a random suffix follow ("scratch-pi-1a2b3c4d").
	runProcPrefix = "scratch-"
)

// parsedRow is one message row that a harness output line produces.
type parsedRow struct {
	kind    string
	content string
	payload []byte
}

// lineEvents is everything one harness output line means to a run.
// A line can mean nothing at all; the zero value says so.
type lineEvents struct {
	// rows are stored and published in order. The same line always gives the
	// same rows, which a replay relies on to skip rows it stored earlier.
	rows []parsedRow
	// sessionID names the harness session that produced the line, or is "".
	sessionID string
	// staleSession: the harness could not find the session it was told to resume.
	staleSession bool
	// delta is assistant text that streams before its row exists. It is shown
	// live and never stored; the assistant_text row replaces it.
	delta string
	// diag is a line that is not part of the conversation, such as a warning
	// the harness wrote to stderr. It is logged, and the last one explains a
	// failed exit.
	diag string
}

// sandboxInputs is what prepareSandboxEnv works out once for any harness.
type sandboxInputs struct {
	// Model is the agent's model as "provider/model".
	Model string
	// Provider is the provider key of the agent's model: anthropic, openai or xai.
	Provider string
	// APIKey authenticates to the provider (BYOK) or to the LLM proxy.
	APIKey string
	// BYOKBaseURL is the endpoint a BYOK agent configured; it can be empty.
	BYOKBaseURL string
	// ProxyRoot is the origin of the LLM proxy. It is empty for a BYOK agent.
	ProxyRoot string
	// Tools says which optional tools this run gets.
	Tools opencodeToolFlags
	// Subagents are the enabled runtime subagents (opencode only).
	Subagents []subagentDef
	// AgentsMD is the global instruction file.
	AgentsMD string
}

// harness is one agent program that can execute a run in the sandbox.
type harness interface {
	// name is the Runner value: it goes into RunnerUsed and the process name.
	name() string
	// writeFiles writes the configuration, instructions and tools of the harness.
	// Only a failure that makes the run impossible is returned.
	writeFiles(ctx context.Context, bx *SandboxClient, sandbox string, in sandboxInputs) error
	// command is the shell command of one attempt. sessionID is the thread's
	// stored session, "" for the first run of a conversation.
	command(sessionID string) string
	// env returns the harness's own process variables.
	env(modelName, threadID, sessionID string) map[string]string
	// parseLine interprets one output line. hasSession is true once the run
	// knows its session, whether stored before the run or adopted during it.
	parseLine(line string, hasSession bool) lineEvents
}

// harnessByName returns the harness for a Runner value; opencode is the default.
func harnessByName(runner string) harness {
	if runner == RunnerPi {
		return piHarness{}
	}
	return opencodeHarness{}
}

// harnessForThread picks the harness for a run in a thread.
//
// A thread stays on the harness that holds its conversation: each harness
// keeps the history in its own session store, so switching would make the
// agent forget the thread. Only a thread with no session yet follows the
// agent's Runner setting.
func harnessForThread(cfg *model.AgentConfig, externalThreadID string) harness {
	switch {
	case strings.HasPrefix(externalThreadID, piSessionPrefix):
		return piHarness{}
	case externalThreadID != "":
		return opencodeHarness{}
	}
	return harnessByName(cfg.Settings.Runner)
}

// harnessForProcess recovers the harness from a run's process name. Recovery
// after a restart uses it: the process name is stored before the process
// starts, while the thread's session may not be stored yet.
func harnessForProcess(procName string) harness {
	if strings.HasPrefix(procName, runProcPrefix+RunnerPi+"-") {
		return piHarness{}
	}
	return opencodeHarness{}
}

// NormalizeRunner maps a stored or submitted Runner value to one that exists.
// Anything but pi is opencode: agents created by earlier versions carry the
// names of runners that are gone ("claude", "openhands"), and they already run
// on opencode.
func NormalizeRunner(runner string) string {
	return harnessByName(runner).name()
}
