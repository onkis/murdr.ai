package sandboxd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

const (
	// terminalIdleDefault is how long a terminal lives with nobody attached.
	terminalIdleDefault = 24 * time.Hour
	// terminalDrainGrace is how long the last output of a shell that exited is
	// awaited. It normally ends with the shell; it does not when the shell
	// left a job behind that still holds the terminal.
	terminalDrainGrace = 500 * time.Millisecond
	// terminalKillGrace is how long a shell gets to act on SIGHUP.
	terminalKillGrace = 2 * time.Second
	// attachmentQueue is how many output chunks wait for a slow reader before
	// the attachment is dropped.
	attachmentQueue  = 256
	terminalReadSize = 32 << 10
	// terminalInputChunk bounds one write to the terminal, so a paste larger
	// than the kernel's input buffer goes in as the shell reads it.
	terminalInputChunk = 4 << 10

	defaultCols, defaultRows = 80, 24
)

var (
	errTerminalNotFound = errors.New("terminal not found")
	errBadTerminalName  = errors.New("name must be 1 to 128 characters of letters, digits, '.', '_' or '-'")
	errBadTerminalSize  = fmt.Errorf("cols and rows must be 1 to %d", api.TerminalMaxDimension)
)

// terminalManager owns every terminal of the daemon.
type terminalManager struct {
	idle time.Duration

	mu     sync.Mutex
	terms  map[string]*terminal
	closed bool
}

func newTerminalManager(idle time.Duration) *terminalManager {
	if idle <= 0 {
		idle = terminalIdleDefault
	}
	return &terminalManager{idle: idle, terms: map[string]*terminal{}}
}

// attachment is one reader of a terminal's output.
type attachment struct {
	// ch carries output in order. Only the terminal's reader sends on it.
	ch chan []byte
	// ended is closed when the attachment is over: the shell exited, another
	// attachment took over, or the reader was too slow.
	ended chan struct{}
	once  sync.Once
}

func (a *attachment) end() { a.once.Do(func() { close(a.ended) }) }

// terminal is one shell on a pseudo-terminal.
type terminal struct {
	mgr    *terminalManager
	cmd    *exec.Cmd
	master *os.File

	mu   sync.Mutex
	info api.Terminal
	ring *ring
	att  *attachment
	// idle fires when nobody was attached for the manager's idle time.
	idle   *time.Timer
	exited bool

	// done is closed when the shell has exited and the terminal is gone.
	done chan struct{}
}

func validDimension(v uint16) bool { return v >= 1 && v <= api.TerminalMaxDimension }

// start returns the named terminal, and creates it first when it does not exist.
func (m *terminalManager) start(name string, req api.StartTerminalRequest) (t *terminal, created bool, err error) {
	if !processNameRe.MatchString(name) {
		return nil, false, errBadTerminalName
	}
	if req.Cols == 0 {
		req.Cols = defaultCols
	}
	if req.Rows == 0 {
		req.Rows = defaultRows
	}
	if !validDimension(req.Cols) || !validDimension(req.Rows) {
		return nil, false, errBadTerminalSize
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, false, errors.New("the daemon is shutting down")
	}
	if t, ok := m.terms[name]; ok {
		return t, false, nil
	}
	t, err = m.launch(name, req)
	if err != nil {
		return nil, false, err
	}
	m.terms[name] = t
	return t, true, nil
}

func (m *terminalManager) launch(name string, req api.StartTerminalRequest) (*terminal, error) {
	if req.Workdir != "" {
		if err := os.MkdirAll(req.Workdir, 0o755); err != nil {
			return nil, fmt.Errorf("create workdir: %w", err)
		}
	}
	master, slave, err := openPTY()
	if err != nil {
		return nil, fmt.Errorf("open pseudo-terminal: %w", err)
	}
	defer slave.Close()
	if err := setWinsize(master, req.Cols, req.Rows); err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("set window size: %w", err)
	}

	// A login shell, so it reads the profile a person expects.
	cmd := exec.Command("sh")
	if bash, err := exec.LookPath("bash"); err == nil {
		cmd = exec.Command(bash, "-l")
	}
	cmd.Dir = req.Workdir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// Its own session with the pseudo-terminal as controlling terminal: job
	// control works and Ctrl-C reaches the foreground job.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("start shell: %w", err)
	}

	t := &terminal{
		mgr:    m,
		cmd:    cmd,
		master: master,
		ring:   newRing(api.TerminalRingBytes),
		done:   make(chan struct{}),
		info: api.Terminal{
			Name:      name,
			PID:       cmd.Process.Pid,
			Cols:      req.Cols,
			Rows:      req.Rows,
			StartedAt: time.Now().UTC(),
		},
	}
	t.idle = time.AfterFunc(m.idle, t.expire)

	drained := make(chan struct{})
	go t.drain(drained)
	go t.reap(drained)
	return t, nil
}

