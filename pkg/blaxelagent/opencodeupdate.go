package blaxelagent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"tiga-bot/pkg/model"
)

// opencodeBinPath is the opencode binary in a sandbox.
// infra/agent-base.Dockerfile writes this path, and opencodeRunCmd runs it.
const opencodeBinPath = "/root/.opencode/bin/opencode"

// opencodeStagePath receives the new binary before the swap.
// It is in the directory of opencodeBinPath, not /tmp, so that the swap is a rename in one filesystem.
// A rename is atomic, and a running opencode process keeps its open inode. Therefore, an update does not interrupt a run.
const opencodeStagePath = opencodeBinPath + ".new"

// opencodeUpdateTimeout limits one sandbox operation.
// The binary is approximately 133 MB, so this value is larger than pluginInstallTimeout.
const opencodeUpdateTimeout = 5 * time.Minute

// OpencodeUpdateResult reports the outcome of one sandbox.
type OpencodeUpdateResult string

const (
	// OpencodeUpdated means that the sandbox received the new binary and that its checksum agrees.
	OpencodeUpdated OpencodeUpdateResult = "updated"
	// OpencodeAlreadyCurrent means that the sandbox already had this binary. No transfer occurred.
	OpencodeAlreadyCurrent OpencodeUpdateResult = "already-current"
	// OpencodeSkipped means that the sandbox does not run. A deleted or starting sandbox gives this result.
	OpencodeSkipped OpencodeUpdateResult = "skipped"
	// OpencodeFailed means that an operation or the checksum verification failed.
	OpencodeFailed OpencodeUpdateResult = "failed"
)

// UpdateSandboxOpencode replaces the opencode binary in one sandbox and verifies the result.
//
// A sandbox that exists never receives a new image, so it keeps the opencode binary of its creation time.
// This function gives such a sandbox the current binary without a rebuild.
//
// raw contains the binary, and wantSHA contains its full hexadecimal SHA-256.
// The caller reads both one time and uses them for each sandbox.
//
// The steps are:
//  1. Skip a sandbox that does not run.
//  2. Compare the checksum of the current binary. An equal checksum ends the operation without a transfer.
//     Therefore, the function is idempotent, and a second run is inexpensive.
//  3. Write the new binary beside the target, make it executable, and rename it over the target.
//  4. Compare the checksum again, so that a truncated transfer cannot pass.
//
// The result is always valid. An error gives OpencodeFailed or OpencodeSkipped with the reason.
func UpdateSandboxOpencode(ctx context.Context, sandbox string, raw []byte, wantSHA string) (OpencodeUpdateResult, error) {
	if sandbox == "" {
		return OpencodeFailed, fmt.Errorf("empty sandbox name")
	}
	if len(raw) == 0 || wantSHA == "" {
		return OpencodeFailed, fmt.Errorf("sandbox %q: no binary or checksum given", sandbox)
	}

	if status := LiveStatus(ctx, sandbox); status != model.OH_AGENT_STATUS_RUNNING {
		return OpencodeSkipped, fmt.Errorf("sandbox %q does not run (status %d)", sandbox, status)
	}

	bx, err := sandboxClient()
	if err != nil {
		return OpencodeFailed, err
	}

	procBase := "opencode-update-" + shortSandboxID(sandbox)

	// A nonzero exit means "not current": a different digest, or no binary at all. Both need the transfer.
	code, err := runOpencodeUpdateCmd(ctx, bx, sandbox, procBase+"-check", opencodeVerifyCmd(wantSHA))
	if err != nil {
		return OpencodeFailed, fmt.Errorf("sandbox %q: read current checksum: %w", sandbox, err)
	}
	if code == 0 {
		return OpencodeAlreadyCurrent, nil
	}

	if err := bx.FsWriteBinary(ctx, sandbox, opencodeStagePath, raw); err != nil {
		return OpencodeFailed, fmt.Errorf("sandbox %q: upload binary: %w", sandbox, err)
	}

	swap := "set -e" +
		" && chmod +x " + opencodeStagePath +
		" && mv -f " + opencodeStagePath + " " + opencodeBinPath +
		" && " + opencodeVerifyCmd(wantSHA)
	code, err = runOpencodeUpdateCmd(ctx, bx, sandbox, procBase+"-swap", swap)
	if err != nil {
		return OpencodeFailed, fmt.Errorf("sandbox %q: install binary: %w", sandbox, err)
	}
	if code != 0 {
		// `set -e` stops at the first failing step, so this covers a failed chmod or rename as well
		// as a digest that does not agree. The sandbox output names which one.
		out := logSandboxProcessOutput(ctx, bx, sandbox, procBase+"-swap")
		return OpencodeFailed, fmt.Errorf("sandbox %q: install exited %d, and %s does not have checksum %s: %s",
			sandbox, code, opencodeBinPath, wantSHA, snippet(out))
	}
	return OpencodeUpdated, nil
}

// opencodeVerifyCmd returns a command that exits 0 only when opencodeBinPath has the digest wantSHA.
//
// `sha256sum -c` reports through the exit code, so the caller does not read stdout. This matters because
// the Blaxel log transport can add a stream marker to a line, which would break a comparison of output text.
// --status suppresses the report, and a missing file also gives a nonzero exit.
func opencodeVerifyCmd(wantSHA string) string {
	return "echo " + shellSingleQuote(wantSHA+"  "+opencodeBinPath) + " | sha256sum -c --status"
}

// runOpencodeUpdateCmd runs one bash command in a sandbox and returns its exit code.
//
// A nonzero exit code is a normal result, not an error: the checksum commands report through it, and the
// pre-check exits nonzero for each sandbox that needs the transfer. Therefore this function stays quiet
// about a nonzero exit, and the caller logs the output of a step that had to succeed.
//
// The returned error covers only a transport failure, so the caller separates "the sandbox answered no"
// from "the sandbox did not answer".
//
// It is the runSandboxProcess of skills.go with opencodeUpdateTimeout, because the transfer is much
// larger than a plugin zip.
func runOpencodeUpdateCmd(ctx context.Context, bx *SandboxClient, sandbox, procName, cmd string) (int, error) {
	return runSandboxCmd(ctx, bx, sandbox, procName, cmd, opencodeUpdateTimeout)
}

// runSandboxCmd runs one bash command in a sandbox with the given timeout and returns its exit code.
// The rules of runOpencodeUpdateCmd apply: a nonzero exit code is not an error, and the returned
// error covers only a transport failure.
func runSandboxCmd(ctx context.Context, bx *SandboxClient, sandbox, procName, cmd string, timeout time.Duration) (int, error) {
	if err := bx.ExecProcess(ctx, sandbox, procName,
		"bash -c "+shellSingleQuote(cmd), nil, false, timeout, ""); err != nil {
		return 0, fmt.Errorf("start %s: %w", procName, err)
	}
	status, err := bx.WaitProcess(ctx, sandbox, procName, timeout)
	if err != nil {
		logSandboxProcessOutput(ctx, bx, sandbox, procName)
		return 0, fmt.Errorf("wait %s: %w", procName, err)
	}
	return status.ExitCode, nil
}

// shortSandboxID returns a process-name-safe fragment of a sandbox name.
// A sandbox name has the form "oh-<uuid>", so the fragment identifies the sandbox in a log line.
func shortSandboxID(sandbox string) string {
	s := strings.TrimPrefix(sandbox, "oh-")
	if len(s) > 8 {
		s = s[:8]
	}
	return s
}
