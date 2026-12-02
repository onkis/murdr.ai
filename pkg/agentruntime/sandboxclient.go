package agentruntime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"

	"tiga-bot/pkg/sandboxd/api"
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

// SandboxClient runs agent sandboxes and talks to sandboxd, the daemon inside them.
// sandboxClient() creates one instance for each process.
//
// Lifecycle (create, status, delete) goes to the Docker engine; see dockersandbox.go.
// Process and filesystem calls go to sandboxd over HTTP; pkg/sandboxd/api
// documents its routes. sandboxd has no authentication: the sandbox's own
// network is what keeps everything else away from it.
type SandboxClient struct {
	eng  engineAPI
	http *resty.Client
	cfg  sandboxSettings
	// networked is true when this process is a compose container that joins
	// sandbox networks. self is then its own container.
	networked bool
	self      sandboxPeer
}

var (
	clientOnce     sync.Once
	clientInstance *SandboxClient
	clientErr      error
)

// sandboxClient returns the process-wide sandbox client.
// The first call creates it from SANDBOX_RUNTIME and the Docker engine at
// DOCKER_HOST (default: the local socket). While SANDBOX_RUNTIME is unset the
// function caches and returns an error, and callers treat sandboxes as turned off.
func sandboxClient() (*SandboxClient, error) {
	clientOnce.Do(func() {
		cfg, err := loadSandboxSettings()
		if err != nil {
			clientErr = err
			return
		}
		eng, err := newEngineClient()
		if err != nil {
			clientErr = fmt.Errorf("docker engine client: %w", err)
			return
		}
		b := newSandboxClient(eng, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if peers, err := b.listPeers(ctx); err == nil {
			hostname, _ := os.Hostname()
			b.self, b.networked = findSelfPeer(peers, hostname)
		}
		clientInstance = b
	})
	return clientInstance, clientErr
}

// newSandboxClient builds a client on the given engine. The HTTP client has no
// timeout and no retries: every call carries its caller's context, and an
// output stream stays open for as long as its process runs.
func newSandboxClient(eng engineAPI, cfg sandboxSettings) *SandboxClient {
	return &SandboxClient{
		eng:  eng,
		http: resty.New().SetRetryCount(0),
		cfg:  cfg,
	}
}

// daemonError is a failed sandboxd request: the HTTP status and the error body.
type daemonError struct {
	Status  int
	Code    string
	Message string
}

func (e *daemonError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("sandboxd answered %d", e.Status)
	}
	return fmt.Sprintf("sandboxd answered %d (%s): %s", e.Status, e.Code, e.Message)
}

// isNotFound returns true when err is a 404 from sandboxd: a process or file
// that does not exist.
func isNotFound(err error) bool {
	var de *daemonError
	return errors.As(err, &de) && de.Status == http.StatusNotFound
}

// isDaemonCode returns true when err is a sandboxd error with the given code.
func isDaemonCode(err error, code string) bool {
	var de *daemonError
	return errors.As(err, &de) && de.Code == code
}

// request describes one sandboxd call.
type request struct {
	method string
	path   string
	query  url.Values
	// body is sent as JSON, or as it is when it is a []byte.
	body any
	// out receives the decoded JSON reply. Leave it nil to read raw bytes.
	out any
}

// call sends one request to sandboxd in the named sandbox and returns the raw
// reply body. It returns ErrSandboxNotFound when the sandbox does not exist and
// a *daemonError when sandboxd refuses the request.
func (b *SandboxClient) call(ctx context.Context, sandbox string, rq request) ([]byte, error) {
	base, err := b.sandboxURL(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	r := b.http.R().SetContext(ctx).SetError(&api.ErrorResponse{})
	if rq.query != nil {
		r.SetQueryParamsFromValues(rq.query)
	}
	switch body := rq.body.(type) {
	case nil:
	case []byte:
		r.SetHeader("Content-Type", "application/octet-stream").SetBody(body)
	default:
		r.SetHeader("Content-Type", "application/json").SetBody(body)
	}
	if rq.out != nil {
		r.SetResult(rq.out)
	}
	resp, err := r.Execute(rq.method, base+rq.path)
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, daemonErrorFrom(resp.StatusCode(), resp.Error())
	}
	return resp.Body(), nil
}

