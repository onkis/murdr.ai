package sandboxd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

type daemon struct {
	t   *testing.T
	url string
	srv *Server
}

func newDaemon(t *testing.T) *daemon {
	t.Helper()
	srv, err := New(Options{LogDir: t.TempDir(), Version: "test"})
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

// do sends a request and decodes a JSON reply into out when out is not nil.
func (d *daemon) do(method, path string, body any, out any) int {
	d.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			d.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, d.url+path, rd)
	if err != nil {
		d.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			d.t.Fatalf("%s %s: decode %q: %v", method, path, raw, err)
		}
	}
	return resp.StatusCode
}

func (d *daemon) start(req api.StartProcessRequest) api.Process {
	d.t.Helper()
	var p api.Process
	if code := d.do("POST", "/v1/processes", req, &p); code != http.StatusCreated {
		d.t.Fatalf("start %s: status %d", req.Name, code)
	}
	return p
}

func (d *daemon) wait(name string) api.Process {
	d.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var p api.Process
		if code := d.do("GET", "/v1/processes/"+name, nil, &p); code != http.StatusOK {
			d.t.Fatalf("get %s: status %d", name, code)
		}
		if p.Status != api.StatusRunning {
			return p
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("process %s still running", name)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (d *daemon) output(name string) api.ProcessOutput {
	d.t.Helper()
	var out api.ProcessOutput
	if code := d.do("GET", "/v1/processes/"+name+"/output", nil, &out); code != http.StatusOK {
		d.t.Fatalf("output %s: status %d", name, code)
	}
	return out
}

func errorCode(t *testing.T, d *daemon, method, path string, body any) (int, string) {
	t.Helper()
	var e api.ErrorResponse
	code := d.do(method, path, body, &e)
	return code, e.Error.Code
}

func TestHealth(t *testing.T) {
	d := newDaemon(t)
	var h api.Health
	if code := d.do("GET", "/v1/health", nil, &h); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if h.Name != api.DaemonName || h.API != api.APIVersion || h.Version != "test" {
		t.Fatalf("health = %+v", h)
	}
	if code, c := errorCode(t, d, "GET", "/process", nil); code != http.StatusNotFound || c != api.CodeNotFound {
		t.Fatalf("unknown route: %d %q", code, c)
	}
}

func TestProcessRunsUnderShellWithEnvAndWorkdir(t *testing.T) {
	d := newDaemon(t)
	workdir := filepath.Join(t.TempDir(), "made", "by", "start")
	started := d.start(api.StartProcessRequest{
		Name:    "p1",
		Command: `echo "out:$GREETING"; pwd; echo err >&2; exit 3`,
		Env:     map[string]string{"GREETING": "hello world"},
		Workdir: workdir,
	})
	if started.PID == 0 || started.Status != api.StatusRunning && started.Status != api.StatusExited {
		t.Fatalf("start reply = %+v", started)
	}
	p := d.wait("p1")
	if p.Status != api.StatusExited || p.ExitCode != 3 || p.FinishedAt == nil || p.KilledBy != "" {
		t.Fatalf("final = %+v", p)
	}
	out := d.output("p1")
	resolved, _ := filepath.EvalSymlinks(workdir)
	if out.Stdout != "out:hello world\n"+resolved+"\n" && out.Stdout != "out:hello world\n"+workdir+"\n" {
		t.Fatalf("stdout = %q", out.Stdout)
	}
	if out.Stderr != "err\n" {
		t.Fatalf("stderr = %q", out.Stderr)
	}
	if !strings.Contains(out.Combined, "out:hello world\n") || !strings.Contains(out.Combined, "err\n") {
		t.Fatalf("combined = %q", out.Combined)
	}
}

func TestStartValidation(t *testing.T) {
	d := newDaemon(t)
	for name, req := range map[string]api.StartProcessRequest{
		"bad name":   {Name: "a/b", Command: "true"},
		"no name":    {Command: "true"},
		"no command": {Name: "x"},
		"negative":   {Name: "x", Command: "true", TimeoutSeconds: -1},
	} {
		if code, c := errorCode(t, d, "POST", "/v1/processes", req); code != http.StatusBadRequest || c != api.CodeBadRequest {
			t.Errorf("%s: %d %q", name, code, c)
		}
	}
	if code, c := errorCode(t, d, "POST", "/v1/processes", []byte("{not json")); code != http.StatusBadRequest || c != api.CodeBadRequest {
		t.Errorf("bad JSON: %d %q", code, c)
	}
}

func TestNameReuse(t *testing.T) {
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "job", Command: "echo first; exit 1"})
	if p := d.wait("job"); p.ExitCode != 1 {
		t.Fatalf("first = %+v", p)
	}
	// A finished name starts again with fresh state and output.
	d.start(api.StartProcessRequest{Name: "job", Command: "echo second"})
	if p := d.wait("job"); p.ExitCode != 0 {
		t.Fatalf("second = %+v", p)
	}
	if out := d.output("job"); out.Combined != "second\n" {
		t.Fatalf("output after reuse = %q", out.Combined)
	}
	// A running name is a conflict and is left alone.
	d.start(api.StartProcessRequest{Name: "busy", Command: "sleep 30"})
	if code, c := errorCode(t, d, "POST", "/v1/processes", api.StartProcessRequest{Name: "busy", Command: "true"}); code != http.StatusConflict || c != api.CodeConflict {
		t.Fatalf("start of a running name: %d %q", code, c)
	}
	var p api.Process
	d.do("GET", "/v1/processes/busy", nil, &p)
	if p.Status != api.StatusRunning {
		t.Fatalf("running process was disturbed: %+v", p)
	}
}

