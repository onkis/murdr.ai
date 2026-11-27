package sandboxd

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

const (
	// drainGrace is how long a finished process's output is awaited before its
	// final state is published. Output normally ends with the process; it does
	// not when the process left a child behind that still holds the pipe.
	drainGrace = 2 * time.Second
	// finishedRetention is how long a finished process stays readable.
	finishedRetention = 24 * time.Hour
	// sweepInterval is how often finished processes past their retention are removed.
	sweepInterval = 10 * time.Minute
)

var (
	errProcessNotFound = errors.New("process not found")
	errProcessRunning  = errors.New("a process with this name is still running")
	errBadProcessName  = errors.New("name must be 1 to 128 characters of letters, digits, '.', '_' or '-'")
)

// The name becomes part of a directory name.
var processNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// manager owns every process the daemon started.
type manager struct {
	logDir string

	mu    sync.Mutex
	procs map[string]*process

	stop     chan struct{}
	stopOnce sync.Once
}

// newManager empties logDir: the processes its files belonged to died with the
// previous daemon.
func newManager(logDir string) (*manager, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return nil, fmt.Errorf("read log directory: %w", err)
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(logDir, e.Name()))
	}
	m := &manager{logDir: logDir, procs: map[string]*process{}, stop: make(chan struct{})}
	go m.sweepLoop()
	return m, nil
}

// process is one started command and its output files.
type process struct {
	dir string

	mu   sync.Mutex
	info api.Process
	cmd  *exec.Cmd
	// killedBy is why the daemon signalled the process, if it did.
	killedBy string
	timer    *time.Timer

	stdout, stderr, combined *os.File
	// size is the length of the combined file.
	size   int64
	capped bool
	// closed: the output files are gone; late output is dropped.
	closed bool
	// pipes are the read ends of the child's stdout and stderr.
	pipes []*os.File

	// changed is closed and replaced each time size or the state changes.
	changed chan struct{}
	// done is closed when the process has finished.
	done chan struct{}
}

func (p *process) combinedPath() string { return filepath.Join(p.dir, "combined.log") }
func (p *process) stdoutPath() string   { return filepath.Join(p.dir, "stdout.log") }
func (p *process) stderrPath() string   { return filepath.Join(p.dir, "stderr.log") }

func (p *process) snapshot() api.Process {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.info
}

// progress returns what a stream reader needs in one consistent read: how much
// combined output exists, whether more can come, and a channel that closes on
// the next change.
func (p *process) progress() (size int64, finished bool, changed <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.size, p.info.Status != api.StatusRunning, p.changed
}

func (p *process) notifyLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// write appends one line to its own stream's file and to the combined file.
func (p *process) write(own *os.File, line []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.capped {
		return
	}
	if p.size+int64(len(line)) > maxOutputBytes {
		p.capped = true
		line = []byte(truncationMarker)
	}
	_, _ = own.Write(line)
	if _, err := p.combined.Write(line); err == nil {
		p.size += int64(len(line))
	}
	p.notifyLocked()
}

// kill sends SIGKILL to the process group and to every descendant that left
// the group. It does nothing once the process has finished, so a late call can
// never reach a process that reused the PID.
func (p *process) kill(by string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.info.Status != api.StatusRunning {
		return
	}
	if p.killedBy == "" {
		p.killedBy = by
	}
	// Find the descendants first: once their parent is dead they are
	// reparented and no longer traceable to this process.
	strays := descendants(p.info.PID)
	// The child leads its own group (Setpgid), so the group ID is its PID.
	_ = syscall.Kill(-p.info.PID, syscall.SIGKILL)
	for _, pid := range strays {
		// A stray may lead a group of its own; signal that group and the
		// process itself. Both fail harmlessly for one the first kill reached.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// dispose releases everything the process holds. Its output is gone afterwards.
func (p *process) dispose() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		for _, f := range []*os.File{p.stdout, p.stderr, p.combined} {
			_ = f.Close()
		}
		// Ends the readers; a child left behind gets EPIPE on its next write.
		for _, f := range p.pipes {
			_ = f.Close()
		}
	}
	p.mu.Unlock()
	_ = os.RemoveAll(p.dir)
}

func (m *manager) get(name string) (*process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.procs[name]
	if p == nil {
		return nil, errProcessNotFound
	}
	return p, nil
}

