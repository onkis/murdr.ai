package agentruntime

// This file holds the types a run shares with the code that drives pi (pirun.go).

const (
	// RunnerPi is the value of AgentMessageLog.RunnerUsed for every row a run
	// stores. Rows from before pi was the only runner hold "opencode".
	RunnerPi = "pi"

	// runProcPrefix starts the sandbox process name of every run; "pi" and a
	// random suffix follow ("scratch-pi-1a2b3c4d").
	runProcPrefix = "scratch-"
)

// parsedRow is one message row that an output line of pi produces.
type parsedRow struct {
	kind    string
	content string
	payload []byte
}

// lineEvents is everything one output line of pi means to a run.
// A line can mean nothing at all; the zero value says so.
type lineEvents struct {
	// rows are stored and published in order. The same line always gives the
	// same rows, which a replay relies on to skip rows it stored earlier.
	rows []parsedRow
	// delta is assistant text that streams before its row exists. It is shown
	// live and never stored; the assistant_text row replaces it.
	delta string
	// diag is a line that is not part of the conversation, such as a warning
	// pi wrote to stderr. It is logged, and the last one explains a
	// failed exit.
	diag string
}

// sandboxInputs is what prepareSandboxEnv works out for the files of a run.
type sandboxInputs struct {
	// Model is the agent's model as "provider/model".
	Model string
	// Provider is the provider key of the agent's model: anthropic, openai, xai or openrouter.
	Provider string
	// APIKey authenticates to the provider (BYOK) or to the LLM proxy.
	APIKey string
	// BYOKBaseURL is the endpoint a BYOK agent configured; it can be empty.
	BYOKBaseURL string
	// ProxyRoot is the origin of the LLM proxy. It is empty for a BYOK agent.
	ProxyRoot string
	// Tools says which optional tools this run gets.
	Tools toolFlags
	// AgentsMD is the global instruction file.
	AgentsMD string
}
