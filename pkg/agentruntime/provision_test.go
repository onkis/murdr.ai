package agentruntime

import (
	"testing"

	"tiga-bot/pkg/model"
)

// TestMapSandboxStatus fixes the mapping from a container state to an agent status.
// Only an exited or dead container maps to ERRORED. A missing sandbox maps to NOTFOUND.
func TestMapSandboxStatus(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"running", model.OH_AGENT_STATUS_RUNNING},
		{"RUNNING", model.OH_AGENT_STATUS_RUNNING}, // The mapping ignores letter case.
		{"created", model.OH_AGENT_STATUS_STARTING},
		{"restarting", model.OH_AGENT_STATUS_STARTING}, // For example after a memory-limit kill.
		{"exited", model.OH_AGENT_STATUS_ERRORED},
		{"dead", model.OH_AGENT_STATUS_ERRORED},
		{"removing", model.OH_AGENT_STATUS_DELETING},
		{"paused", model.OH_AGENT_STATUS_DEACTIVATED},
		{"not-found", model.OH_AGENT_STATUS_NOTFOUND},
		{"", model.OH_AGENT_STATUS_NOTFOUND},
		{"some-future-state", model.OH_AGENT_STATUS_STARTING}, // An unknown state maps to STARTING.
	}
	for _, tc := range cases {
		if got := MapSandboxStatus(tc.raw); got != tc.want {
			t.Errorf("MapSandboxStatus(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

// TestLiveStatusNoSandbox checks the early return. An empty sandbox name maps to NOTFOUND without a request to the engine.
func TestLiveStatusNoSandbox(t *testing.T) {
	if got := LiveStatus(nil, ""); got != model.OH_AGENT_STATUS_NOTFOUND {
		t.Errorf("LiveStatus(empty name) = %d, want %d", got, model.OH_AGENT_STATUS_NOTFOUND)
	}
}
