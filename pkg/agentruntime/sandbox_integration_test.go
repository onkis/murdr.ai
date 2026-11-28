//go:build sandbox_integration

package agentruntime

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	dockerclient "github.com/docker/docker/client"
)

// integrationClient returns the sandbox client for an integration test, or
// skips the test while sandboxes are off. `make test-sandbox-integration` sets
// SANDBOX_RUNTIME and, on macOS, points DOCKER_HOST at the Lima VM.
func integrationClient(t *testing.T) (*SandboxClient, string) {
	t.Helper()
	if os.Getenv(sandboxRuntimeEnvVar) == "" {
		t.Skip("SANDBOX_RUNTIME not set; skipping sandbox integration test (run `make test-sandbox-integration`)")
	}
	client, err := sandboxClient()
	if err != nil {
		t.Fatalf("sandboxClient: %v", err)
	}
	if err := CheckSandboxEngine(context.Background()); err != nil {
		t.Fatalf("sandbox engine: %v", err)
	}
	image := DefaultSandboxImage()
	if image == "" {
		t.Fatal(errNoAgentImage)
	}
	return client, image
}

// newIntegrationSandbox creates a sandbox for the test and deletes it afterwards.
func newIntegrationSandbox(t *testing.T, ctx context.Context, client *SandboxClient, image, name string) {
	t.Helper()
	// This request deletes a sandbox left by a previous failed run.
	_ = client.DeleteSandbox(ctx, name)
	if err := client.CreateSandbox(ctx, name, image, 2048); err != nil {
		t.Fatalf("CreateSandbox %s: %v", name, err)
	}
	t.Cleanup(func() { _ = client.DeleteSandbox(context.Background(), name) })
}

// runInSandbox runs a shell command to completion and returns its exit code and output.
func runInSandbox(t *testing.T, ctx context.Context, client *SandboxClient, sandbox, script string) (int, string) {
	t.Helper()
	proc := "itest-" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := client.ExecProcess(ctx, sandbox, proc, script, nil, 2*time.Minute, ""); err != nil {
		t.Fatalf("ExecProcess %q: %v", script, err)
	}
	status, err := client.WaitProcess(ctx, sandbox, proc, 2*time.Minute)
	if err != nil {
		t.Fatalf("WaitProcess %q: %v", script, err)
	}
	stdout, stderr, err := client.GetProcessLogs(ctx, sandbox, proc)
	if err != nil {
		t.Fatalf("GetProcessLogs %q: %v", script, err)
	}
	return status.ExitCode, stdout + stderr
}

