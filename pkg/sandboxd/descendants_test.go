package sandboxd

import (
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/sandboxd/api"
)

func TestStatParent(t *testing.T) {
	for stat, want := range map[string]int{
		"1234 (sleep) S 1200 1234 1234 0 -1 4194304": 1200,
		"77 (tmux: server) S 1 77 77 0 -1":           1,
		"9 (odd) name (x)) R 42 9 9 0":               42,
		"5 (a) Z 0 5 5":                              0,
	} {
		got, ok := statParent([]byte(stat))
		if !ok || got != want {
			t.Errorf("statParent(%q) = %d, %t; want %d", stat, got, ok, want)
		}
	}
	for _, stat := range []string{"", "1234 sleep S 1200", "1234 (sleep)", "1234 (sleep) S", "1234 (sleep) S x"} {
		if _, ok := statParent([]byte(stat)); ok {
			t.Errorf("statParent(%q) accepted a malformed line", stat)
		}
	}
}

// A program can start a child in a session of its own, which a kill of the
// process group does not reach. The pi agent runs every shell command this way.
func TestKillReachesAChildInItsOwnSession(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("needs setsid")
	}
	d := newDaemon(t)
	d.start(api.StartProcessRequest{Name: "stray", Command: `setsid sh -c 'echo $$; exec sleep 300' & wait`})
	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for childPID == 0 {
		if time.Now().After(deadline) {
			t.Fatal("child PID never printed")
		}
		childPID, _ = strconv.Atoi(strings.TrimSpace(d.output("stray").Stdout))
		time.Sleep(20 * time.Millisecond)
	}
	// The child must really be outside the group, or the test proves nothing.
	var started api.Process
	d.do("GET", "/v1/processes/stray", nil, &started)
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(childPID) + "/stat")
	if err != nil {
		t.Fatalf("read child stat: %v", err)
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if pgid, _ := strconv.Atoi(fields[2]); pgid == started.PID {
		t.Fatalf("child %d is still in the command's group %d", childPID, pgid)
	}

	var killed api.Process
	if code := d.do("POST", "/v1/processes/stray/kill", nil, &killed); code != http.StatusOK {
		t.Fatalf("kill status %d", code)
	}
	deadline = time.Now().Add(5 * time.Second)
	for alive(childPID) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d in its own session survived the kill", childPID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
