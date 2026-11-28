package sandboxd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

func (s *Server) startTerminal(w http.ResponseWriter, r *http.Request) {
	var req api.StartTerminalRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	t, created, err := s.terms.start(r.PathValue("name"), req)
	if errors.Is(err, errBadTerminalName) || errors.Is(err, errBadTerminalSize) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, t.snapshot())
}

// lookupTerminal finds the named terminal or writes the 404.
func (s *Server) lookupTerminal(w http.ResponseWriter, r *http.Request) *terminal {
	t, err := s.terms.get(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "terminal not found: "+r.PathValue("name"))
		return nil
	}
	return t
}

func (s *Server) getTerminal(w http.ResponseWriter, r *http.Request) {
	if t := s.lookupTerminal(w, r); t != nil {
		writeJSON(w, http.StatusOK, t.snapshot())
	}
}

func (s *Server) resizeTerminal(w http.ResponseWriter, r *http.Request) {
	t := s.lookupTerminal(w, r)
	if t == nil {
		return
	}
	var req api.ResizeTerminalRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	switch err := t.resize(req.Cols, req.Rows); {
	case errors.Is(err, errBadTerminalSize):
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
	case errors.Is(err, errTerminalNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, "terminal not found: "+r.PathValue("name"))
	case err != nil:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
	default:
		writeJSON(w, http.StatusOK, t.snapshot())
	}
}

func (s *Server) deleteTerminal(w http.ResponseWriter, r *http.Request) {
	t := s.lookupTerminal(w, r)
	if t == nil {
		return
	}
	t.kill()
	// A shell acts on the hangup at once; wait for it so the terminal is gone
	// when the reply arrives in the normal case.
	select {
	case <-t.done:
	case <-time.After(terminalKillGrace + time.Second):
	case <-r.Context().Done():
	}
	w.WriteHeader(http.StatusNoContent)
}

func isTerminalUpgrade(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), api.TerminalUpgradeProtocol) {
		return false
	}
	for _, v := range strings.Split(r.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(v), "upgrade") {
			return true
		}
	}
	return false
}

// attachTerminal turns the connection into the terminal's byte stream: the
// scrollback and then live output one way, input the other.
func (s *Server) attachTerminal(w http.ResponseWriter, r *http.Request) {
	t := s.lookupTerminal(w, r)
	if t == nil {
		return
	}
	if !isTerminalUpgrade(r) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "attach needs the headers Connection: Upgrade and Upgrade: "+api.TerminalUpgradeProtocol)
		return
	}
	a, scrollback, err := t.attach()
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "terminal not found: "+r.PathValue("name"))
		return
	}
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.detach(a)
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "cannot take over the connection: "+err.Error())
		return
	}
	defer conn.Close()
	defer t.detach(a)
	// The server set a deadline for reading the request headers.
	_ = conn.SetDeadline(time.Time{})

	head := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Connection: Upgrade\r\n" +
		"Upgrade: " + api.TerminalUpgradeProtocol + "\r\n" +
		api.TerminalReplayHeader + ": " + strconv.Itoa(len(scrollback)) + "\r\n\r\n"
	if _, err := conn.Write(append([]byte(head), scrollback...)); err != nil {
		return
	}

	// Input. It reads through rw: the server may have buffered the first bytes.
	go func() {
		defer a.end()
		buf := make([]byte, terminalInputChunk)
		for {
			n, err := rw.Reader.Read(buf)
			if n > 0 && t.write(buf[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case chunk := <-a.ch:
			if _, err := conn.Write(chunk); err != nil {
				return
			}
		case <-a.ended:
			// Send what was queued before the end, so the last output of a
			// shell that exited arrives.
			for {
				select {
				case chunk := <-a.ch:
					if _, err := conn.Write(chunk); err != nil {
						return
					}
				default:
					return
				}
			}
		}
	}
}
