package agentruntime

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The web callers pass no options. They depend on the 30-minute
// default: a person is waiting, and a hung run must not hold the sandbox forever.
func TestNewRunOptionsDefaultsToThirtyMinutes(t *testing.T) {
	require.Equal(t, 30*time.Minute, newRunOptions(nil).processTimeout)
}

func TestWithProcessTimeoutOverridesDefault(t *testing.T) {
	require.Equal(t, time.Duration(0), newRunOptions([]RunOption{WithProcessTimeout(0)}).processTimeout)
	require.Equal(t, 5*time.Minute,
		newRunOptions([]RunOption{WithProcessTimeout(0), WithProcessTimeout(5 * time.Minute)}).processTimeout,
		"the last option wins")
}

func TestOpencodeProcessRequestDefaultRun(t *testing.T) {
	r := opencodeProcessRequest("scratch-opencode-abc", "opencode run", map[string]string{"K": "v"}, "", 30*time.Minute)

	require.Equal(t, int64(1800), r.TimeoutSeconds)
	require.Equal(t, "scratch-opencode-abc", r.Name)
	require.Equal(t, "opencode run", r.Command)
	require.Equal(t, map[string]string{"K": "v"}, r.Env)
	require.Equal(t, sandboxWorkDir, r.Workdir, "an empty WorkDir falls back to the sandbox workspace")
}

func TestOpencodeProcessRequestKeepsConfiguredWorkDir(t *testing.T) {
	r := opencodeProcessRequest("p", "c", nil, "/custom", time.Minute)
	require.Equal(t, "/custom", r.Workdir)
}

// A scheduled run passes 0 for "no limit", and sandboxd reads 0 that way.
func TestOpencodeProcessRequestNoLimit(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Minute} {
		require.Zero(t, opencodeProcessRequest("p", "c", nil, "", d).TimeoutSeconds, "timeout for %v", d)
	}
}
