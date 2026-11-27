package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTruncateOutputKeepsTail(t *testing.T) {
	out, truncated := truncateOutput("short")
	assert.Equal(t, "short", out)
	assert.False(t, truncated)

	long := strings.Repeat("a", ShellOutputLimit) + "END"
	out, truncated = truncateOutput(long)
	assert.True(t, truncated)
	assert.Len(t, out, ShellOutputLimit)
	assert.True(t, strings.HasSuffix(out, "END"), "the tail of the output should be kept")
}

func TestShellRunErrorMapsDeadlineToTimeout(t *testing.T) {
	live := context.Background()
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()

	// The run context expired, even though the helper returned a wrapped error.
	assert.ErrorIs(t, shellRunError(expired, "get command output", errors.New("boom")), ErrShellCommandTimedOut)
	// A retry loop surfaced the deadline error itself.
	assert.ErrorIs(t, shellRunError(live, "start command", fmt.Errorf("exec: %w", context.DeadlineExceeded)), ErrShellCommandTimedOut)
	// WaitProcess hit its own deadline check.
	assert.ErrorIs(t, shellRunError(live, "wait for command", errors.New("wait process x: timed out after 5m0s")), ErrShellCommandTimedOut)

	// Other errors are wrapped with the failing step, including a cancelled request.
	err := shellRunError(live, "start command", context.Canceled)
	assert.NotErrorIs(t, err, ErrShellCommandTimedOut)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Contains(t, err.Error(), "start command")
}
