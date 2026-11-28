package sandboxd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

// The tests type commands whose echo must not look like their output, so a
// command writes its marker in a form the echoed text does not contain:
// `echo re""ady` prints "ready".

func newDaemonWithIdle(t *testing.T, idle time.Duration) *daemon {
	t.Helper()
	srv, err := New(Options{LogDir: t.TempDir(), Version: "test", terminalIdle: idle})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.CloseClientConnections()
		ts.Close()
		srv.Close()
	})
	return &daemon{t: t, url: ts.URL, srv: srv}
}

func startTerminal(t *testing.T, d *daemon, req api.StartTerminalRequest) (api.Terminal, int) {
	t.Helper()
	if req.Workdir == "" {
		req.Workdir = t.TempDir()
	}
	var term api.Terminal
	code := d.do("POST", "/v1/terminals/main", req, &term)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("start terminal: status %d", code)
	}
	return term, code
}

// termConn is one attachment as a test sees it.
type termConn struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	replay int64
	chunks chan []byte // closed at end of stream
	seen   []byte
}

func attach(t *testing.T, d *daemon) *termConn {
	t.Helper()
	req, err := http.NewRequest("GET", d.url+"/v1/terminals/main/attach", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", api.TerminalUpgradeProtocol)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body.Close()
		t.Fatalf("attach: status %d", resp.StatusCode)
	}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		t.Fatal("attach: the upgraded body is not writable")
	}
	replay, err := strconv.ParseInt(resp.Header.Get(api.TerminalReplayHeader), 10, 64)
	if err != nil {
		t.Fatalf("attach: replay header %q: %v", resp.Header.Get(api.TerminalReplayHeader), err)
	}
	c := &termConn{t: t, conn: rwc, replay: replay, chunks: make(chan []byte, 1024)}
	go func() {
		defer close(c.chunks)
		for {
			buf := make([]byte, 32<<10)
			n, err := rwc.Read(buf)
			if n > 0 {
				c.chunks <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = rwc.Close() })
	return c
}

func (c *termConn) send(s string) {
	c.t.Helper()
	if _, err := c.conn.Write([]byte(s)); err != nil {
		c.t.Fatalf("write to terminal: %v", err)
	}
}

// readUntil reads until the output seen since the last call contains substr.
func (c *termConn) readUntil(substr string, timeout time.Duration) string {
	c.t.Helper()
	deadline := time.After(timeout)
	for {
		if i := bytes.Index(c.seen, []byte(substr)); i >= 0 {
			out := string(c.seen[:i+len(substr)])
			c.seen = c.seen[i+len(substr):]
			return out
		}
		select {
		case b, ok := <-c.chunks:
			if !ok {
				c.t.Fatalf("stream ended before %q; tail: %q", substr, tail(c.seen))
			}
			c.seen = append(c.seen, b...)
		case <-deadline:
			c.t.Fatalf("timed out waiting for %q; tail: %q", substr, tail(c.seen))
		}
	}
}

// readN returns the next n bytes of the stream.
func (c *termConn) readN(n int64, timeout time.Duration) []byte {
	c.t.Helper()
	deadline := time.After(timeout)
	for int64(len(c.seen)) < n {
		select {
		case b, ok := <-c.chunks:
			if !ok {
				c.t.Fatalf("stream ended after %d of %d bytes", len(c.seen), n)
			}
			c.seen = append(c.seen, b...)
		case <-deadline:
			c.t.Fatalf("timed out after %d of %d bytes", len(c.seen), n)
		}
	}
	out := c.seen[:n]
	c.seen = c.seen[n:]
	return out
}

// waitEOF fails unless the stream ends within timeout.
func (c *termConn) waitEOF(timeout time.Duration) {
	c.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case _, ok := <-c.chunks:
			if !ok {
				return
			}
		case <-deadline:
			c.t.Fatal("stream did not end")
		}
	}
}

func tail(b []byte) []byte {
	if len(b) > 300 {
		return b[len(b)-300:]
	}
	return b
}

func waitGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitTerminalStatus(t *testing.T, d *daemon, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		code := d.do("GET", "/v1/terminals/main", nil, nil)
		if code == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET terminal: status %d, want %d", code, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTerminalCreateIsIdempotent(t *testing.T) {
	d := newDaemon(t)
	first, code := startTerminal(t, d, api.StartTerminalRequest{})
	if code != http.StatusCreated {
		t.Fatalf("first start: status %d", code)
	}
	second, code := startTerminal(t, d, api.StartTerminalRequest{})
	if code != http.StatusOK {
		t.Fatalf("second start: status %d", code)
	}
	if first.PID == 0 || first.PID != second.PID {
		t.Fatalf("pids %d and %d", first.PID, second.PID)
	}
	var got api.Terminal
	if code := d.do("GET", "/v1/terminals/main", nil, &got); code != http.StatusOK || got.PID != first.PID {
		t.Fatalf("get: status %d pid %d", code, got.PID)
	}
	if first.Name != "main" || first.StartedAt.IsZero() {
		t.Fatalf("terminal %+v", first)
	}
}