// TestSandboxIntegration_Roundtrip is an end-to-end smoke test of one real sandbox.
// The `sandbox_integration` build tag and SANDBOX_RUNTIME control it.
//
// Run this command:
//
//	make test-sandbox-integration
func TestSandboxIntegration_Roundtrip(t *testing.T) {
	StartScenarioLog(t)
	client, image := integrationClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	const sandboxName = "oh-itest-roundtrip"
	newIntegrationSandbox(t, ctx, client, image, sandboxName)

	if err := client.GetSandbox(ctx, sandboxName); err != nil {
		t.Fatalf("GetSandbox right after create: %v", err)
	}

	// These operations write, read, inspect, and delete a file.
	const filePath = "/tmp/itest.txt"
	const fileBody = "hello from the sandbox integration test"
	if err := client.FsWrite(ctx, sandboxName, filePath, []byte(fileBody)); err != nil {
		t.Fatalf("FsWrite: %v", err)
	}
	got, err := client.FsRead(ctx, sandboxName, filePath)
	if err != nil {
		t.Fatalf("FsRead: %v", err)
	}
	if string(got) != fileBody {
		t.Fatalf("FsRead body: got %q, want %q", got, fileBody)
	}
	stat, err := client.FsStatPath(ctx, sandboxName, filePath)
	if err != nil {
		t.Fatalf("FsStatPath: %v", err)
	}
	if stat.IsDir || stat.IsSymlink || stat.Size != int64(len(fileBody)) {
		t.Fatalf("FsStatPath: got %+v, want size=%d isFile", stat, len(fileBody))
	}
	if err := client.FsDelete(ctx, sandboxName, filePath); err != nil {
		t.Fatalf("FsDelete: %v", err)
	}

	// These operations start, wait for, and inspect a process.
	const procName = "itest-echo"
	if err := client.ExecProcess(ctx, sandboxName, procName, "bash -lc 'echo hello > /tmp/proc-out'", nil, time.Minute, ""); err != nil {
		t.Fatalf("ExecProcess: %v", err)
	}
	status, err := client.WaitProcess(ctx, sandboxName, procName, 60*time.Second)
	if err != nil {
		t.Fatalf("WaitProcess: %v", err)
	}
	if !status.Done {
		t.Fatalf("WaitProcess: status not done: %+v", status)
	}
	if status.ExitCode != 0 {
		t.Fatalf("WaitProcess: exit %d, want 0", status.ExitCode)
	}
	procOut, err := client.FsRead(ctx, sandboxName, "/tmp/proc-out")
	if err != nil {
		t.Fatalf("read proc-out: %v", err)
	}
	if string(procOut) != "hello\n" {
		t.Fatalf("proc-out body: got %q, want %q", procOut, "hello\n")
	}

	// FsReadBinary completes a round trip with non-UTF-8 bytes.
	// This test checks the file download fix. FsRead corrupts these bytes during UTF-8 string conversion, but FsReadBinary keeps them unchanged.
	// FsWrite uses the same text path. Therefore, a shell pipe writes a base64-encoded payload without shell escape risks.
	const binPath = "/tmp/itest-binary"
	wantBytes := []byte{0x00, 0x01, 0xFF, 0xFE, 0xC3, 0x28, 0xED, 0xA0, 0x80, 0x7F}
	b64 := base64.StdEncoding.EncodeToString(wantBytes)
	binCmd := fmt.Sprintf(`bash -lc 'echo %s | base64 -d > %s'`, b64, binPath)
	if err := client.ExecProcess(ctx, sandboxName, "itest-binwrite", binCmd, nil, time.Minute, ""); err != nil {
		t.Fatalf("ExecProcess binwrite: %v", err)
	}
	binStatus, err := client.WaitProcess(ctx, sandboxName, "itest-binwrite", 60*time.Second)
	if err != nil || !binStatus.Done || binStatus.ExitCode != 0 {
		t.Fatalf("WaitProcess binwrite: status=%+v err=%v", binStatus, err)
	}
	gotBytes, err := client.FsReadBinary(ctx, sandboxName, binPath)
	if err != nil {
		t.Fatalf("FsReadBinary: %v", err)
	}
	if !bytes.Equal(gotBytes, wantBytes) {
		t.Fatalf("FsReadBinary bytes: got %x, want %x", gotBytes, wantBytes)
	}

	// These operations check WorkingDir behavior.
	// workdir="" must keep the default container cwd. workdir=sandboxWorkDir must put the process in /home/workspace.
	// infra/agent-base.Dockerfile creates /home/workspace.
	if err := client.ExecProcess(ctx, sandboxName, "itest-pwd-default",
		"bash -lc 'pwd > /tmp/pwd-default'", nil, time.Minute, ""); err != nil {
		t.Fatalf("ExecProcess pwd-default: %v", err)
	}
	if _, err := client.WaitProcess(ctx, sandboxName, "itest-pwd-default", 30*time.Second); err != nil {
		t.Fatalf("WaitProcess pwd-default: %v", err)
	}
	defaultCwd, err := client.FsRead(ctx, sandboxName, "/tmp/pwd-default")
	if err != nil {
		t.Fatalf("read pwd-default: %v", err)
	}
	if strings.TrimSpace(string(defaultCwd)) == sandboxWorkDir {
		t.Fatalf("default cwd unexpectedly %s; workdir=%q should not constrain", sandboxWorkDir, "")
	}

	if err := client.ExecProcess(ctx, sandboxName, "itest-pwd-ws",
		"bash -lc 'pwd > /tmp/pwd-ws'", nil, time.Minute, sandboxWorkDir); err != nil {
		t.Fatalf("ExecProcess pwd-ws: %v", err)
	}
	if _, err := client.WaitProcess(ctx, sandboxName, "itest-pwd-ws", 30*time.Second); err != nil {
		t.Fatalf("WaitProcess pwd-ws: %v", err)
	}
	wsCwd, err := client.FsRead(ctx, sandboxName, "/tmp/pwd-ws")
	if err != nil {
		t.Fatalf("read pwd-ws: %v", err)
	}
	if got := strings.TrimSpace(string(wsCwd)); got != sandboxWorkDir {
		t.Fatalf("workspace cwd: got %q, want %q", got, sandboxWorkDir)
	}

	// The live log stream delivers a process's lines, with the transport prefix removed.
	var mu sync.Mutex
	var lines []string
	if err := client.ExecProcess(ctx, sandboxName, "itest-stream",
		"bash -lc 'for i in 1 2 3; do echo line-$i; sleep 0.3; done'", nil, time.Minute, ""); err != nil {
		t.Fatalf("ExecProcess stream: %v", err)
	}
	ctrl, err := client.streamProcessLogs(ctx, sandboxName, "itest-stream", logStreamOptions{
		OnLog: func(l string) { mu.Lock(); lines = append(lines, strings.TrimSpace(l)); mu.Unlock() },
	})
	if err != nil {
		t.Fatalf("streamProcessLogs: %v", err)
	}
	ctrl.Wait()
	mu.Lock()
	gotLines := strings.Join(lines, ",")
	mu.Unlock()
	if !strings.Contains(gotLines, "line-1") || !strings.Contains(gotLines, "line-3") {
		t.Fatalf("stream lines: got %q, want line-1..line-3", gotLines)
	}

	// A missing process and a missing sandbox map to their sentinel errors.
	if _, err := client.GetProcess(ctx, sandboxName, "itest-no-such-process"); !errors.Is(err, ErrProcessNotFound) {
		t.Fatalf("GetProcess of a missing process: got %v, want ErrProcessNotFound", err)
	}
	if _, err := client.FsRead(ctx, "oh-itest-no-such-sandbox", "/tmp/x"); !errors.Is(err, ErrSandboxNotFound) {
		t.Fatalf("FsRead in a missing sandbox: got %v, want ErrSandboxNotFound", err)
	}

	// t.Cleanup performs the remaining cleanup.
}