func alive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	// In a container without an init reaper (PID 1), a killed grandchild stays
	// in the process table as a zombie ('Z') and kill(pid, 0) still succeeds.
	if runtime.GOOS == "linux" {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return !errors.Is(err, os.ErrNotExist)
		}
		if statDead(stat) {
			return false
		}
	}
	return true
}

func statDead(stat []byte) bool {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return false
	}
	fields := bytes.Fields(stat[end+1:])
	return len(fields) > 0 && (string(fields[0]) == "Z" || string(fields[0]) == "X")
}

func TestStatDead(t *testing.T) {
	for stat, want := range map[string]bool{
		"1234 (sleep) S 1 1234 1234":       false,
		"1234 (sleep) Z 1 1234 1234":       true,
		"1234 (odd) name (x)) Z 1 1234":    true,
		"1234 (sleep) X 1 1234 1234":       true,
		"1234 (sleep)":                     false,
		"":                                 false,
	} {
		if got := statDead([]byte(stat)); got != want {
			t.Errorf("statDead(%q) = %t; want %t", stat, got, want)
		}
	}
}

func TestKillReachesTheWholeGroup(t *testing.T) {
	d := newDaemon(t)
	// The shell starts a child and waits for it; the child prints its PID.
	d.start(api.StartProcessRequest{Name: "tree", Command: `sh -c 'echo $$; exec sleep 300' & wait`})
	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for childPID == 0 {
		if time.Now().After(deadline) {
			t.Fatal("child PID never printed")
		}
		childPID, _ = strconv.Atoi(strings.TrimSpace(d.output("tree").Stdout))
		time.Sleep(20 * time.Millisecond)
	}
	if !alive(childPID) {
		t.Fatalf("child %d is not running", childPID)
	}

	var killed api.Process
	if code := d.do("POST", "/v1/processes/tree/kill", nil, &killed); code != http.StatusOK {
		t.Fatalf("kill status %d", code)
	}
	if killed.Status != api.StatusKilled || killed.KilledBy != api.KilledByRequest || killed.ExitCode != -1 {
		t.Fatalf("kill reply = %+v", killed)
	}
	deadline = time.Now().Add(5 * time.Second)
	for alive(childPID) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d survived the kill", childPID)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Killing a finished process changes nothing; an unknown one is a 404.
	var again api.Process
	if code := d.do("POST", "/v1/processes/tree/kill", nil, &again); code != http.StatusOK || again.Status != api.StatusKilled {
		t.Fatalf("second kill: %d %+v", code, again)
	}
	if code, c := errorCode(t, d, "POST", "/v1/processes/nope/kill", nil); code != http.StatusNotFound || c != api.CodeNotFound {
		t.Fatalf("kill unknown: %d %q", code, c)
	}
	if code, c := errorCode(t, d, "GET", "/v1/processes/nope", nil); code != http.StatusNotFound || c != api.CodeNotFound {
		t.Fatalf("get unknown: %d %q", code, c)
	}
}