func TestTerminalGetMissing(t *testing.T) {
	d := newDaemon(t)
	if code, ec := errorCode(t, d, "GET", "/v1/terminals/main", nil); code != http.StatusNotFound || ec != api.CodeNotFound {
		t.Fatalf("status %d code %q", code, ec)
	}
	if code, _ := errorCode(t, d, "POST", "/v1/terminals/main/resize", api.ResizeTerminalRequest{Cols: 80, Rows: 24}); code != http.StatusNotFound {
		t.Fatalf("resize: status %d", code)
	}
	if code, _ := errorCode(t, d, "DELETE", "/v1/terminals/main", nil); code != http.StatusNotFound {
		t.Fatalf("delete: status %d", code)
	}
	if code, _ := errorCode(t, d, "GET", "/v1/terminals/main/attach", nil); code != http.StatusNotFound {
		t.Fatalf("attach: status %d", code)
	}
}

func TestTerminalAttachNeedsUpgrade(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	if code, ec := errorCode(t, d, "GET", "/v1/terminals/main/attach", nil); code != http.StatusBadRequest || ec != api.CodeBadRequest {
		t.Fatalf("status %d code %q", code, ec)
	}
}

func TestTerminalEchoesAndReportsSize(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{Cols: 100, Rows: 30})
	c := attach(t, d)
	c.send("stty size\n")
	c.readUntil("30 100", 5*time.Second)
}

func TestTerminalStartsInWorkdirWithTerm(t *testing.T) {
	d := newDaemon(t)
	dir := t.TempDir()
	startTerminal(t, d, api.StartTerminalRequest{Workdir: dir + "/made/here"})
	c := attach(t, d)
	c.send("echo term=$TERM; echo dir=$(basename \"$PWD\"); tty\n")
	c.readUntil("term=xterm-256color", 5*time.Second)
	c.readUntil("dir=here", 5*time.Second)
	c.readUntil("/dev/", 5*time.Second)
}

func TestTerminalResize(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{Cols: 100, Rows: 30})
	var got api.Terminal
	if code := d.do("POST", "/v1/terminals/main/resize", api.ResizeTerminalRequest{Cols: 132, Rows: 43}, &got); code != http.StatusOK {
		t.Fatalf("resize: status %d", code)
	}
	if got.Cols != 132 || got.Rows != 43 {
		t.Fatalf("resize reply %+v", got)
	}
	c := attach(t, d)
	c.send("stty size\n")
	c.readUntil("43 132", 5*time.Second)
}

func TestTerminalRejectsBadSizes(t *testing.T) {
	d := newDaemon(t)
	if code, _ := errorCode(t, d, "POST", "/v1/terminals/main", api.StartTerminalRequest{Cols: 1001, Rows: 24}); code != http.StatusBadRequest {
		t.Fatalf("start with 1001 columns: status %d", code)
	}
	term, _ := startTerminal(t, d, api.StartTerminalRequest{})
	if term.Cols != 80 || term.Rows != 24 {
		t.Fatalf("default size %dx%d", term.Cols, term.Rows)
	}
	for _, bad := range []api.ResizeTerminalRequest{{Cols: 0, Rows: 0}, {Cols: 1001, Rows: 24}, {Cols: 80, Rows: 0}} {
		if code, ec := errorCode(t, d, "POST", "/v1/terminals/main/resize", bad); code != http.StatusBadRequest || ec != api.CodeBadRequest {
			t.Fatalf("resize %+v: status %d code %q", bad, code, ec)
		}
	}
	c := attach(t, d)
	c.send("stty size\n")
	c.readUntil("24 80", 5*time.Second)
}

func TestTerminalRejectsBadName(t *testing.T) {
	d := newDaemon(t)
	if code, _ := errorCode(t, d, "POST", "/v1/terminals/bad%20name", api.StartTerminalRequest{}); code != http.StatusBadRequest {
		t.Fatalf("status %d", code)
	}
}

func TestTerminalReattachReplays(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	a := attach(t, d)
	a.send("echo marker-$((40+2))\n")
	a.readUntil("marker-42", 5*time.Second)
	_ = a.conn.Close()

	b := attach(t, d)
	if b.replay <= 0 {
		t.Fatalf("replay %d", b.replay)
	}
	if got := b.readN(b.replay, 5*time.Second); !bytes.Contains(got, []byte("marker-42")) {
		t.Fatalf("replay lacks the marker: %q", got)
	}
}

func TestTerminalSecondAttachEndsTheFirst(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	a := attach(t, d)
	b := attach(t, d)
	a.waitEOF(2 * time.Second)
	b.send("echo al\"\"ive\n")
	b.readUntil("alive", 5*time.Second)
	waitTerminalStatus(t, d, http.StatusOK, time.Second)
}