func daemonErrorFrom(status int, parsed any) *daemonError {
	de := &daemonError{Status: status}
	if er, ok := parsed.(*api.ErrorResponse); ok && er != nil {
		de.Code, de.Message = er.Error.Code, er.Error.Message
	}
	return de
}

func filePath(path string) url.Values { return url.Values{"path": {path}} }

// health asks sandboxd at base who it is. base is a sandbox URL, so this works
// before the sandbox is known to be ready.
func (b *SandboxClient) health(ctx context.Context, base string) (api.Health, error) {
	var h api.Health
	resp, err := b.http.R().SetContext(ctx).SetResult(&h).Get(base + "/v1/health")
	if err != nil {
		return h, err
	}
	if resp.IsError() {
		return h, fmt.Errorf("sandboxd answered %d", resp.StatusCode())
	}
	if h.Name != api.DaemonName {
		return h, fmt.Errorf("port %s is not answered by sandboxd; the sandbox image predates it", sandboxAPIPort)
	}
	if h.API != api.APIVersion {
		return h, fmt.Errorf("sandboxd speaks API %d, this server speaks %d; rebuild the agent image with `make build-agent-image`", h.API, api.APIVersion)
	}
	return h, nil
}

// ProcessStatus is the state of a sandbox process, as far as callers need it.
type ProcessStatus struct {
	Done     bool
	ExitCode int
	// Killed is true when sandboxd killed the process: on request (StopRun) or
	// because its time limit ran out. KilledBy holds api.KilledByRequest or
	// api.KilledByTimeout.
	Killed   bool
	KilledBy string
}

func processStatus(p api.Process) ProcessStatus {
	return ProcessStatus{
		Done:     p.Status != api.StatusRunning,
		ExitCode: p.ExitCode,
		Killed:   p.Status == api.StatusKilled,
		KilledBy: p.KilledBy,
	}
}

// streamLineCap is the longest log line streamProcessLogs passes on in one piece.
// One JSON line of pi output can be several MiB, e.g. a tool result that holds a screenshot.
// A longer line ends the stream with an error; the caller then reads the
// output again with readProcessOutput, which has no limit.
const streamLineCap = 8 << 20

// logStreamOptions holds the callbacks of streamProcessLogs.
// OnLog receives each output line without its newline.
// OnError receives a stream-level failure after the stream ends.
type logStreamOptions struct {
	OnLog   func(line string)
	OnError func(err error)
}

// streamControl stops and awaits a log stream.
type streamControl struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Close stops the stream and permits repeated calls.
func (s *streamControl) Close() { s.cancel() }

// Wait blocks until the stream goroutine exits because of process exit, EOF, or Close.
func (s *streamControl) Wait() { <-s.done }

// openOutputStream opens the output stream of a process: everything it has
// written so far, then new output until it has finished.
func (b *SandboxClient) openOutputStream(ctx context.Context, sandbox, procName string) (io.ReadCloser, error) {
	base, err := b.sandboxURL(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	resp, err := b.http.R().SetContext(ctx).SetDoNotParseResponse(true).
		Get(base + "/v1/processes/" + url.PathEscape(procName) + "/output/stream")
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	body := resp.RawBody()
	if resp.StatusCode() != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(body, 4096))
		body.Close()
		if resp.StatusCode() == http.StatusNotFound {
			return nil, ErrProcessNotFound
		}
		return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode(), strings.TrimSpace(string(raw)))
	}
	return body, nil
}