func TestKillAfterNormalExitKeepsExited(t *testing.T) {
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "quick", Command: "exit 0"})
	d.wait("quick")
	var p api.Process
	d.do("POST", "/v1/processes/quick/kill", nil, &p)
	if p.Status != api.StatusExited || p.KilledBy != "" {
		t.Fatalf("a late kill rewrote the state: %+v", p)
	}
}

func TestTimeoutKills(t *testing.T) {
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "slow", Command: "echo started; sleep 300", TimeoutSeconds: 1})
	p := d.wait("slow")
	if p.Status != api.StatusKilled || p.KilledBy != api.KilledByTimeout {
		t.Fatalf("final = %+v", p)
	}
	if out := d.output("slow"); out.Stdout != "started\n" {
		t.Fatalf("output before the timeout was lost: %q", out.Stdout)
	}
}

func TestChildLeftBehindDoesNotHoldTheProcessOpen(t *testing.T) {
	d := newDaemon(t)
	// The background sleep inherits the output pipes and outlives the command.
	d.start(api.StartProcessRequest{Name: "bg", Command: "sleep 300 & echo done"})
	begin := time.Now()
	p := d.wait("bg")
	if p.Status != api.StatusExited || p.ExitCode != 0 {
		t.Fatalf("final = %+v", p)
	}
	if took := time.Since(begin); took > drainGrace+3*time.Second {
		t.Fatalf("finish took %s", took)
	}
	if out := d.output("bg"); out.Stdout != "done\n" {
		t.Fatalf("stdout = %q", out.Stdout)
	}
}

func TestLastLineWithoutNewline(t *testing.T) {
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "nonl", Command: `printf 'a\nb'`})
	d.wait("nonl")
	if out := d.output("nonl"); out.Stdout != "a\nb" || out.Combined != "a\nb" {
		t.Fatalf("output = %+v", out)
	}
}

func (d *daemon) openStream(name string) *http.Response {
	d.t.Helper()
	resp, err := http.Get(d.url + "/v1/processes/" + name + "/output/stream")
	if err != nil {
		d.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		d.t.Fatalf("stream status %d", resp.StatusCode)
	}
	d.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestStreamReplaysHistoryThenFollowsAndEnds(t *testing.T) {
	d := newDaemon(t)
	gate := filepath.Join(t.TempDir(), "gate")
	d.start(api.StartProcessRequest{
		Name:    "s",
		Command: fmt.Sprintf(`echo one; echo two >&2; while [ ! -e %q ]; do sleep 0.05; done; echo three`, gate),
	})
	// Connect only after the first lines were written: they must be replayed.
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(d.output("s").Combined, "two\n") || !strings.Contains(d.output("s").Combined, "one\n") {
		if time.Now().After(deadline) {
			t.Fatal("first lines never appeared")
		}
		time.Sleep(20 * time.Millisecond)
	}
	resp := d.openStream("s")
	lines := bufio.NewReader(resp.Body)
	got := map[string]bool{}
	for range 2 {
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("history: %v", err)
		}
		got[line] = true
	}
	if !got["one\n"] || !got["two\n"] {
		t.Fatalf("history = %v", got)
	}
	// The process is still running, so the stream is still open. Let it go on.
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(lines)
	if err != nil {
		t.Fatalf("live part: %v", err)
	}
	if string(rest) != "three\n" {
		t.Fatalf("live part = %q", rest)
	}

	// A finished process replays everything and ends at once.
	d.wait("s")
	all, err := io.ReadAll(d.openStream("s").Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(all), "\n") != 3 || !strings.HasSuffix(string(all), "three\n") {
		t.Fatalf("replay = %q", all)
	}

	if code, c := errorCode(t, d, "GET", "/v1/processes/nope/output/stream", nil); code != http.StatusNotFound || c != api.CodeNotFound {
		t.Fatalf("stream of unknown process: %d %q", code, c)
	}
}

