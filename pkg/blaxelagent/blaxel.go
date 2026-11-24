package blaxelagent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	blaxel "github.com/blaxel-ai/sdk-go"
	"github.com/blaxel-ai/sdk-go/option"
)

// sandboxWorkDir is the cwd for runner processes in sandboxes.
// infra/agent-base.Dockerfile creates this directory.
// Bootstrap execs pass "" to keep the default container cwd.
const sandboxWorkDir = "/home/workspace"

// These errors identify missing sandboxes and processes.
// Callers use these errors to select HTTP responses.
//
// worker.go declares ErrFileNotFound for use in this package.
var (
	ErrSandboxNotFound = errors.New("sandbox not found")
	ErrProcessNotFound = errors.New("sandbox process not found")
)

// SandboxClient runs agent sandboxes and talks to the sandbox-api daemon inside them.
// sandboxClient() creates one instance for each process.
//
// Lifecycle (create, status, delete) goes to the Docker engine; see dockersandbox.go.
// Process and filesystem calls go to sandbox-api over HTTP. sandbox-api is
// Blaxel's open-source daemon, so the Blaxel Go SDK serves as its HTTP client;
// nothing here uses a Blaxel account or Blaxel's cloud.
type SandboxClient struct {
	eng engineAPI
	sdk blaxel.Client
	cfg sandboxSettings
	// networked is true when this process is a compose container that joins
	// sandbox networks. self is then its own container.
	networked bool
	self      sandboxPeer
}

var (
	bxOnce   sync.Once
	bxClient *SandboxClient
	bxErr    error
)

// sandboxClient returns the process-wide sandbox client.
// The first call creates it from SANDBOX_RUNTIME and the Docker engine at
// DOCKER_HOST (default: the local socket). While SANDBOX_RUNTIME is unset the
// function caches and returns an error, and callers treat sandboxes as turned off.
func sandboxClient() (*SandboxClient, error) {
	bxOnce.Do(func() {
		cfg, err := loadSandboxSettings()
		if err != nil {
			bxErr = err
			return
		}
		eng, err := newEngineClient()
		if err != nil {
			bxErr = fmt.Errorf("docker engine client: %w", err)
			return
		}
		b := newSandboxClient(eng, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if peers, err := b.listPeers(ctx); err == nil {
			hostname, _ := os.Hostname()
			b.self, b.networked = findSelfPeer(peers, hostname)
		}
		bxClient = b
	})
	return bxClient, bxErr
}

// newSandboxClient builds a client on the given engine. The SDK client carries
// no credentials: sandbox-api has none, and each call sets its own base URL.
func newSandboxClient(eng engineAPI, cfg sandboxSettings) *SandboxClient {
	return &SandboxClient{
		eng: eng,
		sdk: blaxel.NewClient(option.WithAPIKey("unused"), option.WithWorkspace("unused"), option.WithMaxRetries(0)),
		cfg: cfg,
	}
}

// isNotFound returns true when err is an HTTP 404 from sandbox-api.
// The SDK wraps API errors in *blaxel.Error, which has a StatusCode field.
// sandbox-api answers 404 for a process or file that does not exist.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *blaxel.Error
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == 404
	}
	// As a fallback, search the string for 404 or "not found".
	msg := err.Error()
	return strings.Contains(msg, "404") || strings.Contains(msg, "not found")
}

// ProcessStatus contains the SDK process state that runOneMessage uses to identify completion and success.
type ProcessStatus struct {
	Done     bool
	ExitCode int
}

// sandboxInstance returns an SDK handle on sandbox-api in the named sandbox,
// for process and filesystem calls. It returns ErrSandboxNotFound when the
// sandbox does not exist.
func (b *SandboxClient) sandboxInstance(ctx context.Context, sandboxName string) (*blaxel.SandboxInstance, error) {
	base, err := b.sandboxURL(ctx, sandboxName)
	if err != nil {
		return nil, err
	}
	return b.sdk.Sandboxes.FromSession(blaxel.SessionWithToken{Name: sandboxName, URL: base}), nil
}

// streamLineCap is the maximum log-line size that streamProcessLogs buffers before bufio.Scanner stops.
// The SDK default limit is 64 KiB (bufio.MaxScanTokenSize).
// An opencode --format json tool_use event can exceed this limit and stop the stream with "bufio.Scanner: token too long".
// The 8 MiB limit supports expected tool output and limits memory use.
// Larger lines use the GetLogs replay path in opencodeRun.recoverViaReplay.
const streamLineCap = 8 << 20

