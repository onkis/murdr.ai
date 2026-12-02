package agentruntime

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/sandboxd"
	"tiga-bot/pkg/sandboxd/api"
)

// newClientForDaemon returns a client with one sandbox, `name`, whose sandboxd
// is handler: the fake engine publishes the test server's port for it, as the
// real engine does for a server that is not on the sandbox network.
func newClientForDaemon(t *testing.T, name string, handler http.Handler) *SandboxClient {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	b, eng := newTestSandboxClient(t, "")
	eng.containers[name] = &fakeContainer{id: "id-" + name, cfg: &container.Config{Image: "agent:test"}, state: "running"}
	eng.hostPorts = map[string]string{name: u.Port()}
	return b
}

// newClientWithSandboxd returns a client whose sandbox `name` runs the real
// daemon in this process. Commands run on this machine, so tests keep to
// temporary directories.
func newClientWithSandboxd(t *testing.T, name string) *SandboxClient {
	t.Helper()
	d, err := sandboxd.New(sandboxd.Options{LogDir: t.TempDir(), Version: "test"})
	require.NoError(t, err)
	t.Cleanup(d.Close)
	return newClientForDaemon(t, name, d.Handler())
}

// TestScanStreamLogs_LargeLine prevents a recurrence of the "bufio.Scanner: token too long" error.
// The stream must keep one JSON line that exceeds the default 64 KiB scanner limit.
func TestScanStreamLogs_LargeLine(t *testing.T) {
	for _, size := range []int{64<<10 + 1, 1 << 20} { // The sizes are more than 64 KiB and exactly 1 MiB.
		big := strings.Repeat("x", size)
		var got []string
		var streamErr error
		scanStreamLogs(strings.NewReader(big+"\n"), nil, logStreamOptions{
			OnLog:   func(l string) { got = append(got, l) },
			OnError: func(e error) { streamErr = e },
		})
		if streamErr != nil {
			t.Fatalf("size %d: unexpected stream error: %v", size, streamErr)
		}
		if len(got) != 1 {
			t.Fatalf("size %d: got %d lines, want 1", size, len(got))
		}
		if len(got[0]) != size {
			t.Fatalf("size %d: line truncated to %d bytes", size, len(got[0]))
		}
	}
}

// TestScanStreamLogs_BeyondCapErrors checks the limit that the replay fallback uses.
// A line larger than streamLineCap causes a scanner error. The scanner emits no partial line, so recoverViaReplay can get the transcript again.
func TestScanStreamLogs_BeyondCapErrors(t *testing.T) {
	big := strings.Repeat("x", streamLineCap+1)
	var got []string
	var streamErr error
	scanStreamLogs(strings.NewReader(big+"\n"), nil, logStreamOptions{
		OnLog:   func(l string) { got = append(got, l) },
		OnError: func(e error) { streamErr = e },
	})
	if streamErr == nil {
		t.Fatal("want a token-too-long error for a line beyond streamLineCap, got nil")
	}
	if len(got) != 0 {
		t.Fatalf("want no lines emitted past the cap, got %d", len(got))
	}
}