// streamProcessLogs streams the output of a sandbox process in real time and
// calls opts.OnLog for each line. The stream starts at the first byte the
// process wrote, so a caller that attaches late misses nothing, and it ends
// when the process has finished.
//
// A non-nil error means that the stream did not start, and the caller treats this error as fatal.
// After the stream starts, opts.OnError receives read failures.
func (b *SandboxClient) streamProcessLogs(ctx context.Context, sandbox, procName string, opts logStreamOptions) (*streamControl, error) {
	sctx, cancel := context.WithCancel(ctx)
	body, err := b.openOutputStream(sctx, sandbox, procName)
	if err != nil {
		cancel()
		if errors.Is(err, ErrSandboxNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("stream logs %q: %w", procName, err)
	}

	ctrl := &streamControl{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(ctrl.done)
		defer cancel()
		defer body.Close()
		// Close() cancels sctx and releases the read with a context error.
		// Suppress this normal stop error because it is not a stream failure.
		scanStreamLogs(body, func() bool { return sctx.Err() != nil }, opts)
	}()
	return ctrl, nil
}

// scanStreamLogs reads each line from the process output stream in r and
// passes it to OnLog. A line longer than streamLineCap stops it with an error.
// It reports a read error to OnError unless cancelled() is true after a deliberate Close.
// This separate function permits buffer tests without a live sandbox.
func scanStreamLogs(r io.Reader, cancelled func() bool, opts logStreamOptions) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), streamLineCap)
	for scanner.Scan() {
		if opts.OnLog != nil {
			opts.OnLog(scanner.Text())
		}
	}
	if err := scanner.Err(); err != nil && (cancelled == nil || !cancelled()) {
		if opts.OnError != nil {
			opts.OnError(err)
		}
	}
}

// readProcessOutput reads the whole output of a process from its first byte
// and calls onLine for each line, however long. For a finished process it
// returns at once after the last line; for a running one it follows the
// process until it finishes. Run recovery uses it after a live stream failed.
func (b *SandboxClient) readProcessOutput(ctx context.Context, sandbox, procName string, onLine func(line string)) error {
	body, err := b.openOutputStream(ctx, sandbox, procName)
	if err != nil {
		return fmt.Errorf("read output %q: %w", procName, err)
	}
	defer body.Close()
	rd := bufio.NewReaderSize(body, 64<<10)
	for {
		line, err := rd.ReadString('\n')
		if line != "" {
			onLine(strings.TrimRight(line, "\r\n"))
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read output %q: %w", procName, err)
		}
	}
}

// startProcess starts a process in the named sandbox and does not wait for it.
func (b *SandboxClient) startProcess(ctx context.Context, sandbox string, req api.StartProcessRequest) error {
	if _, err := b.call(ctx, sandbox, request{method: http.MethodPost, path: "/v1/processes", body: req}); err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return err
		}
		return fmt.Errorf("exec process %q in sandbox %q: %w", req.Name, sandbox, err)
	}
	return nil
}

// ExecProcess starts a process in the named sandbox.
// It does not wait for completion. Call WaitProcess to wait.
// The command runs under `sh -c`. A name whose earlier process has finished
// can be used again; its record and output are replaced.
// The `env` slice must use "KEY=value" format.
//
// `timeout` is the limit after which sandboxd kills the process.
// A value <= 0 means no limit.
//
// `workdir` sets the process cwd in the sandbox.
// Pass "" to keep the default container cwd for the bootstrap exec.
// Per-message runner execs pass sandboxWorkDir.
func (b *SandboxClient) ExecProcess(ctx context.Context, sandbox, name, command string, env []string, timeout time.Duration, workdir string) error {
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}
	return b.startProcess(ctx, sandbox, api.StartProcessRequest{
		Name:           name,
		Command:        command,
		Env:            envMap,
		Workdir:        workdir,
		TimeoutSeconds: timeoutSeconds(timeout),
	})
}

// timeoutSeconds converts a process time limit to sandboxd's timeoutSeconds.
// 0 means no limit, so a nonpositive duration maps to 0. A positive duration
// rounds up so that a sub-second limit cannot truncate to 0 and become unlimited.
func timeoutSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64((d + time.Second - 1) / time.Second)
}