// streamHTTPClient serves streamProcessLogs.
// It has no timeout because the request context cancels the long-lived log stream.
var streamHTTPClient = &http.Client{}

// blaxelStreamOptions contains the parts of the SDK ProcessStreamOptions that opencode log streaming uses.
// OnLog receives each log line after removal of the transport stdout:/stderr: prefix, as in the SDK.
// OnError receives a stream-level failure after the stream ends.
type blaxelStreamOptions struct {
	OnLog   func(line string)
	OnError func(err error)
}

// streamControl provides the SDK StreamControl behavior.
// Close() cancels the context and stops the stream.
// Wait() blocks until the stream goroutine drains and exits.
type streamControl struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Close stops the stream and permits repeated calls.
func (s *streamControl) Close() { s.cancel() }

// Wait blocks until the stream goroutine exits because of process exit, EOF, or Close.
func (s *streamControl) Wait() { <-s.done }

// streamProcessLogs streams sandbox process logs in real time.
// It calls opts.OnLog for each line after it removes the transport stdout:/stderr: prefix and skips [keepalive] heartbeats.
// It calls opts.OnError for a stream-level read failure.
// This function replaces the SDK SandboxInstanceProcessService.StreamLogs because its default bufio.Scanner has a 64 KiB token limit.
// One larger opencode JSON line stops the SDK stream.
// This function increases the scanner buffer to streamLineCap.
//
// The HTTP request matches the SDK exactly: GET {sandbox URL}/process/{name}/
// logs/stream with the two headers that SDK API-key authentication sets:
// `Authorization: Bearer <key>` (option.WithAPIKey) and `x-blaxel-workspace`
// (option.WithWorkspace). It resolves the per-sandbox base URL as FsStatPath does: Sandboxes.Get → Metadata.URL.
//
// A non-nil error means that the stream did not start, and the caller treats this error as fatal.
// After the stream starts, opts.OnError receives read failures.
func (b *SandboxClient) streamProcessLogs(ctx context.Context, sandbox, procName string, opts blaxelStreamOptions) (*streamControl, error) {
	base, err := b.sandboxURL(ctx, sandbox)
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("stream logs %q: %w", procName, err)
	}
	streamURL := fmt.Sprintf("%s/process/%s/logs/stream", base, procName)

	sctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, streamURL, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stream logs %q: new request: %w", procName, err)
	}
	resp, err := streamHTTPClient.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("stream logs %q: connect: %w", procName, err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("stream logs %q: unexpected status %d: %s",
			procName, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	ctrl := &streamControl{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(ctrl.done)
		defer cancel()
		defer resp.Body.Close()
		// Close() cancels sctx and releases the read with a context error.
		// Suppress this normal stop error because it is not a stream failure.
		scanStreamLogs(resp.Body, func() bool { return sctx.Err() != nil }, opts)
	}()
	return ctrl, nil
}

// scanStreamLogs reads each line from the sandbox-api process-log stream in r.
// Its streamLineCap buffer prevents an opencode line larger than 64 KiB from stopping the stream.
// It skips [keepalive] heartbeats and removes stdout:/stderr: prefixes before it calls OnLog.
// It reports a read error to OnError unless cancelled() is true after a deliberate Close.
// This separate function permits buffer tests without a live sandbox.
func scanStreamLogs(r io.Reader, cancelled func() bool, opts blaxelStreamOptions) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), streamLineCap)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "[keepalive]"):
			continue
		case strings.HasPrefix(line, "stdout:"):
			if opts.OnLog != nil {
				opts.OnLog(strings.TrimPrefix(line, "stdout:"))
			}
		case strings.HasPrefix(line, "stderr:"):
			if opts.OnLog != nil {
				opts.OnLog(strings.TrimPrefix(line, "stderr:"))
			}
		default:
			if opts.OnLog != nil {
				opts.OnLog(line)
			}
		}
	}
	if err := scanner.Err(); err != nil && (cancelled == nil || !cancelled()) {
		if opts.OnError != nil {
			opts.OnError(err)
		}
	}
}

