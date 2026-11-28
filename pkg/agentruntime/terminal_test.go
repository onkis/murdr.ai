package agentruntime

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/sandboxd/api"
)

// termReader collects what a terminal prints, so a test can wait for it.
type termReader struct {
	t      *testing.T
	chunks chan []byte // closed at end of stream
	seen   []byte
}

func readTerminal(t *testing.T, conn *TerminalConn) *termReader {
	r := &termReader{t: t, chunks: make(chan []byte, 1024)}
	go func() {
		defer close(r.chunks)
		for {
			buf := make([]byte, 32<<10)
			n, err := conn.Read(buf)
			if n > 0 {
				r.chunks <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	return r
}

func (r *termReader) until(substr string) {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		if i := bytes.Index(r.seen, []byte(substr)); i >= 0 {
			r.seen = r.seen[i+len(substr):]
			return
		}
		select {
		case b, ok := <-r.chunks:
			if !ok {
				r.t.Fatalf("stream ended before %q; got %q", substr, r.seen)
			}
			r.seen = append(r.seen, b...)
		case <-deadline:
			r.t.Fatalf("timed out waiting for %q; got %q", substr, r.seen)
		}
	}
}

func (r *termReader) first(n int64) []byte {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for int64(len(r.seen)) < n {
		select {
		case b, ok := <-r.chunks:
			if !ok {
				r.t.Fatalf("stream ended after %d of %d bytes", len(r.seen), n)
			}
			r.seen = append(r.seen, b...)
		case <-deadline:
			r.t.Fatalf("timed out after %d of %d bytes", len(r.seen), n)
		}
	}
	return r.seen[:n]
}

func (r *termReader) eof() {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-r.chunks:
			if !ok {
				return
			}
		case <-deadline:
			r.t.Fatal("stream did not end")
		}
	}
}

func openTestTerminal(t *testing.T, b *SandboxClient, cols, rows uint16, workdir string) *TerminalConn {
	t.Helper()
	conn, err := b.openTerminal(context.Background(), "sb", cols, rows, workdir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func send(t *testing.T, conn *TerminalConn, s string) {
	t.Helper()
	_, err := conn.Write([]byte(s))
	require.NoError(t, err)
}

func TestOpenTerminalRoundTrip(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	conn := openTestTerminal(t, b, 100, 30, t.TempDir())
	out := readTerminal(t, conn)

	send(t, conn, "stty size\n")
	out.until("30 100")

	require.NoError(t, conn.Resize(context.Background(), 132, 43))
	send(t, conn, "stty size\n")
	out.until("43 132")

	alive, attached, err := conn.Status(context.Background())
	require.NoError(t, err)
	assert.True(t, alive)
	assert.True(t, attached)
}

func TestOpenTerminalReattachReportsReplay(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	dir := t.TempDir()
	first := openTestTerminal(t, b, 80, 24, dir)
	assert.Zero(t, first.ReplayBytes(), "a new terminal has no scrollback")
	out := readTerminal(t, first)
	send(t, first, "echo marker-$((40+2))\n")
	out.until("marker-42")
	require.NoError(t, first.Close())

	second := openTestTerminal(t, b, 80, 24, dir)
	require.Positive(t, second.ReplayBytes())
	replay := readTerminal(t, second).first(second.ReplayBytes())
	assert.Contains(t, string(replay), "marker-42")
}

func TestTerminalStatusAfterExit(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	conn := openTestTerminal(t, b, 80, 24, t.TempDir())
	out := readTerminal(t, conn)
	send(t, conn, "exit\n")
	out.eof()
	alive, attached, err := conn.Status(context.Background())
	require.NoError(t, err)
	assert.False(t, alive)
	assert.False(t, attached)
}

func TestTerminalStatusAfterTakeover(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	dir := t.TempDir()
	a := openTestTerminal(t, b, 80, 24, dir)
	out := readTerminal(t, a)
	openTestTerminal(t, b, 80, 24, dir)
	out.eof()
	alive, attached, err := a.Status(context.Background())
	require.NoError(t, err)
	assert.True(t, alive, "the shell runs on under the other attachment")
	assert.True(t, attached, "the other attachment holds the terminal")
}

func TestTerminalStatusAfterDetach(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	conn := openTestTerminal(t, b, 80, 24, t.TempDir())
	require.NoError(t, conn.Close())
	require.Eventually(t, func() bool {
		alive, attached, err := conn.Status(context.Background())
		return err == nil && alive && !attached
	}, 2*time.Second, 20*time.Millisecond, "the shell runs on with nobody attached")
}

func TestTerminalCloseEndsRead(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	conn := openTestTerminal(t, b, 80, 24, t.TempDir())
	out := readTerminal(t, conn)
	require.NoError(t, conn.Close())
	out.eof()
}

func TestTerminalContextEndsAttachment(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := b.openTerminal(ctx, "sb", 80, 24, t.TempDir())
	require.NoError(t, err)
	defer conn.Close()
	out := readTerminal(t, conn)
	cancel()
	out.eof()
}

// A sandbox created before the terminal API answers its routes like any
// unknown route.
func TestOpenTerminalUnsupportedDaemon(t *testing.T) {
	old := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"`+api.CodeNotFound+`","message":"no such route"}}`)
	})
	b := newClientForDaemon(t, "sb", old)
	_, err := b.openTerminal(context.Background(), "sb", 80, 24, "")
	assert.ErrorIs(t, err, ErrTerminalUnsupported)
}

func TestOpenTerminalMissingSandbox(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	_, err := b.openTerminal(context.Background(), "no-such-sandbox", 80, 24, "")
	assert.ErrorIs(t, err, ErrSandboxNotFound)
}

func TestOpenTerminalRejectsBadSize(t *testing.T) {
	b := newClientWithSandboxd(t, "sb")
	_, err := b.openTerminal(context.Background(), "sb", 5000, 24, t.TempDir())
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrTerminalUnsupported)
}