// A line far longer than any pipe or read buffer must arrive whole, even while
// the other stream writes at the same time.
func TestLongLinesStayWholeInCombinedOutput(t *testing.T) {
	d := newDaemon(t)
	const lineLen = 3 << 20
	d.start(api.StartProcessRequest{
		Name: "long",
		Command: fmt.Sprintf(
			`( i=0; while [ $i -lt 200 ]; do echo "e$i" >&2; i=$((i+1)); done ) & `+
				`head -c %d /dev/zero | tr '\0' 'x'; echo; `+
				`head -c %d /dev/zero | tr '\0' 'y'; echo; wait`, lineLen, lineLen),
	})
	body, err := io.ReadAll(d.openStream("long").Body)
	if err != nil {
		t.Fatal(err)
	}
	if p := d.wait("long"); p.ExitCode != 0 {
		t.Fatalf("final = %+v", p)
	}
	var long, short int
	for _, line := range strings.Split(strings.TrimSuffix(string(body), "\n"), "\n") {
		switch {
		case len(line) == lineLen && (strings.Trim(line, "x") == "" || strings.Trim(line, "y") == ""):
			long++
		case strings.HasPrefix(line, "e") && len(line) <= 4:
			short++
		default:
			t.Fatalf("damaged line of %d bytes: %.40q...", len(line), line)
		}
	}
	if long != 2 || short != 200 {
		t.Fatalf("got %d long and %d short lines", long, short)
	}
	// The one-shot reply is bounded.
	out := d.output("long")
	if !out.Truncated || len(out.Combined) != api.MaxOutputReplyBytes {
		t.Fatalf("truncated=%v len=%d", out.Truncated, len(out.Combined))
	}
}

func filesURL(route, path string, extra ...string) string {
	q := url.Values{"path": {path}}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return "/v1/files" + route + "?" + q.Encode()
}

