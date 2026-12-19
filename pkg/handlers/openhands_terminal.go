package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"murdr/pkg/agentruntime"
	"murdr/pkg/database"
	"murdr/pkg/middleware"
	"murdr/pkg/model"
	"murdr/pkg/sandboxd/api"

	"github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

const (
	terminalDefaultCols = 80
	terminalDefaultRows = 24
	// terminalReadLimit bounds one message from the browser. A paste arrives
	// as one message.
	terminalReadLimit = 1 << 20
	terminalReadSize  = 32 << 10
	terminalWriteWait = 10 * time.Second
)

var (
	// terminalPingInterval keeps the socket alive through proxies that drop an
	// idle connection after 30 seconds, like the heartbeat of the message stream.
	terminalPingInterval = 25 * time.Second
)

// terminalRecheckInterval is how often an open terminal checks that its user
// may still use the agent. The check at connect is not enough: a terminal
// stays open for hours. Atomic because tests change it while a relay from an
// earlier test may still be reading it.
var terminalRecheckInterval atomic.Int64

func init() {
	terminalRecheckInterval.Store(int64(60 * time.Second))
}

// terminalStream is what the relay needs from an attachment to a sandbox's
// terminal. *agentruntime.TerminalConn is the real one.
type terminalStream interface {
	io.ReadWriteCloser
	ReplayBytes() int64
	Resize(ctx context.Context, cols, rows uint16) error
	Status(ctx context.Context) (alive, attached bool, err error)
}