// ExecProcess starts a process in the named sandbox.
// It does not wait for completion. Call WaitProcess to wait.
// `keepAlive=true` is a sandbox-api flag that also changes its timeout default; see `timeout`.
// The `env` slice must use "KEY=value" format.
// The function converts it to the SDK map[string]string format.
//
// `timeout` is the server-side process auto-kill limit.
// When keepAlive=true, sandbox-api uses 600s (10 minutes) if no timeout is set.
// Set this value explicitly, or sandbox-api silently stops long runs after 10 minutes.
// sandbox-api can stop the process before the local wait or stream detects it.
// This action can cause a truncated or missing response file.
// Runner paths pass maxRunTime to align the server limit with the Go run limit.
// Bootstrap passes a shorter provisioning limit.
// A value <= 0 maps to sandbox-api's "0 = infinite, no auto-kill".
//
// `workdir` sets the process cwd in the sandbox.
// Pass "" to keep the default container cwd for the bootstrap exec.
// Per-message runner execs pass sandboxWorkDir.
func (b *SandboxClient) ExecProcess(ctx context.Context, sandbox, name, command string, env []string, keepAlive bool, timeout time.Duration, workdir string) error {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return err
	}

	// Convert []string "KEY=value" pairs to map[string]string values.
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}
	params := blaxel.ProcessRequestParam{
		Name:              blaxel.String(name),
		Command:           command,
		Env:               envMap,
		KeepAlive:         blaxel.Bool(keepAlive),
		Timeout:           blaxel.Int(blaxelTimeoutSecs(timeout)),
		WaitForCompletion: blaxel.Bool(false),
	}
	if workdir != "" {
		params.WorkingDir = blaxel.String(workdir)
	}

	err = func() error {
		_, e := inst.Process.New(ctx, params)
		return e
	}()
	if err != nil {
		return fmt.Errorf("exec process %q in sandbox %q: %w", name, sandbox, err)
	}
	return nil
}

// blaxelTimeoutSecs converts a process time limit to sandbox-api's Timeout field.
// Timeout uses seconds, and 0 means infinite with no auto-kill.
// Thus, a nonpositive duration maps to 0. A positive duration rounds up so
// that a sub-second limit cannot truncate to 0 and become infinite.
func blaxelTimeoutSecs(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d + time.Second - 1) / time.Second)
}

// WaitProcess blocks until the named process finishes or `timeout` expires.
// It returns the final ProcessStatus with Done=true after completion.
// It returns a non-nil error if the wait fails or times out.
func (b *SandboxClient) WaitProcess(ctx context.Context, sandbox, name string, timeout time.Duration) (ProcessStatus, error) {
	// Track the deadline directly.
	// SandboxInstanceProcessService.Wait uses the same polling pattern in sandboxinstance.go but requires a *SandboxInstance.
	deadline := time.Now().Add(timeout)
	for {
		if time.Now().After(deadline) {
			return ProcessStatus{}, fmt.Errorf("wait process %q in %q: timed out after %s", name, sandbox, timeout)
		}
		select {
		case <-ctx.Done():
			return ProcessStatus{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		status, err := b.GetProcess(ctx, sandbox, name)
		if err != nil {
			return ProcessStatus{}, err
		}
		if status.Done {
			return status, nil
		}
	}
}

// GetProcess returns the current ProcessStatus.
// WaitProcess uses it, and runOneMessage uses it for individual exit-code reads.
func (b *SandboxClient) GetProcess(ctx context.Context, sandbox, name string) (ProcessStatus, error) {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return ProcessStatus{}, err
	}

	var proc *blaxel.ProcessResponse
	err = func() error {
		var e error
		proc, e = inst.Process.Get(ctx, name)
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return ProcessStatus{}, ErrProcessNotFound
		}
		return ProcessStatus{}, fmt.Errorf("get process %q in sandbox %q: %w", name, sandbox, err)
	}

	// The SDK uses these ProcessResponseStatus constants:
	//   running | completed | failed | killed | stopped
	// "running" is not complete. All other values are final.
	done := proc.Status != blaxel.ProcessResponseStatusRunning
	return ProcessStatus{
		Done:     done,
		ExitCode: int(proc.ExitCode),
	}, nil
}

// KillProcess terminates a sandbox process with SIGKILL.
// StopRun uses it to end a runaway agent turn.
// The SDK also supplies Process.Stop for a graceful SIGTERM, which this package does not use.
// A stop must end an output loop immediately.
//
// The function returns ErrProcessNotFound if the process no longer exists.
func (b *SandboxClient) KillProcess(ctx context.Context, sandbox, name string) error {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return err
	}

	err = func() error {
		_, e := inst.Process.Kill(ctx, name)
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return ErrProcessNotFound
		}
		return fmt.Errorf("kill process %q in sandbox %q: %w", name, sandbox, err)
	}
	return nil
}