// The stream is the process's own output: a line passes through as it is,
// including text that the old transport used as a marker.
func TestScanStreamLogs_PassesLinesUnchanged(t *testing.T) {
	in := "stdout:hello\n[keepalive]\n\nplain\nlast without newline"
	var got []string
	scanStreamLogs(strings.NewReader(in), nil, logStreamOptions{
		OnLog: func(l string) { got = append(got, l) },
	})
	want := []string{"stdout:hello", "[keepalive]", "", "plain", "last without newline"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

// TestScanStreamLogs_CancelledSuppressesError checks that a read error after Close() does not cause a stream failure when cancelled()==true.
func TestScanStreamLogs_CancelledSuppressesError(t *testing.T) {
	var streamErr error
	scanStreamLogs(errReader{}, func() bool { return true }, logStreamOptions{
		OnError: func(e error) { streamErr = e },
	})
	if streamErr != nil {
		t.Fatalf("cancelled stream should not report an error, got %v", streamErr)
	}
}

func TestTimeoutSeconds(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int64
	}{
		{0, 0},
		{-time.Second, 0},
		{-time.Hour, 0},
		// A sub-second limit must not truncate to 0, which sandboxd reads as no limit.
		{time.Millisecond, 1},
		{500 * time.Millisecond, 1},
		{time.Second, 1},
		{1500 * time.Millisecond, 2},
		{30 * time.Minute, 1800},
	}
	for _, c := range cases {
		require.Equal(t, c.want, timeoutSeconds(c.in), "timeoutSeconds(%v)", c.in)
	}
}

// The tests below run the client against the real daemon.

func waitDone(t *testing.T, b *SandboxClient, sandbox, name string) ProcessStatus {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st, err := b.GetProcess(context.Background(), sandbox, name)
		require.NoError(t, err)
		if st.Done {
			return st
		}
		require.False(t, time.Now().After(deadline), "process %s still running", name)
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSandboxClient_ProcessLifecycle(t *testing.T) {
	ctx := context.Background()
	b := newClientWithSandboxd(t, "sb")
	workdir := filepath.Join(t.TempDir(), "work")

	require.NoError(t, b.ExecProcess(ctx, "sb", "job", `echo "v=$V"; echo oops >&2; exit 4`, []string{"V=a=b", "ignored"}, time.Minute, workdir))
	st := waitDone(t, b, "sb", "job")
	assert.Equal(t, ProcessStatus{Done: true, ExitCode: 4}, st)

	stdout, stderr, err := b.GetProcessLogs(ctx, "sb", "job")
	require.NoError(t, err)
	assert.Equal(t, "v=a=b\n", stdout, "the value keeps everything after the first '='")
	assert.Equal(t, "oops\n", stderr)

	// The name is free again once its process has finished.
	require.NoError(t, b.ExecProcess(ctx, "sb", "job", "echo again", nil, 0, ""))
	assert.Equal(t, ProcessStatus{Done: true}, waitDone(t, b, "sb", "job"))
	stdout, _, err = b.GetProcessLogs(ctx, "sb", "job")
	require.NoError(t, err)
	assert.Equal(t, "again\n", stdout)

	_, err = b.GetProcess(ctx, "sb", "nope")
	assert.ErrorIs(t, err, ErrProcessNotFound)
	assert.ErrorIs(t, b.KillProcess(ctx, "sb", "nope"), ErrProcessNotFound)
	assert.NoError(t, b.KillProcess(ctx, "sb", "job"), "killing a finished process is not an error")

	_, err = b.GetProcess(ctx, "no-such-sandbox", "job")
	assert.ErrorIs(t, err, ErrSandboxNotFound)
	assert.ErrorIs(t, b.ExecProcess(ctx, "no-such-sandbox", "x", "true", nil, 0, ""), ErrSandboxNotFound)
}

func TestSandboxClient_KillAndTimeout(t *testing.T) {
	ctx := context.Background()
	b := newClientWithSandboxd(t, "sb")

	require.NoError(t, b.ExecProcess(ctx, "sb", "loop", "sleep 300", nil, 0, ""))
	require.NoError(t, b.KillProcess(ctx, "sb", "loop"))
	st := waitDone(t, b, "sb", "loop")
	assert.True(t, st.Killed)
	assert.Equal(t, api.KilledByRequest, st.KilledBy)

	require.NoError(t, b.ExecProcess(ctx, "sb", "slow", "sleep 300", nil, 500*time.Millisecond, ""))
	st = waitDone(t, b, "sb", "slow")
	assert.True(t, st.Killed)
	assert.Equal(t, api.KilledByTimeout, st.KilledBy, "a sub-second limit rounds up to one second, not to no limit")
}

func TestSandboxClient_StreamAndReplay(t *testing.T) {
	ctx := context.Background()
	b := newClientWithSandboxd(t, "sb")

	// One line is longer than the live stream accepts.
	huge := streamLineCap + 1024
	require.NoError(t, b.ExecProcess(ctx, "sb", "big",
		`echo first; head -c `+strconv.Itoa(huge)+` /dev/zero | tr '\0' 'x'; echo; echo last`, nil, time.Minute, ""))

	var live []string
	var streamErr error
	ctrl, err := b.streamProcessLogs(ctx, "sb", "big", logStreamOptions{
		OnLog:   func(l string) { live = append(live, l) },
		OnError: func(e error) { streamErr = e },
	})
	require.NoError(t, err)
	ctrl.Wait()
	require.Error(t, streamErr, "the live stream must stop at a line beyond its cap")
	assert.Equal(t, []string{"first"}, live)

	// The replay has no line limit and returns the whole transcript.
	waitDone(t, b, "sb", "big")
	var replay []string
	require.NoError(t, b.readProcessOutput(ctx, "sb", "big", func(l string) { replay = append(replay, l) }))
	require.Len(t, replay, 3)
	assert.Equal(t, "first", replay[0])
	assert.Len(t, replay[1], huge)
	assert.Equal(t, "last", replay[2])

	_, err = b.streamProcessLogs(ctx, "sb", "nope", logStreamOptions{})
	assert.ErrorIs(t, err, ErrProcessNotFound)
	_, err = b.streamProcessLogs(ctx, "no-such-sandbox", "big", logStreamOptions{})
	assert.ErrorIs(t, err, ErrSandboxNotFound)
}

func TestSandboxClient_StreamCloseStopsARunningStream(t *testing.T) {
	ctx := context.Background()
	b := newClientWithSandboxd(t, "sb")
	require.NoError(t, b.ExecProcess(ctx, "sb", "idle", "echo up; sleep 300", nil, 0, ""))

	got := make(chan string, 4)
	var streamErr error
	ctrl, err := b.streamProcessLogs(ctx, "sb", "idle", logStreamOptions{
		OnLog:   func(l string) { got <- l },
		OnError: func(e error) { streamErr = e },
	})
	require.NoError(t, err)
	select {
	case l := <-got:
		assert.Equal(t, "up", l)
	case <-time.After(10 * time.Second):
		t.Fatal("no output arrived")
	}
	ctrl.Close()
	ctrl.Wait()
	assert.NoError(t, streamErr, "a deliberate Close is not a stream failure")
	require.NoError(t, b.KillProcess(ctx, "sb", "idle"))
}

func TestSandboxClient_Files(t *testing.T) {
	ctx := context.Background()
	b := newClientWithSandboxd(t, "sb")
	root := t.TempDir()
	file := filepath.Join(root, "deep", "er", "a b#c?.bin")
	blob := append([]byte{0x00, 0xff, 0x80}, bytes.Repeat([]byte("data"), 2<<20)...) // 8 MiB, not UTF-8

	require.NoError(t, b.FsWriteBinary(ctx, "sb", file, blob), "parents are created and a large body goes in one request")
	got, err := b.FsReadBinary(ctx, "sb", file)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(blob, got), "bytes must survive unchanged")

	require.NoError(t, b.FsWrite(ctx, "sb", file, []byte("short")), "a write replaces the file")
	got, err = b.FsRead(ctx, "sb", file)
	require.NoError(t, err)
	assert.Equal(t, "short", string(got))
	require.NoError(t, b.FsWrite(ctx, "sb", filepath.Join(root, "empty"), nil))

	st, err := b.FsStatPath(ctx, "sb", file)
	require.NoError(t, err)
	assert.Equal(t, FsStat{Size: 5}, st)
	st, err = b.FsStatPath(ctx, "sb", root)
	require.NoError(t, err)
	assert.Equal(t, FsStat{IsDir: true}, st)

	entries, err := b.FsListDir(ctx, "sb", root+"/")
	require.NoError(t, err)
	byName := map[string]FsDirEntry{}
	for _, e := range entries {
		assert.WithinDuration(t, time.Now(), e.ModTime, time.Minute, e.Name)
		e.ModTime = time.Time{}
		byName[e.Name] = e
	}
	assert.Equal(t, map[string]FsDirEntry{
		"deep":  {Name: "deep", Path: root + "/deep", IsDir: true, Mode: "0755"},
		"empty": {Name: "empty", Path: root + "/empty", Mode: "0644"},
	}, byName)

	missing := filepath.Join(root, "missing")
	_, err = b.FsRead(ctx, "sb", missing)
	assert.ErrorIs(t, err, ErrFileNotFound)
	_, err = b.FsStatPath(ctx, "sb", missing)
	assert.ErrorIs(t, err, ErrFileNotFound)
	_, err = b.FsListDir(ctx, "sb", missing)
	assert.ErrorIs(t, err, ErrFileNotFound)
	_, err = b.FsListDir(ctx, "sb", file)
	assert.ErrorIs(t, err, ErrNotADirectory)

	require.NoError(t, b.FsDelete(ctx, "sb", file))
	assert.NoError(t, b.FsDelete(ctx, "sb", file), "deleting a missing file is not an error")
	assert.NoError(t, b.FsDelete(ctx, "no-such-sandbox", file), "nor is deleting in a missing sandbox")
	_, err = b.FsRead(ctx, "sb", file)
	assert.ErrorIs(t, err, ErrFileNotFound)
	_, err = b.FsRead(ctx, "no-such-sandbox", file)
	assert.ErrorIs(t, err, ErrSandboxNotFound)
}

// The readiness check must not take another daemon on the port, or sandboxd
// with another API version, for a ready sandbox.
func TestSandboxClient_HealthRejectsOtherDaemons(t *testing.T) {
	ctx := context.Background()
	real := newClientWithSandboxd(t, "sb")
	base, err := real.sandboxURL(ctx, "sb")
	require.NoError(t, err)
	require.NoError(t, real.pingSandboxd(ctx, base))

	reply := func(body string) *SandboxClient {
		return newClientForDaemon(t, "sb", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
	}
	for name, body := range map[string]string{
		"the daemon this replaced": `{"status":"ok","version":"1.2.3"}`,
		"a newer API":              `{"name":"sandboxd","api":99}`,
	} {
		b := reply(body)
		base, err := b.sandboxURL(ctx, "sb")
		require.NoError(t, err)
		assert.Error(t, b.pingSandboxd(ctx, base), name)
	}
}
