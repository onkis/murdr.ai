package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"tiga-bot/pkg/sandboxd/api"
)

// ErrTerminalUnsupported means the sandbox runs a sandboxd from before the
// terminal API. A sandbox keeps the daemon it was created with, so only
// creating the sandbox again helps.
var ErrTerminalUnsupported = errors.New("sandbox does not support terminals")

// terminalName is the one terminal each sandbox has.
const terminalName = "main"

// terminalHTTP carries terminal attachments. An attachment takes over its
// connection, so nothing is pooled, and it has no timeout: an attachment lasts
// as long as somebody watches the terminal.
var terminalHTTP = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}

// TerminalConn is one attachment to a sandbox's terminal: Read returns what
// the terminal prints and Write types into it. Read returns io.EOF when the
// shell exits or another attachment takes over; Status tells them apart.
//
// Nothing here logs what passes through: people type credentials into a shell.
type TerminalConn struct {
	client  *SandboxClient
	sandbox string
	stream  io.ReadWriteCloser
	cancel  context.CancelFunc
	replay  int64
}

func (t *TerminalConn) Read(p []byte) (int, error)  { return t.stream.Read(p) }
func (t *TerminalConn) Write(p []byte) (int, error) { return t.stream.Write(p) }

// Close ends the attachment. The shell runs on.
func (t *TerminalConn) Close() error {
	t.cancel()
	return t.stream.Close()
}

// ReplayBytes is how many of the first bytes Read returns are scrollback from
// before this attachment.
func (t *TerminalConn) ReplayBytes() int64 { return t.replay }

// Resize sets the terminal's window size.
func (t *TerminalConn) Resize(ctx context.Context, cols, rows uint16) error {
	_, err := t.client.call(ctx, t.sandbox, request{
		method: http.MethodPost,
		path:   "/v1/terminals/" + terminalName + "/resize",
		body:   api.ResizeTerminalRequest{Cols: cols, Rows: rows},
	})
	return err
}

// Status reports whether the shell still exists in the sandbox and whether a
// stream is attached to it. After this attachment ended: not alive means the
// shell exited, alive and attached means another attachment took over, alive
// and not attached means the sandbox dropped this one for falling behind. An
// error means the sandbox could not be asked.
func (t *TerminalConn) Status(ctx context.Context) (alive, attached bool, err error) {
	raw, err := t.client.call(ctx, t.sandbox, request{method: http.MethodGet, path: "/v1/terminals/" + terminalName})
	if isNotFound(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var info api.Terminal
	if err := json.Unmarshal(raw, &info); err != nil {
		return false, false, err
	}
	return true, info.Attached, nil
}

// OpenTerminal attaches to the terminal of the named sandbox and starts its
// shell first when there is none. ctx bounds the whole attachment.
//
// It returns ErrSandboxNotFound when the sandbox does not exist and
// ErrTerminalUnsupported when its sandboxd has no terminal API.
func OpenTerminal(ctx context.Context, sandbox string, cols, rows uint16) (*TerminalConn, error) {
	bx, err := sandboxClient()
	if err != nil {
		return nil, err
	}
	return bx.OpenTerminal(ctx, sandbox, cols, rows)
}

// OpenTerminal is the method form of the package function.
func (b *SandboxClient) OpenTerminal(ctx context.Context, sandbox string, cols, rows uint16) (*TerminalConn, error) {
	return b.openTerminal(ctx, sandbox, cols, rows, sandboxWorkDir)
}

func (b *SandboxClient) openTerminal(ctx context.Context, sandbox string, cols, rows uint16, workdir string) (*TerminalConn, error) {
	_, err := b.call(ctx, sandbox, request{
		method: http.MethodPost,
		path:   "/v1/terminals/" + terminalName,
		body:   api.StartTerminalRequest{Cols: cols, Rows: rows, Workdir: workdir},
	})
	if err != nil {
		if errors.Is(err, ErrSandboxNotFound) {
			return nil, err
		}
		// A daemon with the terminal API never answers this request with 404.
		if isNotFound(err) {
			return nil, ErrTerminalUnsupported
		}
		return nil, fmt.Errorf("start terminal: %w", err)
	}

	base, err := b.sandboxURL(ctx, sandbox)
	if err != nil {
		return nil, err
	}
	actx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(actx, http.MethodGet, base+"/v1/terminals/"+terminalName+"/attach", nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", api.TerminalUpgradeProtocol)
	resp, err := terminalHTTP.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("attach terminal: %w", err)
	}
	stream, ok := resp.Body.(io.ReadWriteCloser)
	if resp.StatusCode != http.StatusSwitchingProtocols || !ok {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("attach terminal: sandboxd answered %d", resp.StatusCode)
	}
	replay, err := strconv.ParseInt(resp.Header.Get(api.TerminalReplayHeader), 10, 64)
	if err != nil || replay < 0 {
		_ = stream.Close()
		cancel()
		return nil, fmt.Errorf("attach terminal: bad %s header %q", api.TerminalReplayHeader, resp.Header.Get(api.TerminalReplayHeader))
	}
	// After the upgrade the context no longer reaches the connection, so end
	// it by hand. Close cancels actx too, which stops this goroutine.
	go func() {
		<-actx.Done()
		_ = stream.Close()
	}()
	return &TerminalConn{client: b, sandbox: sandbox, stream: stream, cancel: cancel, replay: replay}, nil
}