// TestSandboxIntegration_RuntimeNetworkAndRestart checks the properties the
// move to local sandboxes depends on: the configured runtime is really in use,
// DNS and outbound HTTPS work inside the sandbox, files survive a restart, and
// one sandbox cannot reach another.
func TestSandboxIntegration_RuntimeNetworkAndRestart(t *testing.T) {
	StartScenarioLog(t)
	client, image := integrationClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	const a, b = "oh-itest-iso-a", "oh-itest-iso-b"
	newIntegrationSandbox(t, ctx, client, image, a)
	newIntegrationSandbox(t, ctx, client, image, b)

	// The runtime: gVisor reports its own kernel version string.
	_, kernel := runInSandbox(t, ctx, client, a, "uname -r")
	if client.cfg.Runtime == "runsc" && !strings.Contains(kernel, "gvisor") {
		t.Fatalf("SANDBOX_RUNTIME=runsc but the sandbox kernel is %q, not gVisor", strings.TrimSpace(kernel))
	}
	t.Logf("sandbox kernel: %s", strings.TrimSpace(kernel))

	// Name lookup and outbound HTTPS. Docker's own resolver fails under gVisor;
	// the image entrypoint writes SANDBOX_DNS into resolv.conf instead.
	if code, out := runInSandbox(t, ctx, client, a, "curl -sS -o /dev/null -m 20 -w '%{http_code}' https://example.com/"); code != 0 || !strings.Contains(out, "200") {
		t.Fatalf("outbound HTTPS by name from the sandbox failed: exit=%d output=%q", code, out)
	}

	// pi runs every agent; the image must carry the version this server
	// expects, on PATH, because the run command calls it by name.
	if code, out := runInSandbox(t, ctx, client, a, "pi --version"); code != 0 || !strings.Contains(out, PiVersion) {
		t.Fatalf("pi --version in the sandbox: exit=%d output=%q, want version %s", code, out, PiVersion)
	}

	// The browser: headless Chromium must start under gVisor and load a page
	// with the image's global Playwright CLI config, from any directory.
	browse := "cd /tmp && playwright-cli open https://example.com && playwright-cli close"
	if code, out := runInSandbox(t, ctx, client, a, browse); code != 0 || !strings.Contains(out, "Page URL: https://example.com") {
		t.Fatalf("playwright-cli could not open a page in the sandbox: exit=%d output=%q", code, out)
	}

	// A stop must reach a child that left the command's process group, as each
	// shell command of pi does; sandboxd finds it through the process tree.
	if err := client.ExecProcess(ctx, a, "itest-stray", "setsid sleep 4321 & wait", nil, 0, ""); err != nil {
		t.Fatalf("start stray process: %v", err)
	}
	// The bracket keeps pgrep from matching the shell that runs this check,
	// whose own command line holds the pattern.
	if code, out := runInSandbox(t, ctx, client, a, "sleep 1; pgrep -f '[s]leep 4321'"); code != 0 {
		t.Fatalf("the stray child is not running before the kill: output=%q", out)
	}
	if err := client.KillProcess(ctx, a, "itest-stray"); err != nil {
		t.Fatalf("kill stray process: %v", err)
	}
	if code, out := runInSandbox(t, ctx, client, a, "sleep 1; pgrep -f '[s]leep 4321'"); code == 0 {
		t.Fatalf("a child in its own session survived the kill: pids=%q", strings.TrimSpace(out))
	}

	// Isolation: A must not reach B's sandboxd, which has no authentication.
	eng, ok := client.eng.(*dockerclient.Client)
	if !ok {
		t.Fatalf("engine client is %T, want the real Docker client", client.eng)
	}
	inB, err := eng.ContainerInspect(ctx, b)
	if err != nil {
		t.Fatalf("inspect %s: %v", b, err)
	}
	netB := inB.NetworkSettings.Networks[sandboxNetworkName(b)]
	if netB == nil || netB.IPAddress == "" {
		t.Fatalf("sandbox %s has no address on its network", b)
	}
	targets := []string{"http://" + netB.IPAddress + ":8080/v1/health", "http://" + b + ":8080/v1/health"}
	for _, bind := range inB.NetworkSettings.Ports["8080/tcp"] {
		// B's published port, tried through A's own gateway (the engine host).
		inA, err := eng.ContainerInspect(ctx, a)
		if err != nil {
			t.Fatalf("inspect %s: %v", a, err)
		}
		if netA := inA.NetworkSettings.Networks[sandboxNetworkName(a)]; netA != nil && netA.Gateway != "" {
			targets = append(targets, "http://"+netA.Gateway+":"+bind.HostPort+"/v1/health")
		}
	}
	for _, target := range targets {
		_, out := runInSandbox(t, ctx, client, a, "curl -s -o /dev/null -m 4 -w '%{http_code}' "+target+" || true")
		if strings.Contains(out, "200") {
			t.Fatalf("sandbox %s reached sandbox %s at %s; sandboxes must be isolated", a, b, target)
		}
	}
	// The control: A can reach its own sandboxd, so the probe itself works.
	// The health route answers 200 without any process or file, which is what
	// makes a "200" from another sandbox proof of a leak.
	if _, out := runInSandbox(t, ctx, client, a, "curl -s -o /dev/null -m 4 -w '%{http_code}' http://127.0.0.1:8080/v1/health"); !strings.Contains(out, "200") {
		t.Fatalf("control probe failed: sandbox cannot reach its own sandboxd (%q)", out)
	}

	// Files outside any volume survive a stop and start. Under gVisor this
	// needs the runtime registered with --overlay2=none (infra/gvisor/install.sh).
	for _, p := range []string{"/home/workspace/itest-keep.txt", "/root/itest-keep.txt", "/etc/itest-keep.txt"} {
		if err := client.FsWrite(ctx, a, p, []byte("keep")); err != nil {
			t.Fatalf("FsWrite %s: %v", p, err)
		}
	}
	timeout := 5
	if err := eng.ContainerRestart(ctx, a, container.StopOptions{Timeout: &timeout}); err != nil {
		t.Fatalf("restart %s: %v", a, err)
	}
	if err := sandboxReady(ctx, client, a); err != nil {
		t.Fatalf("sandbox %s did not come back after a restart: %v", a, err)
	}
	for _, p := range []string{"/home/workspace/itest-keep.txt", "/root/itest-keep.txt", "/etc/itest-keep.txt"} {
		got, err := client.FsRead(ctx, a, p)
		if err != nil || string(got) != "keep" {
			t.Fatalf("after restart %s: got %q err=%v, want the file kept", p, got, err)
		}
	}
	// DNS must still work: Docker rewrites resolv.conf on every start.
	if code, out := runInSandbox(t, ctx, client, a, "curl -sS -o /dev/null -m 20 -w '%{http_code}' https://example.com/"); code != 0 || !strings.Contains(out, "200") {
		t.Fatalf("outbound HTTPS after a restart failed: exit=%d output=%q", code, out)
	}
}