// drain reads the terminal's output for as long as there is any, whether or
// not somebody is attached, so the shell never waits for a reader.
func (t *terminal) drain(drained chan<- struct{}) {
	defer close(drained)
	for {
		buf := make([]byte, terminalReadSize)
		n, err := t.master.Read(buf)
		if n > 0 {
			t.mu.Lock()
			_, _ = t.ring.Write(buf[:n])
			if a := t.att; a != nil {
				select {
				case a.ch <- buf[:n]:
				default:
					// The reader does not keep up. Drop it and not the shell;
					// it gets the scrollback when it attaches again.
					t.detachLocked(a)
				}
			}
			t.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// reap waits for the shell and then removes the terminal.
func (t *terminal) reap(drained <-chan struct{}) {
	_ = t.cmd.Wait()
	select {
	case <-drained:
	case <-time.After(terminalDrainGrace):
	}
	// Closing the terminal hangs up whatever the shell left on it.
	_ = t.master.Close()

	t.mgr.mu.Lock()
	if t.mgr.terms[t.info.Name] == t {
		delete(t.mgr.terms, t.info.Name)
	}
	t.mgr.mu.Unlock()

	t.mu.Lock()
	t.exited = true
	t.idle.Stop()
	if t.att != nil {
		t.att.end()
		t.att = nil
	}
	t.mu.Unlock()
	close(t.done)
}

// detachLocked ends a if it is the current attachment and starts the idle clock.
func (t *terminal) detachLocked(a *attachment) {
	a.end()
	if t.att != a {
		return
	}
	t.att = nil
	if !t.exited {
		t.idle.Reset(t.mgr.idle)
	}
}

func (t *terminal) detach(a *attachment) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.detachLocked(a)
}

// attach makes a new attachment the terminal's only one and returns it with
// the scrollback. Output after the scrollback arrives on the attachment, with
// nothing lost and nothing sent twice.
func (t *terminal) attach() (*attachment, []byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exited {
		return nil, nil, errTerminalNotFound
	}
	if t.att != nil {
		t.att.end()
	}
	a := &attachment{ch: make(chan []byte, attachmentQueue), ended: make(chan struct{})}
	t.att = a
	t.idle.Stop()
	return a, t.ring.Bytes(), nil
}

func (t *terminal) expire() {
	t.mu.Lock()
	attached := t.att != nil
	t.mu.Unlock()
	if !attached {
		t.kill()
	}
}

func (t *terminal) snapshot() api.Terminal {
	t.mu.Lock()
	defer t.mu.Unlock()
	info := t.info
	info.Attached = t.att != nil
	return info
}

func (t *terminal) resize(cols, rows uint16) error {
	if !validDimension(cols) || !validDimension(rows) {
		return errBadTerminalSize
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exited {
		return errTerminalNotFound
	}
	if err := setWinsize(t.master, cols, rows); err != nil {
		return err
	}
	t.info.Cols, t.info.Rows = cols, rows
	return nil
}

// write sends input to the shell.
func (t *terminal) write(p []byte) error {
	for len(p) > 0 {
		n := min(len(p), terminalInputChunk)
		if _, err := t.master.Write(p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

// kill hangs up the shell, which passes that on to its jobs, and kills it if
// it is still there after a grace period.
func (t *terminal) kill() {
	pid := t.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGHUP)
	go func() {
		select {
		case <-t.done:
		case <-time.After(terminalKillGrace):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}()
}

func (m *terminalManager) get(name string) (*terminal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[name]
	if !ok {
		return nil, errTerminalNotFound
	}
	return t, nil
}

// close kills every terminal. It does not wait for a grace period: the daemon
// is going away.
func (m *terminalManager) close() {
	m.mu.Lock()
	m.closed = true
	terms := make([]*terminal, 0, len(m.terms))
	for _, t := range m.terms {
		terms = append(terms, t)
	}
	m.mu.Unlock()
	for _, t := range terms {
		pid := t.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
}