func TestFiles(t *testing.T) {
	d := newDaemon(t)
	root := t.TempDir()
	target := filepath.Join(root, "a", "b", "note #1?.txt")

	// Write creates the parents and reports the file.
	var info api.FileInfo
	if code := d.do("PUT", filesURL("/content", target), []byte("hello"), &info); code != http.StatusOK {
		t.Fatalf("write status %d", code)
	}
	if info.Type != api.TypeFile || info.Size != 5 || info.Mode != "0644" || info.Name != "note #1?.txt" {
		t.Fatalf("write reply = %+v", info)
	}

	// Overwrite with a mode; binary bytes survive unchanged.
	blob := []byte{0x00, 0xff, 0xfe, '\n', 0x80}
	if code := d.do("PUT", filesURL("/content", target, "mode", "0600"), blob, &info); code != http.StatusOK || info.Mode != "0600" {
		t.Fatalf("overwrite: %d %+v", code, info)
	}
	resp, err := http.Get(d.url + filesURL("/content", target))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, blob) {
		t.Fatalf("read: %d %v", resp.StatusCode, got)
	}
	// No temporary file is left next to the target.
	if entries, _ := os.ReadDir(filepath.Dir(target)); len(entries) != 1 {
		t.Fatalf("directory holds %d entries", len(entries))
	}

	// Stat and list.
	if code := d.do("GET", filesURL("/stat", target), nil, &info); code != http.StatusOK || info.Size != int64(len(blob)) || info.Type != api.TypeFile {
		t.Fatalf("stat file: %d %+v", code, info)
	}
	if code := d.do("GET", filesURL("/stat", filepath.Join(root, "a")), nil, &info); code != http.StatusOK || info.Type != api.TypeDir {
		t.Fatalf("stat dir: %d %+v", code, info)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "top.txt"), []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}
	var list api.FileList
	if code := d.do("GET", filesURL("/list", filepath.Join(root, "a")), nil, &list); code != http.StatusOK {
		t.Fatalf("list status %d", code)
	}
	seen := map[string]api.FileInfo{}
	for _, e := range list.Entries {
		seen[e.Name] = e
	}
	if len(seen) != 2 || seen["b"].Type != api.TypeDir || seen["top.txt"].Type != api.TypeFile || seen["top.txt"].Size != 3 {
		t.Fatalf("list = %+v", list.Entries)
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if code := d.do("GET", filesURL("/list", empty), nil, &list); code != http.StatusOK || list.Entries == nil || len(list.Entries) != 0 {
		t.Fatalf("list of an empty directory: %d %+v", code, list.Entries)
	}

	// Errors.
	missing := filepath.Join(root, "missing")
	for name, tc := range map[string]struct {
		method, url string
		status      int
		code        string
	}{
		"stat missing":      {"GET", filesURL("/stat", missing), 404, api.CodeNotFound},
		"read missing":      {"GET", filesURL("/content", missing), 404, api.CodeNotFound},
		"list missing":      {"GET", filesURL("/list", missing), 404, api.CodeNotFound},
		"delete missing":    {"DELETE", filesURL("", missing), 404, api.CodeNotFound},
		"list a file":       {"GET", filesURL("/list", target), 400, api.CodeNotADirectory},
		"read a directory":  {"GET", filesURL("/content", root), 400, api.CodeIsADirectory},
		"write a directory": {"PUT", filesURL("/content", root), 400, api.CodeIsADirectory},
		"relative path":     {"GET", filesURL("/stat", "etc/hosts"), 400, api.CodeBadRequest},
		"no path":           {"GET", "/v1/files/stat", 400, api.CodeBadRequest},
		"bad mode":          {"PUT", filesURL("/content", target, "mode", "rw"), 400, api.CodeBadRequest},
		"delete full dir":   {"DELETE", filesURL("", filepath.Join(root, "a")), 409, api.CodeConflict},
		"delete root":       {"DELETE", filesURL("", "/"), 400, api.CodeBadRequest},
		"file as a parent":  {"PUT", filesURL("/content", filepath.Join(target, "x")), 400, api.CodeNotADirectory},
		"stat under a file": {"GET", filesURL("/stat", filepath.Join(target, "x")), 400, api.CodeNotADirectory},
	} {
		if status, code := errorCode(t, d, tc.method, tc.url, nil); status != tc.status || code != tc.code {
			t.Errorf("%s: got %d %q, want %d %q", name, status, code, tc.status, tc.code)
		}
	}

	// Delete: a file, then a directory with its content.
	if code := d.do("DELETE", filesURL("", target), nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete file status %d", code)
	}
	if code := d.do("DELETE", filesURL("", filepath.Join(root, "a"), "recursive", "true"), nil, nil); code != http.StatusNoContent {
		t.Fatalf("recursive delete status %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatalf("directory still exists: %v", err)
	}
}

func TestLargeUpload(t *testing.T) {
	d := newDaemon(t)
	target := filepath.Join(t.TempDir(), "big.bin")
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MiB
	var info api.FileInfo
	if code := d.do("PUT", filesURL("/content", target), data, &info); code != http.StatusOK || info.Size != int64(len(data)) {
		t.Fatalf("upload: %d %+v", code, info)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("stored file differs (err %v, %d bytes)", err, len(got))
	}
}

func TestSweepRemovesOldFinishedProcesses(t *testing.T) {
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "old", Command: "echo x"})
	d.start(api.StartProcessRequest{Name: "live", Command: "sleep 300"})
	d.wait("old")
	p, _ := d.srv.procs.get("old")
	dir := p.dir

	d.srv.procs.sweep(time.Now().Add(finishedRetention - time.Minute))
	if _, err := d.srv.procs.get("old"); err != nil {
		t.Fatal("removed before its retention ended")
	}
	d.srv.procs.sweep(time.Now().Add(finishedRetention + time.Minute))
	if _, err := d.srv.procs.get("old"); err == nil {
		t.Fatal("finished process was kept past its retention")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("output directory still exists: %v", err)
	}
	if _, err := d.srv.procs.get("live"); err != nil {
		t.Fatal("a running process was swept")
	}
}

func TestNewEmptiesLogDir(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "old-run")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	srv, err := New(Options{LogDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale output survived: %v", err)
	}
}