// TestSandboxIntegration_Terminal checks the interactive terminal under the
// real runtime: a shell on a pseudo-terminal, its size, its scrollback after a
// second attach, and its end.
func TestSandboxIntegration_Terminal(t *testing.T) {
	StartScenarioLog(t)
	client, image := integrationClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	const sandboxName = "oh-itest-terminal"
	newIntegrationSandbox(t, ctx, client, image, sandboxName)

	first, err := client.OpenTerminal(ctx, sandboxName, 100, 30)
	if err != nil {
		t.Fatalf("OpenTerminal: %v", err)
	}
	out := readTerminal(t, first)
	if _, err := first.Write([]byte("tty; stty size; echo term=$TERM; echo dir=$PWD\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	out.until("/dev/pts/")
	out.until("30 100")
	out.until("term=xterm-256color")
	out.until("dir=" + sandboxWorkDir)

	if err := first.Resize(ctx, 132, 43); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	_, _ = first.Write([]byte("stty size\n"))
	out.until("43 132")

	_, _ = first.Write([]byte("echo marker-$((40+2))\n"))
	out.until("marker-42")
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	second, err := client.OpenTerminal(ctx, sandboxName, 100, 30)
	if err != nil {
		t.Fatalf("OpenTerminal again: %v", err)
	}
	defer second.Close()
	if second.ReplayBytes() <= 0 {
		t.Fatalf("no scrollback after the second attach")
	}
	out = readTerminal(t, second)
	if replay := out.first(second.ReplayBytes()); !bytes.Contains(replay, []byte("marker-42")) {
		t.Fatalf("scrollback lacks the marker: %q", replay)
	}
	out.seen = out.seen[second.ReplayBytes():]

	// Ctrl-C reaches the foreground job, which needs job control.
	// Bash drops the rest of an interrupted line, so ask for the status after.
	_, _ = second.Write([]byte("sleep 600\n"))
	time.Sleep(time.Second)
	_, _ = second.Write([]byte("\x03"))
	_, _ = second.Write([]byte("echo status=$?\n"))
	out.until("status=130")

	_, _ = second.Write([]byte("exit\n"))
	out.eof()
	alive, _, err := second.Status(ctx)
	if err != nil || alive {
		t.Fatalf("after exit: alive=%v err=%v", alive, err)
	}
}