// openTerminal is a variable so that tests can replace the sandbox.
var openTerminal = func(ctx context.Context, sandbox string, cols, rows uint16) (terminalStream, error) {
	conn, err := agentruntime.OpenTerminal(ctx, sandbox, cols, rows)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

// terminalUpgrader keeps the library's origin check: it refuses, with 403, an
// Origin whose host is not the request's own. The session cookie is
// SameSite=Strict as well; a root shell deserves both.
var terminalUpgrader = websocket.FastHTTPUpgrader{
	ReadBufferSize:  terminalReadSize,
	WriteBufferSize: terminalReadSize,
}

// terminalSession is what the relay keeps from the request. The request's own
// context is gone once the connection is a WebSocket.
type terminalSession struct {
	agentID, userID, orgID uuid.UUID
	sandbox                string
	cols, rows             uint16
}

// terminalControl is a text message of the terminal socket, in either direction.
type terminalControl struct {
	Type  string `json:"type"`
	Bytes *int64 `json:"bytes,omitempty"`
	Code  string `json:"code,omitempty"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
}

// terminalDimension reads cols or rows from the query. Absent means fallback.
func terminalDimension(c fiber.Ctx, name string, fallback uint16) (uint16, bool) {
	raw := c.Query(name)
	if raw == "" {
		return fallback, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > api.TerminalMaxDimension {
		return 0, false
	}
	return uint16(v), true
}

// OpenHandsAgentTerminal is the WebSocket behind the agent page's Terminal
// tab: an interactive root shell in the agent's sandbox. The shell lives in
// the sandbox and outlasts the socket; connecting again attaches to it.
//
// Binary messages carry terminal bytes both ways. Text messages are JSON: the
// server first sends {"type":"replay","bytes":N} (the next N bytes are
// scrollback), and ends with {"type":"exit"} or {"type":"error","code":...}
// where the code is "unsupported", "not_running" or "displaced". The browser
// sends {"type":"resize","cols":N,"rows":N}. A socket that ends without a
// final message was cut off, and the page connects again.
//
// What is typed and printed is never logged: it contains credentials.
func OpenHandsAgentTerminal(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	cols, colsOK := terminalDimension(c, "cols", terminalDefaultCols)
	rows, rowsOK := terminalDimension(c, "rows", terminalDefaultRows)
	if !colsOK || !rowsOK {
		return c.Status(fiber.StatusBadRequest).SendString("cols and rows must be 1 to " + strconv.Itoa(api.TerminalMaxDimension))
	}
	sess := terminalSession{
		agentID: cfg.ID,
		userID:  middleware.GetUserIdFromSessionAsUUID(c),
		orgID:   middleware.GetOrgIdFromSessionAsUUID(c),
		sandbox: cfg.Settings.SandboxName,
		cols:    cols,
		rows:    rows,
	}
	// The upgrader answers a failed handshake itself.
	_ = terminalUpgrader.Upgrade(c.RequestCtx(), func(ws *websocket.Conn) { runTerminal(ws, sess) })
	return nil
}

// canStillAccessAgent repeats the checks of RequiresUser and loadOwnedAgent
// for a user whose request is long over.
func canStillAccessAgent(userID, orgID, agentID uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	role, found, err := model.FindLiveRole(ctx, database.DB, userID, orgID)
	if err != nil || !found {
		return false
	}
	return visibleAgentQuery(agentID, orgID, userID, role.Permissions.IsAgentAdmin).First(&model.AgentConfig{}).Error == nil
}

// terminalSocket serializes writes: the library allows one writer at a time,
// and output, pings and control messages come from different goroutines.
type terminalSocket struct {
	ws *websocket.Conn
	mu sync.Mutex
}

func (s *terminalSocket) write(kind int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.ws.SetWriteDeadline(time.Now().Add(terminalWriteWait))
	return s.ws.WriteMessage(kind, data)
}

func (s *terminalSocket) control(msg terminalControl) error {
	raw, _ := json.Marshal(msg)
	return s.write(websocket.TextMessage, raw)
}

// finish sends a final control message and a normal close.
func (s *terminalSocket) finish(msg terminalControl) {
	if s.control(msg) != nil {
		return
	}
	_ = s.write(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
}

func runTerminal(ws *websocket.Conn, sess terminalSession) {
	// The server takes the connection back when this function returns, so
	// the goroutines that use it must have ended by then. Closing the socket
	// does not release the one that reads from the browser: hijackConn.Close
	// is a no-op unless the server keeps hijacked connections. An expired
	// read deadline does. The deferred cancel below runs first, so the reader
	// sees ctx done and does not push the deadline out again.
	var wg sync.WaitGroup
	defer func() {
		_ = ws.SetReadDeadline(time.Now())
		_ = ws.Close()
		wg.Wait()
	}()
	sock := &terminalSocket{ws: ws}

	if sess.sandbox == "" {
		sock.finish(terminalControl{Type: "error", Code: "not_running"})
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := openTerminal(ctx, sess.sandbox, sess.cols, sess.rows)
	switch {
	case errors.Is(err, agentruntime.ErrTerminalUnsupported):
		sock.finish(terminalControl{Type: "error", Code: "unsupported"})
		return
	case errors.Is(err, agentruntime.ErrSandboxNotFound):
		sock.finish(terminalControl{Type: "error", Code: "not_running"})
		return
	case err != nil:
		// No final message: the page tries again.
		log.Printf("openhands terminal: agent=%s open failed: %v", sess.agentID, err)
		return
	}
	defer stream.Close()

	started := time.Now()
	log.Printf("openhands terminal: attach agent=%s user=%s", sess.agentID, sess.userID)
	defer func() {
		log.Printf("openhands terminal: detach agent=%s user=%s after=%s", sess.agentID, sess.userID, time.Since(started).Round(time.Second))
	}()

	// Whatever ends the session cancels ctx; that must also release the read
	// of the terminal below.
	go func() {
		<-ctx.Done()
		_ = stream.Close()
	}()

	replay := stream.ReplayBytes()
	if sock.control(terminalControl{Type: "replay", Bytes: &replay}) != nil {
		return
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		terminalInput(ctx, cancel, ws, stream)
	}()
	go func() {
		defer wg.Done()
		terminalWatch(ctx, cancel, sock, sess)
	}()

	buf := make([]byte, terminalReadSize)
	for {
		n, err := stream.Read(buf)
		if n > 0 && sock.write(websocket.BinaryMessage, buf[:n]) != nil {
			return
		}
		if err != nil {
			break
		}
	}
	if ctx.Err() != nil {
		// The browser left, or the user lost access.
		return
	}

	// The terminal ended the stream. Ask the sandbox why.
	actx, acancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer acancel()
	alive, attached, err := stream.Status(actx)
	switch {
	case err != nil:
		// The sandbox is not answering; it probably restarted. No final
		// message, so the page connects again and gets a new shell.
	case !alive:
		sock.finish(terminalControl{Type: "exit"})
	case attached:
		sock.finish(terminalControl{Type: "error", Code: "displaced"})
	default:
		// The sandbox dropped this attachment because the browser fell
		// behind the output. No final message: the page connects again and
		// gets the scrollback.
	}
}

// terminalInput passes what the browser sends to the terminal until the
// socket ends.
func terminalInput(ctx context.Context, cancel context.CancelFunc, ws *websocket.Conn, stream terminalStream) {
	defer cancel()
	ws.SetReadLimit(terminalReadLimit)
	// A browser that vanished without closing stops answering pings.
	readWait := 2*terminalPingInterval + terminalWriteWait
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ws.SetReadDeadline(time.Now().Add(readWait))
	})
	for {
		kind, data, err := ws.ReadMessage()
		// Once the session is over, runTerminal expires the read deadline to
		// release this loop; extending it here would hold that up.
		if err != nil || ctx.Err() != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		switch kind {
		case websocket.BinaryMessage:
			if _, err := stream.Write(data); err != nil {
				return
			}
		case websocket.TextMessage:
			var msg terminalControl
			if json.Unmarshal(data, &msg) != nil || msg.Type != "resize" {
				continue
			}
			if msg.Cols < 1 || msg.Cols > api.TerminalMaxDimension || msg.Rows < 1 || msg.Rows > api.TerminalMaxDimension {
				continue
			}
			rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
			_ = stream.Resize(rctx, uint16(msg.Cols), uint16(msg.Rows))
			rcancel()
		}
	}
}

// terminalWatch pings the browser and ends the session when its user may no
// longer use the agent.
func terminalWatch(ctx context.Context, cancel context.CancelFunc, sock *terminalSocket, sess terminalSession) {
	ping := time.NewTicker(terminalPingInterval)
	defer ping.Stop()
	recheck := time.NewTicker(time.Duration(terminalRecheckInterval.Load()))
	defer recheck.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if sock.write(websocket.PingMessage, nil) != nil {
				cancel()
				return
			}
		case <-recheck.C:
			if !canStillAccessAgent(sess.userID, sess.orgID, sess.agentID) {
				log.Printf("openhands terminal: agent=%s user=%s lost access, closing", sess.agentID, sess.userID)
				cancel()
				return
			}
		}
	}
}
