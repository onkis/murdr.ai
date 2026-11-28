package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTerminal stands in for an attachment to a sandbox's terminal.
type fakeTerminal struct {
	replay   int64
	out      chan []byte // what the terminal prints; close it to end the stream
	alive    bool
	attached bool // somebody else holds the terminal
	aliveErr error

	mu      sync.Mutex
	input   []byte
	resizes [][2]uint16

	closed    chan struct{}
	closeOnce sync.Once
}

func newFakeTerminal() *fakeTerminal {
	return &fakeTerminal{out: make(chan []byte, 16), closed: make(chan struct{}), alive: true, attached: true}
}

func (f *fakeTerminal) Read(p []byte) (int, error) {
	select {
	case b, ok := <-f.out:
		if !ok {
			return 0, io.EOF
		}
		return copy(p, b), nil
	case <-f.closed:
		return 0, io.ErrClosedPipe
	}
}

func (f *fakeTerminal) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.input = append(f.input, p...)
	return len(p), nil
}

func (f *fakeTerminal) Close() error {
	f.closeOnce.Do(func() { close(f.closed) })
	return nil
}

func (f *fakeTerminal) ReplayBytes() int64 { return f.replay }

func (f *fakeTerminal) Resize(_ context.Context, cols, rows uint16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resizes = append(f.resizes, [2]uint16{cols, rows})
	return nil
}

func (f *fakeTerminal) Status(context.Context) (bool, bool, error) {
	return f.alive, f.alive && f.attached, f.aliveErr
}

func (f *fakeTerminal) typed() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.input)
}

func (f *fakeTerminal) resized() [][2]uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]uint16(nil), f.resizes...)
}

// terminalOpens records how the relay asked for a terminal.
type terminalOpens struct {
	mu    sync.Mutex
	calls []struct {
		sandbox    string
		cols, rows uint16
	}
}

func (o *terminalOpens) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.calls)
}

// useFakeTerminal makes the relay open term (or fail with err) for the test.
func useFakeTerminal(t *testing.T, term *fakeTerminal, err error) *terminalOpens {
	t.Helper()
	opens := &terminalOpens{}
	restore := handlers.SetOpenTerminal(func(_ context.Context, sandbox string, cols, rows uint16) (handlers.TerminalStream, error) {
		opens.mu.Lock()
		opens.calls = append(opens.calls, struct {
			sandbox    string
			cols, rows uint16
		}{sandbox, cols, rows})
		opens.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return term, nil
	})
	t.Cleanup(restore)
	return opens
}

// newTerminalTestServer serves the terminal route on a real listener, behind
// injected session locals, and returns its ws:// base URL.
func newTerminalTestServer(t *testing.T, userID, orgID uuid.UUID, isAgentAdmin bool) string {
	t.Helper()
	app := fiber.New()
	app.Get("/agents/:id/terminal", func(c fiber.Ctx) error {
		c.Locals("user_id", userID.String())
		c.Locals("org_id", orgID.String())
		c.Locals("is_agent_admin", isAgentAdmin)
		return handlers.OpenHandsAgentTerminal(c)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.ShutdownWithTimeout(time.Second) })
	return "ws://" + ln.Addr().String()
}

func dialTerminal(t *testing.T, base string, agentID uuid.UUID, query string, header http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(base+"/agents/"+agentID.String()+"/terminal"+query, header)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	return conn, resp, err
}

func mustDialTerminal(t *testing.T, base string, agentID uuid.UUID, query string) *websocket.Conn {
	t.Helper()
	conn, _, err := dialTerminal(t, base, agentID, query, nil)
	require.NoError(t, err)
	return conn
}

type terminalControl struct {
	Type  string `json:"type"`
	Bytes *int64 `json:"bytes"`
	Code  string `json:"code"`
}

// nextControl reads the next message and requires it to be a control message.
func nextControl(t *testing.T, conn *websocket.Conn) terminalControl {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, data, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, websocket.TextMessage, kind, "got binary %q", data)
	var msg terminalControl
	require.NoError(t, json.Unmarshal(data, &msg))
	return msg
}

// requireClosed requires that the socket ends without another message.
func requireClosed(t *testing.T, conn *websocket.Conn) error {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, data, err := conn.ReadMessage()
	require.Error(t, err, "got message kind %d: %q", kind, data)
	var netErr net.Error
	require.False(t, errors.As(err, &netErr) && netErr.Timeout(), "the socket stayed open")
	return err
}