// WaitProcess blocks until the named process finishes or `timeout` expires.
// It returns the final ProcessStatus with Done=true after completion.
// It returns a non-nil error if the wait fails or times out.
func (b *SandboxClient) WaitProcess(ctx context.Context, sandbox, name string, timeout time.Duration) (ProcessStatus, error) {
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
// It returns ErrProcessNotFound when sandboxd does not know the process.
// sandboxd keeps a finished process for a day, so for a recent process that
// means the sandbox itself restarted.
func (b *SandboxClient) GetProcess(ctx context.Context, sandbox, name string) (ProcessStatus, error) {
	var p api.Process
	_, err := b.call(ctx, sandbox, request{method: http.MethodGet, path: "/v1/processes/" + url.PathEscape(name), out: &p})
	if err != nil {
		if isNotFound(err) {
			return ProcessStatus{}, ErrProcessNotFound
		}
		if errors.Is(err, ErrSandboxNotFound) {
			return ProcessStatus{}, err
		}
		return ProcessStatus{}, fmt.Errorf("get process %q in sandbox %q: %w", name, sandbox, err)
	}
	return processStatus(p), nil
}

// KillProcess ends a sandbox process and everything it started with SIGKILL.
// StopRun uses it to end a runaway agent turn: a stop must end an output loop immediately.
//
// The function returns ErrProcessNotFound if sandboxd does not know the
// process. Killing a process that has already finished is not an error.
func (b *SandboxClient) KillProcess(ctx context.Context, sandbox, name string) error {
	_, err := b.call(ctx, sandbox, request{method: http.MethodPost, path: "/v1/processes/" + url.PathEscape(name) + "/kill"})
	if err != nil {
		if isNotFound(err) {
			return ErrProcessNotFound
		}
		if errors.Is(err, ErrSandboxNotFound) {
			return err
		}
		return fmt.Errorf("kill process %q in sandbox %q: %w", name, sandbox, err)
	}
	return nil
}

// GetProcessLogs returns the captured stdout/stderr of a sandbox process, which usually finished.
// The logs identify the command that caused an install or removal script to fail.
// The exit code alone does not identify that command.
// Each is at most the last api.MaxOutputReplyBytes of its stream.
func (b *SandboxClient) GetProcessLogs(ctx context.Context, sandbox, name string) (stdout, stderr string, err error) {
	var out api.ProcessOutput
	_, err = b.call(ctx, sandbox, request{method: http.MethodGet, path: "/v1/processes/" + url.PathEscape(name) + "/output", out: &out})
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return "", "", err
		}
		return "", "", fmt.Errorf("get logs %q in sandbox %q: %w", name, sandbox, err)
	}
	return out.Stdout, out.Stderr, nil
}

// FsStat contains the stat metadata that DownloadFile uses.
// Symbolic links are followed, so IsSymlink is always false.
type FsStat struct {
	Size      int64
	IsDir     bool
	IsSymlink bool
}

