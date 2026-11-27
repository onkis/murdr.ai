// Package api holds the wire types of sandboxd, the daemon that runs inside
// every agent sandbox. The daemon (pkg/sandboxd) and its client in the server
// both import it, so the two cannot drift apart.
//
// All routes live under /v1. Bodies are JSON unless a route says otherwise.
// File paths are absolute and travel in the "path" query parameter.
//
//	GET    /v1/health
//	POST   /v1/processes                      StartProcessRequest -> Process
//	GET    /v1/processes/{name}               -> Process
//	POST   /v1/processes/{name}/kill          -> Process
//	GET    /v1/processes/{name}/output        -> ProcessOutput
//	GET    /v1/processes/{name}/output/stream -> text/plain, see below
//	GET    /v1/files/stat?path=               -> FileInfo
//	GET    /v1/files/list?path=               -> FileList
//	GET    /v1/files/content?path=            -> the file's bytes
//	PUT    /v1/files/content?path=&mode=0644  the file's bytes -> FileInfo
//	DELETE /v1/files?path=&recursive=true
//
// The output stream is the process's combined stdout and stderr as plain
// bytes: everything written so far, then new output as it arrives. The
// response ends when the process has finished and all of its output was sent.
//
// A failed request has the matching HTTP status and an ErrorResponse body.
package api

import "time"

const (
	// APIVersion is the version of this API. Health reports it.
	APIVersion = 1
	// DaemonName is the name Health reports; a client uses it to tell sandboxd
	// from anything else that listens on the port.
	DaemonName = "sandboxd"
	// ImageLabel is the label an agent image carries when sandboxd is its
	// daemon; the value is the API version. Containers inherit image labels,
	// so the server reads it from a sandbox too.
	ImageLabel = "tiga.sandboxd.api"
	// Port is the port sandboxd listens on inside a sandbox.
	Port = "8080"
)

// Health is the reply of GET /v1/health.
type Health struct {
	Name          string `json:"name"`
	API           int    `json:"api"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
}

// StartProcessRequest starts a process. Command runs under `sh -c`.
type StartProcessRequest struct {
	// Name identifies the process: letters, digits, '.', '_' and '-'. A name
	// whose process has finished can be used again; the old record and its
	// output are then replaced. A name that is still running is a conflict.
	Name    string `json:"name"`
	Command string `json:"command"`
	// Env is added to the daemon's own environment.
	Env map[string]string `json:"env,omitempty"`
	// Workdir is created when it does not exist. Empty means the daemon's own.
	Workdir string `json:"workdir,omitempty"`
	// TimeoutSeconds kills the process after that long. 0 means no limit.
	TimeoutSeconds int64 `json:"timeoutSeconds"`
}

// Process states.
const (
	StatusRunning = "running"
	// StatusExited: the process ended by itself; ExitCode holds its code, or
	// -1 when a signal ended it.
	StatusExited = "exited"
	// StatusKilled: the daemon killed it; KilledBy says why.
	StatusKilled = "killed"
)

// Values of Process.KilledBy.
const (
	KilledByRequest = "request"
	KilledByTimeout = "timeout"
)

// Process is the state of one process.
type Process struct {
	Name       string     `json:"name"`
	PID        int        `json:"pid"`
	Status     string     `json:"status"`
	ExitCode   int        `json:"exitCode"`
	KilledBy   string     `json:"killedBy,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// ProcessOutput is the reply of GET /v1/processes/{name}/output. Each field
// holds at most the last MaxOutputReplyBytes of its stream; Truncated says
// that at least one of them lost its beginning.
type ProcessOutput struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Combined  string `json:"combined"`
	Truncated bool   `json:"truncated,omitempty"`
}

// MaxOutputReplyBytes bounds each field of ProcessOutput. The stream route has
// no such bound.
const MaxOutputReplyBytes = 4 << 20

// File types.
const (
	TypeFile = "file"
	TypeDir  = "dir"
)

// FileInfo describes a file or directory. Symbolic links are followed.
type FileInfo struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	// Mode is the permission bits in octal, for example "0644".
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
}

// FileList is the reply of GET /v1/files/list: the direct children of a directory.
type FileList struct {
	Entries []FileInfo `json:"entries"`
}

// Error codes.
const (
	CodeBadRequest    = "bad_request"
	CodeNotFound      = "not_found"
	CodeConflict      = "conflict"
	CodeNotADirectory = "not_a_directory"
	CodeIsADirectory  = "is_a_directory"
	CodeInternal      = "internal"
)

// Error is the body of a failed request.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse wraps Error on the wire.
type ErrorResponse struct {
	Error Error `json:"error"`
}