// seedTerminalAgent returns an agent of the given user that has a sandbox.
func seedTerminalAgent(t *testing.T, orgID, userID uuid.UUID) model.AgentConfig {
	t.Helper()
	cfg := seedOpenHandsAgentWithKey(t, orgID, userID)
	cfg.Settings.SandboxName = "oh-" + uuid.NewString()
	require.NoError(t, database.DB.Save(&cfg).Error)
	return cfg
}

func terminalSetup(t *testing.T) (testhelper.SetupOrgAndUsersForTestingResult, model.AgentConfig) {
	t.Helper()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	return setup, seedTerminalAgent(t, setup.Org.ID, setup.Users[0].ID)
}

func TestTerminalRejectsOtherUsersAgent(t *testing.T) {
	setup, cfg := terminalSetup(t)
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[1].ID, setup.Org.ID, false)

	_, resp, err := dialTerminal(t, base, cfg.ID, "", nil)
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Zero(t, opens.count())
}

func TestTerminalRejectsAnotherOrg(t *testing.T) {
	_, cfg := terminalSetup(t)
	other, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	// Even an agent admin of another org.
	base := newTerminalTestServer(t, other.Users[0].ID, other.Org.ID, true)

	_, resp, err := dialTerminal(t, base, cfg.ID, "", nil)
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Zero(t, opens.count())
}

func TestTerminalAllowsAgentAdmin(t *testing.T) {
	setup, cfg := terminalSetup(t)
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[1].ID, setup.Org.ID, true)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	assert.Equal(t, "replay", nextControl(t, conn).Type)
	require.Equal(t, 1, opens.count())
	assert.Equal(t, cfg.Settings.SandboxName, opens.calls[0].sandbox)
}

func TestTerminalRejectsForeignOrigin(t *testing.T) {
	setup, cfg := terminalSetup(t)
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	_, resp, err := dialTerminal(t, base, cfg.ID, "", http.Header{"Origin": {"https://evil.example"}})
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Zero(t, opens.count())
}

func TestTerminalAcceptsOwnOrigin(t *testing.T) {
	setup, cfg := terminalSetup(t)
	useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn, _, err := dialTerminal(t, base, cfg.ID, "", http.Header{"Origin": {"http://" + base[len("ws://"):]}})
	require.NoError(t, err)
	assert.Equal(t, "replay", nextControl(t, conn).Type)
}

func TestTerminalNotRunning(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, setup.Users[0].ID) // no sandbox
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	msg := nextControl(t, conn)
	assert.Equal(t, "error", msg.Type)
	assert.Equal(t, "not_running", msg.Code)
	assert.True(t, websocket.IsCloseError(requireClosed(t, conn), websocket.CloseNormalClosure))
	assert.Zero(t, opens.count())
}

func TestTerminalSandboxMissing(t *testing.T) {
	setup, cfg := terminalSetup(t)
	useFakeTerminal(t, nil, agentruntime.ErrSandboxNotFound)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	msg := nextControl(t, conn)
	assert.Equal(t, "error", msg.Type)
	assert.Equal(t, "not_running", msg.Code)
}

func TestTerminalUnsupported(t *testing.T) {
	setup, cfg := terminalSetup(t)
	useFakeTerminal(t, nil, agentruntime.ErrTerminalUnsupported)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	msg := nextControl(t, conn)
	assert.Equal(t, "error", msg.Type)
	assert.Equal(t, "unsupported", msg.Code)
	assert.True(t, websocket.IsCloseError(requireClosed(t, conn), websocket.CloseNormalClosure))
}

// A failure that is neither of the known ones must look like a dropped
// connection, so the page tries again.
func TestTerminalOpenFailureClosesWithoutMessage(t *testing.T) {
	setup, cfg := terminalSetup(t)
	useFakeTerminal(t, nil, errors.New("engine unreachable"))
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	err := requireClosed(t, conn)
	assert.False(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "got %v", err)
}

