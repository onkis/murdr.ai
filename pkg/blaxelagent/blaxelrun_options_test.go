package blaxelagent

import (
	"encoding/json"
	"testing"
	"time"

	blaxel "github.com/blaxel-ai/sdk-go"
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

func TestBlaxelTimeoutSecs(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int64
	}{
		{0, 0},
		{-time.Second, 0},
		{-time.Hour, 0},
		// A sub-second limit must not truncate to 0, which Blaxel reads as infinite.
		{time.Millisecond, 1},
		{500 * time.Millisecond, 1},
		{time.Second, 1},
		{1500 * time.Millisecond, 2},
		{30 * time.Minute, 1800},
	}
	for _, c := range cases {
		require.Equal(t, c.want, blaxelTimeoutSecs(c.in), "blaxelTimeoutSecs(%v)", c.in)
	}
}

func TestOpencodeProcessParamsDefaultRun(t *testing.T) {
	p := opencodeProcessParams("scratch-opencode-abc", "opencode run", map[string]string{"K": "v"}, "", 30*time.Minute)

	require.Equal(t, int64(1800), p.Timeout.Value)
	require.True(t, p.KeepAlive.Value)
	require.False(t, p.WaitForCompletion.Value)
	require.Equal(t, "scratch-opencode-abc", p.Name.Value)
	require.Equal(t, sandboxWorkDir, p.WorkingDir.Value, "an empty WorkDir falls back to the sandbox workspace")
}

func TestOpencodeProcessParamsKeepsConfiguredWorkDir(t *testing.T) {
	p := opencodeProcessParams("p", "c", nil, "/custom", time.Minute)
	require.Equal(t, "/custom", p.WorkingDir.Value)
}

// A scheduled run passes 0 for "no limit". The field must still reach Blaxel:
// when Timeout is unset and keepAlive is true, Blaxel silently applies 600s and
// kills the run at exactly 10 minutes.
func TestOpencodeProcessParamsSendsExplicitZeroTimeout(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Minute} {
		p := opencodeProcessParams("p", "c", nil, "", d)

		raw, err := json.Marshal(p)
		require.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(raw, &body))
		require.Contains(t, body, "timeout", "timeout must be sent explicitly for %v: %s", d, raw)
		require.EqualValues(t, 0, body["timeout"])
		require.Equal(t, true, body["keepAlive"])
	}

	// Guard the guard: an unset Timeout is omitted from the body, so the
	// assertion above is what tells "explicit 0" apart from "Blaxel's 600s".
	p := opencodeProcessParams("p", "c", nil, "", 0)
	p.Timeout = blaxel.ProcessRequestParam{}.Timeout
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"timeout"`)
}
