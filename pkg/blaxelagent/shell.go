package blaxelagent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ShellCommandTimeout bounds one shell command run from the agent page.
// Blaxel kills the process at this limit, and the server stops waiting at the
// same limit, so a hung command cannot hold the HTTP request open forever.
const ShellCommandTimeout = 5 * time.Minute

// ShellOutputLimit caps each of stdout and stderr in the response, so a noisy
// command cannot produce an unbounded response body.
const ShellOutputLimit = 64 * 1024

// ErrShellCommandTimedOut means the command did not finish within ShellCommandTimeout.
var ErrShellCommandTimedOut = errors.New("command timed out")

// ShellResult is the outcome of one shell command in an agent sandbox.
type ShellResult struct {
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	ExitCode        int    `json:"exit_code"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
}

// truncateOutput keeps the last ShellOutputLimit bytes of s. The end of the
// output usually holds the error or the final result.
func truncateOutput(s string) (string, bool) {
	if len(s) <= ShellOutputLimit {
		return s, false
	}
	return s[len(s)-ShellOutputLimit:], true
}

// RunShellCommand runs one bash command in the sandbox, waits for it to
// finish, and returns its stdout, stderr, and exit code.
//
// The whole run (start, wait, and log fetch) shares one ShellCommandTimeout
// deadline, so retries inside the Blaxel helpers cannot stretch the request
// past it. Hitting the deadline returns ErrShellCommandTimedOut.
//
// The command and its output are not logged: users run these commands to log
// in to CLI tools, so they can contain credentials.
func RunShellCommand(ctx context.Context, sandbox, command string) (ShellResult, error) {
	bx, err := sandboxClient()
	if err != nil {
		return ShellResult{}, err
	}
	procName := "shell-" + uuid.NewString()

	runCtx, cancel := context.WithTimeout(ctx, ShellCommandTimeout)
	defer cancel()

	// keepAlive prevents Blaxel auto-suspend while the command runs.
	if err := bx.ExecProcess(runCtx, sandbox, procName,
		"bash -c "+shellSingleQuote(command), nil, true, ShellCommandTimeout, sandboxWorkDir); err != nil {
		// The start request may have reached Blaxel before the deadline hit.
		if isShellDeadline(runCtx, err) {
			killShellProcess(bx, sandbox, procName)
		}
		return ShellResult{}, shellRunError(runCtx, "start command", err)
	}
	status, err := bx.WaitProcess(runCtx, sandbox, procName, ShellCommandTimeout)
	if err != nil {
		killShellProcess(bx, sandbox, procName)
		return ShellResult{}, shellRunError(runCtx, "wait for command", err)
	}

	stdout, stderr, err := bx.GetProcessLogs(runCtx, sandbox, procName)
	if err != nil {
		return ShellResult{}, shellRunError(runCtx, "get command output", err)
	}
	result := ShellResult{ExitCode: status.ExitCode}
	result.Stdout, result.StdoutTruncated = truncateOutput(stdout)
	result.Stderr, result.StderrTruncated = truncateOutput(stderr)
	return result, nil
}

// isShellDeadline reports whether err came from the run hitting
// ShellCommandTimeout, either through runCtx expiring or through
// WaitProcess's own deadline check.
func isShellDeadline(runCtx context.Context, err error) bool {
	return errors.Is(runCtx.Err(), context.DeadlineExceeded) ||
		errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(err.Error(), "timed out")
}

// shellRunError maps a deadline hit to ErrShellCommandTimedOut and wraps any
// other error with the step that failed.
func shellRunError(runCtx context.Context, step string, err error) error {
	if isShellDeadline(runCtx, err) {
		return ErrShellCommandTimedOut
	}
	return fmt.Errorf("%s: %w", step, err)
}

// killShellProcess kills the command after a failed or timed-out run. It uses
// a fresh context because the run and request contexts may already be done.
func killShellProcess(bx *SandboxClient, sandbox, procName string) {
	killCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if kerr := bx.KillProcess(killCtx, sandbox, procName); kerr != nil && !errors.Is(kerr, ErrProcessNotFound) {
		log.Printf("shell: kill %s in sandbox %q failed: %v", procName, sandbox, kerr)
	}
}
