// Package sandboxd is the daemon that runs inside every agent sandbox. The
// server uses it to run commands there and to read and write files. Package
// api documents the routes.
//
// It has no authentication. A sandbox's own network is the only thing that
// can reach it, and the server is the only other member of that network.
//
// The process handling follows what Blaxel's MIT-licensed sandbox-api, which
// this replaces, learned in production: commands run in their own process
// group, output goes to files and never accumulates in memory, and a finished
// process stays readable.
package sandboxd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

// maxStartBody bounds a start request; the environment can carry a long prompt.
const maxStartBody = 32 << 20

// Options configures a Server.
type Options struct {
	// LogDir holds process output. It is emptied at start.
	LogDir string
	// Version is reported by the health route.
	Version string
	// terminalIdle is how long a terminal lives with nobody attached. Zero
	// means a day; tests shorten it.
	terminalIdle time.Duration
}

// Server is the daemon without its listener.
type Server struct {
	procs   *manager
	terms   *terminalManager
	version string
	started time.Time
}

// New prepares the log directory and returns a Server.
func New(opts Options) (*Server, error) {
	if opts.LogDir == "" {
		return nil, errors.New("sandboxd: LogDir is required")
	}
	m, err := newManager(opts.LogDir)
	if err != nil {
		return nil, err
	}
	return &Server{procs: m, terms: newTerminalManager(opts.terminalIdle), version: opts.Version, started: time.Now()}, nil
}

// Close kills every running process and terminal and removes process output.
func (s *Server) Close() {
	s.procs.close()
	s.terms.close()
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/processes", s.startProcess)
	mux.HandleFunc("GET /v1/processes/{name}", s.getProcess)
	mux.HandleFunc("POST /v1/processes/{name}/kill", s.killProcess)
	mux.HandleFunc("GET /v1/processes/{name}/output", s.processOutput)
	mux.HandleFunc("GET /v1/processes/{name}/output/stream", s.streamOutput)
	mux.HandleFunc("GET /v1/files/stat", s.statFile)
	mux.HandleFunc("GET /v1/files/list", s.listFiles)
	mux.HandleFunc("GET /v1/files/content", s.readFile)
	mux.HandleFunc("PUT /v1/files/content", s.writeFile)
	mux.HandleFunc("DELETE /v1/files", s.deleteFile)
	mux.HandleFunc("POST /v1/terminals/{name}", s.startTerminal)
	mux.HandleFunc("GET /v1/terminals/{name}", s.getTerminal)
	mux.HandleFunc("GET /v1/terminals/{name}/attach", s.attachTerminal)
	mux.HandleFunc("POST /v1/terminals/{name}/resize", s.resizeTerminal)
	mux.HandleFunc("DELETE /v1/terminals/{name}", s.deleteTerminal)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no such route: "+r.Method+" "+r.URL.Path)
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, api.ErrorResponse{Error: api.Error{Code: code, Message: message}})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, api.Health{
		Name:          api.DaemonName,
		API:           api.APIVersion,
		Version:       s.version,
		UptimeSeconds: int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) startProcess(w http.ResponseWriter, r *http.Request) {
	var req api.StartProcessRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxStartBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	p, err := s.procs.start(req)
	if errors.Is(err, errProcessRunning) {
		writeError(w, http.StatusConflict, api.CodeConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p.snapshot())
}

// lookup finds the named process or writes the 404.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) *process {
	p, err := s.procs.get(r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "process not found: "+r.PathValue("name"))
		return nil
	}
	return p
}

func (s *Server) getProcess(w http.ResponseWriter, r *http.Request) {
	if p := s.lookup(w, r); p != nil {
		writeJSON(w, http.StatusOK, p.snapshot())
	}
}

func (s *Server) killProcess(w http.ResponseWriter, r *http.Request) {
	p := s.lookup(w, r)
	if p == nil {
		return
	}
	p.kill(api.KilledByRequest)
	// SIGKILL takes effect at once; wait for it so the reply shows the final
	// state in the normal case.
	select {
	case <-p.done:
	case <-time.After(drainGrace + time.Second):
	case <-r.Context().Done():
	}
	writeJSON(w, http.StatusOK, p.snapshot())
}

func (s *Server) processOutput(w http.ResponseWriter, r *http.Request) {
	p := s.lookup(w, r)
	if p == nil {
		return
	}
	out, err := p.output()
	if err != nil {
		// The files go when the name is started again or the record expires.
		writeError(w, http.StatusNotFound, api.CodeNotFound, "process output is gone: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// streamOutput sends the combined output from its first byte and follows it
// until the process has finished. It reads the file up to the size the
// process reports, so a reader that connects late gets the history and the
// live output with nothing lost and nothing sent twice.
func (s *Server) streamOutput(w http.ResponseWriter, r *http.Request) {
	p := s.lookup(w, r)
	if p == nil {
		return
	}
	f, err := os.Open(p.combinedPath())
	if err != nil {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "process output is gone: "+err.Error())
		return
	}
	defer f.Close()

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// The client waits for the headers before it reads; send them now even if
	// the process has printed nothing yet.
	_ = rc.Flush()

	buf := make([]byte, 32<<10)
	var sent int64
	for {
		size, finished, changed := p.progress()
		for sent < size {
			n, err := f.ReadAt(buf[:min(int64(len(buf)), size-sent)], sent)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				sent += int64(n)
			}
			if err != nil && err != io.EOF {
				return
			}
			if n == 0 {
				break
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
		if finished && sent >= size {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}