// GetProcessLogs returns the captured stdout/stderr of a sandbox process, which usually finished.
// The logs identify the command that caused an install or removal script to fail.
// The exit code alone does not identify that command.
func (b *SandboxClient) GetProcessLogs(ctx context.Context, sandbox, name string) (stdout, stderr string, err error) {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return "", "", err
	}

	var logs *blaxel.ProcessLogs
	err = func() error {
		var e error
		logs, e = inst.Process.GetLogs(ctx, name)
		return e
	}()
	if err != nil {
		return "", "", fmt.Errorf("get logs %q in sandbox %q: %w", name, sandbox, err)
	}
	return logs.Stdout, logs.Stderr, nil
}

// FsStat contains the stat metadata that DownloadFile uses.
type FsStat struct {
	Size      int64
	IsDir     bool
	IsSymlink bool
}

// FsWrite writes `body` to `path` in `sandbox`.
// The sandbox-api filesystem Write endpoint creates the necessary parent directories.
//
// The SDK Write method accepts a content string, so this function converts body to a UTF-8 string.
// For binary content, use WriteBinary through SandboxInstance directly.
// This wrapper supports text files, such as configuration files, prompts, and task files, for which string conversion is safe.
func (b *SandboxClient) FsWrite(ctx context.Context, sandbox, path string, body []byte) error {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return err
	}

	err = func() error {
		_, e := inst.FS.Write(ctx, path, string(body))
		return e
	}()
	if err != nil {
		return fmt.Errorf("fs write %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}

// FsWriteBinary writes raw bytes to `path` in `sandbox` through the sandbox-api filesystem multipart upload endpoint.
// Use it for images, PDFs, archives, and other attachments that FsWrite UTF-8 conversion can corrupt.
func (b *SandboxClient) FsWriteBinary(ctx context.Context, sandbox, path string, body []byte) error {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return err
	}
	err = func() error {
		_, e := inst.FS.WriteBinary(ctx, path, body, "")
		return e
	}()
	if err != nil {
		return fmt.Errorf("fs write binary %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}

// FsRead returns the contents of `path` in `sandbox`.
// It returns ErrFileNotFound if the path does not exist.
//
// This function uses the sandbox-api text Read API, which serializes content as a Go string.
// This serialization loses non-UTF-8 bytes.
// Use FsReadBinary for arbitrary file contents, such as images, archives, and downloads.
func (b *SandboxClient) FsRead(ctx context.Context, sandbox, path string) ([]byte, error) {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return nil, err
	}

	var content string
	err = func() error {
		var e error
		content, e = inst.FS.Read(ctx, path)
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return nil, ErrFileNotFound
		}
		return nil, fmt.Errorf("fs read %q in sandbox %q: %w", path, sandbox, err)
	}
	return []byte(content), nil
}

// FsReadBinary returns the raw bytes of `path` in `sandbox`.
// It returns ErrFileNotFound if the path does not exist.
//
// Unlike FsRead, this function calls the SDK ReadBinary method.
// ReadBinary sets Accept: application/octet-stream and returns []byte directly.
// This behavior protects arbitrary downloads from corruption by UTF-8 string conversion.
func (b *SandboxClient) FsReadBinary(ctx context.Context, sandbox, path string) ([]byte, error) {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		return nil, err
	}

	var data []byte
	err = func() error {
		var e error
		data, e = inst.FS.ReadBinary(ctx, path)
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return nil, ErrFileNotFound
		}
		return nil, fmt.Errorf("fs read binary %q in sandbox %q: %w", path, sandbox, err)
	}
	return data, nil
}