// start runs req.Command under `sh -c` in its own process group.
func (m *manager) start(req api.StartProcessRequest) (*process, error) {
	if !processNameRe.MatchString(req.Name) {
		return nil, errBadProcessName
	}
	if req.Command == "" {
		return nil, errors.New("command is required")
	}
	if req.TimeoutSeconds < 0 {
		return nil, errors.New("timeoutSeconds must not be negative")
	}
	if req.Workdir != "" {
		// Like `docker run -w`: a missing working directory is created.
		if err := os.MkdirAll(req.Workdir, 0o755); err != nil {
			return nil, fmt.Errorf("create workdir: %w", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.procs[req.Name]; old != nil {
		if old.snapshot().Status == api.StatusRunning {
			return nil, errProcessRunning
		}
		old.dispose()
		delete(m.procs, req.Name)
	}

	// A directory per run: a name used again never writes into the files of
	// the run before it.
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	p := &process{
		dir:     filepath.Join(m.logDir, req.Name+"-"+hex.EncodeToString(id[:])),
		changed: make(chan struct{}),
		done:    make(chan struct{}),
	}
	if err := p.launch(req); err != nil {
		p.dispose()
		return nil, err
	}
	m.procs[req.Name] = p
	return p, nil
}

func (p *process) launch(req api.StartProcessRequest) error {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	var err error
	open := func(path string) *os.File {
		if err != nil {
			return nil
		}
		var f *os.File
		f, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		return f
	}
	p.stdout, p.stderr, p.combined = open(p.stdoutPath()), open(p.stderrPath()), open(p.combinedPath())
	if err != nil {
		return err
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return err
	}
	p.pipes = []*os.File{outR, errR}

	cmd := exec.Command("sh", "-c", req.Command)
	cmd.Dir = req.Workdir
	cmd.Env = os.Environ()
	for k, v := range req.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// Files, not writers: the child gets the pipes themselves, so cmd.Wait
	// returns when the command exits even if a child of it still holds them.
	cmd.Stdout, cmd.Stderr = outW, errW
	// Its own group, so a kill reaches everything the command started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	startErr := cmd.Start()
	_ = outW.Close()
	_ = errW.Close()
	if startErr != nil {
		return fmt.Errorf("start command: %w", startErr)
	}

	p.cmd = cmd
	p.info = api.Process{
		Name:      req.Name,
		PID:       cmd.Process.Pid,
		Status:    api.StatusRunning,
		StartedAt: time.Now().UTC(),
	}
	if req.TimeoutSeconds > 0 {
		p.timer = time.AfterFunc(time.Duration(req.TimeoutSeconds)*time.Second, func() {
			p.kill(api.KilledByTimeout)
		})
	}

	outLines := &lineWriter{emit: func(line []byte) { p.write(p.stdout, line) }}
	errLines := &lineWriter{emit: func(line []byte) { p.write(p.stderr, line) }}
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); _, _ = io.Copy(outLines, outR) }()
	go func() { defer readers.Done(); _, _ = io.Copy(errLines, errR) }()
	drained := make(chan struct{})
	go func() { readers.Wait(); close(drained) }()

	go func() {
		_ = cmd.Wait()
		// The final state must not be visible before the last output is: a
		// client reads the output as soon as it sees the process finished.
		select {
		case <-drained:
		case <-time.After(drainGrace):
		}
		outLines.Flush()
		errLines.Flush()
		p.finish()
	}()
	return nil
}

// finish publishes the final state. It runs once, after cmd.Wait.
func (p *process) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
	now := time.Now().UTC()
	p.info.FinishedAt = &now
	p.info.ExitCode = p.cmd.ProcessState.ExitCode()
	p.info.Status = api.StatusExited
	// A kill that arrived after the command had already exited did not end it.
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() && p.killedBy != "" {
		p.info.Status = api.StatusKilled
		p.info.KilledBy = p.killedBy
	}
	p.notifyLocked()
	close(p.done)
}

// output returns the end of each output file.
func (p *process) output() (api.ProcessOutput, error) {
	var out api.ProcessOutput
	for _, part := range []struct {
		path string
		dst  *string
	}{{p.stdoutPath(), &out.Stdout}, {p.stderrPath(), &out.Stderr}, {p.combinedPath(), &out.Combined}} {
		text, cut, err := readTail(part.path, api.MaxOutputReplyBytes)
		if err != nil {
			return out, err
		}
		*part.dst = text
		out.Truncated = out.Truncated || cut
	}
	return out, nil
}

func (m *manager) sweepLoop() {
	t := time.NewTicker(sweepInterval)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case now := <-t.C:
			m.sweep(now)
		}
	}
}

// sweep removes processes that finished more than finishedRetention ago.
func (m *manager) sweep(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, p := range m.procs {
		info := p.snapshot()
		if info.FinishedAt != nil && now.Sub(*info.FinishedAt) > finishedRetention {
			p.dispose()
			delete(m.procs, name)
		}
	}
}

// close kills every running process and removes all output.
func (m *manager) close() {
	m.stopOnce.Do(func() { close(m.stop) })
	m.mu.Lock()
	procs := make([]*process, 0, len(m.procs))
	for _, p := range m.procs {
		procs = append(procs, p)
	}
	m.procs = map[string]*process{}
	m.mu.Unlock()
	for _, p := range procs {
		p.kill(api.KilledByRequest)
	}
	for _, p := range procs {
		select {
		case <-p.done:
		case <-time.After(drainGrace + time.Second):
		}
		p.dispose()
	}
}