func TestTerminalRelaysBothWays(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	term.replay = 5
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "?cols=100&rows=30")
	msg := nextControl(t, conn)
	assert.Equal(t, "replay", msg.Type)
	require.NotNil(t, msg.Bytes)
	assert.EqualValues(t, 5, *msg.Bytes)

	// Bytes that are not text must arrive unchanged.
	term.out <- []byte("hello")
	term.out <- []byte{'w', 'o', 0xff, 0xfe, 0x00}
	var got []byte
	for len(got) < 10 {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		kind, data, err := conn.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, websocket.BinaryMessage, kind)
		got = append(got, data...)
	}
	assert.Equal(t, []byte{'h', 'e', 'l', 'l', 'o', 'w', 'o', 0xff, 0xfe, 0x00}, got)

	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("ls\n")))
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"resize","cols":120,"rows":40}`)))
	require.Eventually(t, func() bool { return term.typed() == "ls\n" && len(term.resized()) == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, [2]uint16{120, 40}, term.resized()[0])
}

func TestTerminalIgnoresBadControlMessages(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	for _, bad := range []string{`not json`, `{"type":"resize","cols":0,"rows":0}`, `{"type":"resize","cols":5000,"rows":24}`, `{"type":"mystery"}`} {
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(bad)))
	}
	// The relay is still alive after them, and none became a resize or input.
	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte("ok")))
	require.Eventually(t, func() bool { return term.typed() == "ok" }, 5*time.Second, 10*time.Millisecond)
	assert.Empty(t, term.resized())
}

func TestTerminalDefaultsAndRejectsQuerySize(t *testing.T) {
	setup, cfg := terminalSetup(t)
	opens := useFakeTerminal(t, newFakeTerminal(), nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	require.Equal(t, 1, opens.count())
	assert.EqualValues(t, 80, opens.calls[0].cols)
	assert.EqualValues(t, 24, opens.calls[0].rows)

	for _, q := range []string{"?cols=5000&rows=24", "?cols=0&rows=24", "?cols=abc&rows=24", "?cols=80&rows=-1"} {
		_, resp, err := dialTerminal(t, base, cfg.ID, q, nil)
		require.Error(t, err, q)
		require.NotNil(t, resp, q)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, q)
	}
	assert.Equal(t, 1, opens.count())
}

func TestTerminalExit(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	term.alive = false
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	close(term.out)
	assert.Equal(t, "exit", nextControl(t, conn).Type)
	assert.True(t, websocket.IsCloseError(requireClosed(t, conn), websocket.CloseNormalClosure))
}

func TestTerminalDisplaced(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	close(term.out)
	msg := nextControl(t, conn)
	assert.Equal(t, "error", msg.Type)
	assert.Equal(t, "displaced", msg.Code)
}

// Review Focus 2: the sandbox dropped this attachment because the browser
// fell behind the output. Nobody took the terminal, so the page must see a
// dropped connection and connect again, not "opened in another window".
func TestTerminalDroppedForLagReconnects(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	term.attached = false
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	close(term.out)
	err := requireClosed(t, conn)
	assert.False(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "got %v", err)
}

// Review Focus 3: the sandbox restarted. The page must see a dropped
// connection, not a final state, so that it connects again.
func TestTerminalSandboxGone(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	term.aliveErr = errors.New("connection refused")
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	close(term.out)
	err := requireClosed(t, conn)
	assert.False(t, websocket.IsCloseError(err, websocket.CloseNormalClosure), "got %v", err)
}

func TestTerminalClosesWhenAccessIsLost(t *testing.T) {
	setup, cfg := terminalSetup(t)
	owner := setup.Users[1]
	role, found, err := model.FindLiveRole(context.Background(), database.DB, database.REDIS, owner.ID, setup.Org.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.False(t, role.Permissions.IsAgentAdmin, "the test needs a user who is not an agent admin")
	require.NoError(t, database.DB.Model(&cfg).Update("user_id", owner.ID).Error)

	term := newFakeTerminal()
	useFakeTerminal(t, term, nil)
	t.Cleanup(handlers.SetTerminalRecheckInterval(50 * time.Millisecond))
	base := newTerminalTestServer(t, owner.ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	// Still theirs: several checks pass.
	time.Sleep(200 * time.Millisecond)
	select {
	case <-term.closed:
		t.Fatal("the relay closed the terminal of its owner")
	default:
	}

	require.NoError(t, database.DB.Model(&cfg).Update("user_id", setup.Users[2].ID).Error)
	requireClosed(t, conn)
	select {
	case <-term.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the attachment stayed open")
	}
}

func TestTerminalClientCloseClosesStream(t *testing.T) {
	setup, cfg := terminalSetup(t)
	term := newFakeTerminal()
	useFakeTerminal(t, term, nil)
	base := newTerminalTestServer(t, setup.Users[0].ID, setup.Org.ID, false)

	conn := mustDialTerminal(t, base, cfg.ID, "")
	nextControl(t, conn)
	require.NoError(t, conn.Close())
	select {
	case <-term.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the attachment stayed open")
	}
}