// FsStatPath returns size and type information for `path`.
// It returns ErrFileNotFound if the path does not exist.
//
// The sandbox-api filesystem API does not provide a dedicated stat endpoint.
// This function creates a SandboxFilesystemService for the sandbox base URL, as SandboxInstance does internally.
// Get returns FilesystemReadWithContent for a file and includes Size.
// Get returns Directory for a directory.
// The JSON presence markers in the union identify the response type.
//
// The response does not directly identify symlinks, so IsSymlink is always false.
// If necessary, ExecProcess can run `stat -L`.
//
// The FsStatPath name prevents a conflict with the FsStat return type.
func (b *SandboxClient) FsStatPath(ctx context.Context, sandbox, path string) (FsStat, error) {
	fsSvc, err := b.sandboxFS(ctx, sandbox)
	if err != nil {
		return FsStat{}, err
	}

	// Get returns SandboxFilesystemGetResponseUnion.
	// The union contains Directory for a directory or FilesystemReadWithContent for a file.
	var res *blaxel.SandboxFilesystemGetResponseUnion
	err = func() error {
		var e error
		res, e = fsSvc.Get(ctx, path, blaxel.SandboxFilesystemGetParams{})
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return FsStat{}, ErrFileNotFound
		}
		return FsStat{}, fmt.Errorf("fs stat %q in sandbox %q: %w", path, sandbox, err)
	}

	// A Directory response has Files and Subdirectories fields.
	// A FilesystemReadWithContent response has Content, Size, Permissions, and other fields.
	// The JSON presence markers distinguish these responses.
	// All generated Stainless SDKs set these markers during unmarshal.
	if res.JSON.Files.Valid() || res.JSON.Subdirectories.Valid() {
		return FsStat{IsDir: true}, nil
	}

	return FsStat{
		Size:  res.Size,
		IsDir: false,
	}, nil
}

// sandboxFS returns the SDK's raw filesystem service for the named sandbox.
// FsStatPath and FsListDir need its Get call, whose response tells a file from
// a directory; SandboxInstance does not expose it.
func (b *SandboxClient) sandboxFS(ctx context.Context, sandbox string) (blaxel.SandboxFilesystemService, error) {
	base, err := b.sandboxURL(ctx, sandbox)
	if err != nil {
		return blaxel.SandboxFilesystemService{}, err
	}
	opts := append(append([]option.RequestOption{}, b.sdk.Options...), option.WithBaseURL(base))
	return blaxel.NewSandboxFilesystemService(opts...), nil
}

// FsDirEntry is one direct child of a directory that FsListDir returns.
type FsDirEntry struct {
	Name  string
	Path  string
	Size  int64
	IsDir bool
}

// FsListDir returns the direct children of directory `path` in `sandbox`.
// It uses the same sandbox-specific filesystem Get method as FsStatPath.
// For a directory, the response union contains Files and Subdirectories.
// It returns ErrFileNotFound if the path does not exist.
// It returns ErrNotADirectory if the path is a regular file.
// The function builds child paths from the parent path and entry name instead of the server Path field.
func (b *SandboxClient) FsListDir(ctx context.Context, sandbox, path string) ([]FsDirEntry, error) {
	fsSvc, err := b.sandboxFS(ctx, sandbox)
	if err != nil {
		return nil, err
	}

	var res *blaxel.SandboxFilesystemGetResponseUnion
	err = func() error {
		var e error
		res, e = fsSvc.Get(ctx, path, blaxel.SandboxFilesystemGetParams{})
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return nil, ErrFileNotFound
		}
		return nil, fmt.Errorf("fs list %q in sandbox %q: %w", path, sandbox, err)
	}

	// A file response has Content, and a directory response has Files or Subdirectories.
	// An empty directory can have neither list.
	// Thus, only a Content marker identifies a path that is not a directory.
	if res.JSON.Content.Valid() && !res.JSON.Files.Valid() && !res.JSON.Subdirectories.Valid() {
		return nil, ErrNotADirectory
	}

	entries := []FsDirEntry{}
	base := strings.TrimSuffix(path, "/")
	for _, f := range res.Files {
		entries = append(entries, FsDirEntry{
			Name:  f.Name,
			Path:  base + "/" + f.Name,
			Size:  f.Size,
			IsDir: false,
		})
	}
	for _, d := range res.Subdirectories {
		entries = append(entries, FsDirEntry{
			Name:  d.Name,
			Path:  base + "/" + d.Name,
			IsDir: true,
		})
	}
	return entries, nil
}

// FsDelete removes `path` in `sandbox` and is idempotent.
func (b *SandboxClient) FsDelete(ctx context.Context, sandbox, path string) error {
	inst, err := b.sandboxInstance(ctx, sandbox)
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return nil // The missing sandbox also means that the path is missing.
		}
		return err
	}

	err = func() error {
		_, e := inst.FS.RM(ctx, path, false)
		return e
	}()
	if err != nil {
		if isNotFound(err) {
			return nil // The path is already missing.
		}
		return fmt.Errorf("fs delete %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}