// FsWrite writes `body` to `path` in `sandbox`, replacing what is there.
// sandboxd creates the missing parent directories and stores the bytes as
// they are, so this works for any content.
func (b *SandboxClient) FsWrite(ctx context.Context, sandbox, path string, body []byte) error {
	if body == nil {
		body = []byte{}
	}
	_, err := b.call(ctx, sandbox, request{method: http.MethodPut, path: "/v1/files/content", query: filePath(path), body: body})
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return err
		}
		return fmt.Errorf("fs write %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}

// FsWriteMode is FsWrite with the file's permission bits in octal ("0755");
// FsWrite leaves them to sandboxd's default.
func (b *SandboxClient) FsWriteMode(ctx context.Context, sandbox, path string, body []byte, mode string) error {
	if body == nil {
		body = []byte{}
	}
	query := filePath(path)
	query.Set("mode", mode)
	_, err := b.call(ctx, sandbox, request{method: http.MethodPut, path: "/v1/files/content", query: query, body: body})
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return err
		}
		return fmt.Errorf("fs write %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}

// FsWriteBinary is FsWrite. It remains because callers name their intent with it.
func (b *SandboxClient) FsWriteBinary(ctx context.Context, sandbox, path string, body []byte) error {
	return b.FsWrite(ctx, sandbox, path, body)
}

// FsRead returns the bytes of `path` in `sandbox`, unchanged.
// It returns ErrFileNotFound if the path does not exist.
func (b *SandboxClient) FsRead(ctx context.Context, sandbox, path string) ([]byte, error) {
	data, err := b.call(ctx, sandbox, request{method: http.MethodGet, path: "/v1/files/content", query: filePath(path)})
	if err != nil {
		if isNotFound(err) {
			return nil, ErrFileNotFound
		}
		if errors.Is(err, ErrSandboxNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("fs read %q in sandbox %q: %w", path, sandbox, err)
	}
	// The reply buffer belongs to the HTTP client; hand out a copy.
	return bytes.Clone(data), nil
}

// FsReadBinary is FsRead. It remains because callers name their intent with it.
func (b *SandboxClient) FsReadBinary(ctx context.Context, sandbox, path string) ([]byte, error) {
	return b.FsRead(ctx, sandbox, path)
}

// FsStatPath returns size and type information for `path`.
// It returns ErrFileNotFound if the path does not exist.
//
// The FsStatPath name prevents a conflict with the FsStat return type.
func (b *SandboxClient) FsStatPath(ctx context.Context, sandbox, path string) (FsStat, error) {
	var info api.FileInfo
	_, err := b.call(ctx, sandbox, request{method: http.MethodGet, path: "/v1/files/stat", query: filePath(path), out: &info})
	if err != nil {
		if isNotFound(err) {
			return FsStat{}, ErrFileNotFound
		}
		if errors.Is(err, ErrSandboxNotFound) {
			return FsStat{}, err
		}
		return FsStat{}, fmt.Errorf("fs stat %q in sandbox %q: %w", path, sandbox, err)
	}
	if info.Type == api.TypeDir {
		return FsStat{IsDir: true}, nil
	}
	return FsStat{Size: info.Size}, nil
}

// FsDirEntry is one direct child of a directory that FsListDir returns.
type FsDirEntry struct {
	Name  string
	Path  string
	Size  int64
	IsDir bool
	// Mode is the permission bits in octal, for example "0644".
	Mode    string
	ModTime time.Time
}

// FsListDir returns the direct children of directory `path` in `sandbox`.
// It returns ErrFileNotFound if the path does not exist.
// It returns ErrNotADirectory if the path is a regular file.
func (b *SandboxClient) FsListDir(ctx context.Context, sandbox, path string) ([]FsDirEntry, error) {
	var list api.FileList
	_, err := b.call(ctx, sandbox, request{method: http.MethodGet, path: "/v1/files/list", query: filePath(path), out: &list})
	if err != nil {
		switch {
		case isNotFound(err):
			return nil, ErrFileNotFound
		case isDaemonCode(err, api.CodeNotADirectory):
			return nil, ErrNotADirectory
		case errors.Is(err, ErrSandboxNotFound):
			return nil, err
		}
		return nil, fmt.Errorf("fs list %q in sandbox %q: %w", path, sandbox, err)
	}
	// Child paths are built from the path the caller asked for, so they keep its spelling.
	entries := make([]FsDirEntry, 0, len(list.Entries))
	base := strings.TrimSuffix(path, "/")
	for _, e := range list.Entries {
		entry := FsDirEntry{Name: e.Name, Path: base + "/" + e.Name, IsDir: e.Type == api.TypeDir, Mode: e.Mode, ModTime: e.ModTime}
		if !entry.IsDir {
			entry.Size = e.Size
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// FsDelete removes the file `path` in `sandbox` and is idempotent.
func (b *SandboxClient) FsDelete(ctx context.Context, sandbox, path string) error {
	_, err := b.call(ctx, sandbox, request{method: http.MethodDelete, path: "/v1/files", query: filePath(path)})
	if err != nil {
		if isNotFound(err) || errors.Is(err, ErrSandboxNotFound) {
			return nil // The path, or the sandbox that held it, is already gone.
		}
		return fmt.Errorf("fs delete %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}

// FsDeleteAll removes `path` in `sandbox` with everything below it, and is idempotent.
func (b *SandboxClient) FsDeleteAll(ctx context.Context, sandbox, path string) error {
	query := filePath(path)
	query.Set("recursive", "true")
	_, err := b.call(ctx, sandbox, request{method: http.MethodDelete, path: "/v1/files", query: query})
	if err != nil {
		if isNotFound(err) || errors.Is(err, ErrSandboxNotFound) {
			return nil // The path, or the sandbox that held it, is already gone.
		}
		return fmt.Errorf("fs delete %q in sandbox %q: %w", path, sandbox, err)
	}
	return nil
}