func TestTerminalExitEndsStreamAndRemovesIt(t *testing.T) {
	d := newDaemon(t)
	first, _ := startTerminal(t, d, api.StartTerminalRequest{})
	c := attach(t, d)
	c.send("exit\n")
	c.waitEOF(5 * time.Second)
	waitTerminalStatus(t, d, http.StatusNotFound, 2*time.Second)
	second, code := startTerminal(t, d, api.StartTerminalRequest{})
	if code != http.StatusCreated || second.PID == first.PID {
		t.Fatalf("restart: status %d, pids %d and %d", code, first.PID, second.PID)
	}
}

func TestTerminalDeleteKillsTheShell(t *testing.T) {
	d := newDaemon(t)
	term, _ := startTerminal(t, d, api.StartTerminalRequest{})
	c := attach(t, d)
	if code := d.do("DELETE", "/v1/terminals/main", nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete: status %d", code)
	}
	waitTerminalStatus(t, d, http.StatusNotFound, 2*time.Second)
	waitGone(t, term.PID, 2*time.Second)
	c.waitEOF(2 * time.Second)
}

func TestTerminalServerCloseKillsTheShell(t *testing.T) {
	d := newDaemon(t)
	term, _ := startTerminal(t, d, api.StartTerminalRequest{})
	d.srv.Close()
	waitGone(t, term.PID, 2*time.Second)
}

// Review Focus 2: output nobody reads must not stop the shell or grow memory.
func TestTerminalFloodWhileDetachedStaysBounded(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	a := attach(t, d)
	a.send("yes\n")
	a.readUntil("y\r\ny\r\n", 5*time.Second)
	_ = a.conn.Close()
	time.Sleep(500 * time.Millisecond)

	b := attach(t, d)
	if b.replay <= 0 || b.replay > api.TerminalRingBytes {
		t.Fatalf("replay %d, want 1..%d", b.replay, api.TerminalRingBytes)
	}
	b.send("\x03")
	b.send("echo al\"\"ive\n")
	b.readUntil("alive", 10*time.Second)
}

// Review Focus 1: a paste far larger than the kernel's terminal buffer.
func TestTerminalLargePaste(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	c := attach(t, d)
	// Raw mode: a cooked-mode line is capped at a few KiB.
	c.send("stty raw -echo; echo re\"\"ady; head -c 307200 | wc -c\n")
	c.readUntil("ready", 5*time.Second)
	go func() { _, _ = c.conn.Write([]byte(strings.Repeat("a", 300<<10))) }()
	c.readUntil("307200", 20*time.Second)
}

func TestTerminalUnattachedExpiry(t *testing.T) {
	d := newDaemonWithIdle(t, 200*time.Millisecond)
	term, _ := startTerminal(t, d, api.StartTerminalRequest{})
	waitTerminalStatus(t, d, http.StatusNotFound, 3*time.Second)
	waitGone(t, term.PID, 2*time.Second)
}

func TestTerminalAttachedDoesNotExpire(t *testing.T) {
	d := newDaemonWithIdle(t, 200*time.Millisecond)
	startTerminal(t, d, api.StartTerminalRequest{})
	c := attach(t, d)
	time.Sleep(600 * time.Millisecond)
	waitTerminalStatus(t, d, http.StatusOK, time.Second)
	// Detaching starts the clock again.
	_ = c.conn.Close()
	waitTerminalStatus(t, d, http.StatusNotFound, 3*time.Second)
}

func terminalInfo(t *testing.T, d *daemon) api.Terminal {
	t.Helper()
	var term api.Terminal
	if code := d.do("GET", "/v1/terminals/main", nil, &term); code != http.StatusOK {
		t.Fatalf("get terminal: status %d", code)
	}
	return term
}

func waitAttached(t *testing.T, d *daemon, want bool, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for terminalInfo(t, d).Attached != want {
		if time.Now().After(deadline) {
			t.Fatalf("attached stayed %v", !want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTerminalReportsAttachment(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	if terminalInfo(t, d).Attached {
		t.Fatal("a new terminal reports an attachment")
	}
	a := attach(t, d)
	waitAttached(t, d, true, 2*time.Second)
	_ = a.conn.Close()
	waitAttached(t, d, false, 2*time.Second)
}

// Review Focus 2: a reader that falls behind a flood is dropped. The terminal
// must then say nobody is attached, or the server would tell the browser that
// another window took the terminal.
func TestTerminalSlowReaderIsDroppedAndNotReplaced(t *testing.T) {
	d := newDaemon(t)
	startTerminal(t, d, api.StartTerminalRequest{})
	req, err := http.NewRequest("GET", d.url+"/v1/terminals/main/attach", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", api.TerminalUpgradeProtocol)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("attach: status %d", resp.StatusCode)
	}
	waitAttached(t, d, true, 2*time.Second)
	// Nothing reads the stream from here on.
	if _, err := resp.Body.(io.Writer).Write([]byte("yes\n")); err != nil {
		t.Fatal(err)
	}
	waitAttached(t, d, false, 20*time.Second)

	b := attach(t, d)
	b.send("\x03")
	b.send("echo al\"\"ive\n")
	b.readUntil("alive", 10*time.Second)
}
