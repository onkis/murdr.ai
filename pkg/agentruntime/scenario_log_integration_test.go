//go:build sandbox_integration

package agentruntime

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The integration run's output has two levels. SANDBOX_INTEGRATION_LOG_LEVEL=info (the
// default) prints only the test's progress lines and an end-of-run summary table. The
// log.Printf output goes to tmp/sandbox-integration/<run>/run.log.
// SANDBOX_INTEGRATION_LOG_LEVEL=debug also prints it to stdout. run.log keeps the full
// timeline at both levels.

var (
	scenarioLogOnce   sync.Once
	scenarioLogFile   *os.File
	scenarioLogPath   string
	scenarioLogWriter io.Writer = os.Stdout
	scenarioLogDebug  bool

	scenarioResultsMu sync.Mutex
	scenarioResults   = map[string]*scenarioResult{}
)

type scenarioResult struct {
	name     string
	outcome  string
	duration time.Duration
}

func init() {
	afterAllTests = printScenarioSummary
}

func initScenarioLog() {
	scenarioLogOnce.Do(func() {
		scenarioLogDebug = strings.EqualFold(strings.TrimSpace(os.Getenv("SANDBOX_INTEGRATION_LOG_LEVEL")), "debug")
		// go test runs in the package directory; the repo-root tmp/ is gitignored.
		dir := filepath.Join("..", "..", "tmp", "sandbox-integration", time.Now().Format("20060102-150405"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "create integration log dir %s: %v; logging to stdout\n", dir, err)
			return
		}
		path := filepath.Join(dir, "run.log")
		f, err := os.Create(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create %s: %v; logging to stdout\n", path, err)
			return
		}
		scenarioLogFile = f
		scenarioLogPath, _ = filepath.Abs(path)
		if scenarioLogDebug {
			scenarioLogWriter = io.MultiWriter(os.Stdout, f)
		} else {
			scenarioLogWriter = f
		}
		log.SetOutput(scenarioLogWriter)
		fmt.Fprintf(os.Stdout, "sandbox integration log: %s\n", scenarioLogPath)
	})
}

// StartScenarioLog sets up the run log on first use and adds t to the end-of-run
// summary. Call it first in a test, so its cleanup runs last and sees the final result.
func StartScenarioLog(t *testing.T) {
	t.Helper()
	initScenarioLog()
	start := time.Now()
	name := t.Name()
	scenarioResultsMu.Lock()
	scenarioResults[name] = &scenarioResult{name: name}
	scenarioResultsMu.Unlock()
	t.Cleanup(func() {
		outcome := "passed"
		switch {
		case t.Skipped():
			outcome = "skipped"
		case t.Failed():
			outcome = "FAILED"
		}
		scenarioResultsMu.Lock()
		defer scenarioResultsMu.Unlock()
		r := scenarioResults[name]
		r.outcome = outcome
		r.duration = time.Since(start).Round(time.Second)
	})
}

func printScenarioSummary() {
	scenarioResultsMu.Lock()
	defer scenarioResultsMu.Unlock()
	if len(scenarioResults) == 0 {
		return
	}
	rows := make([]*scenarioResult, 0, len(scenarioResults))
	for _, r := range scenarioResults {
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	width := len("scenario")
	for _, r := range rows {
		width = max(width, len(r.name))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n===== sandbox integration summary =====\n")
	fmt.Fprintf(&b, "%-*s  %-8s  %8s\n", width, "scenario", "outcome", "duration")
	for _, r := range rows {
		outcome := r.outcome
		if outcome == "" {
			outcome = "unfinished"
		}
		fmt.Fprintf(&b, "%-*s  %-8s  %8s\n", width, r.name, outcome, r.duration)
	}
	if scenarioLogPath != "" {
		fmt.Fprintf(&b, "full log: %s\n", scenarioLogPath)
	}
	os.Stdout.WriteString(b.String())
	if scenarioLogFile != nil {
		scenarioLogFile.WriteString(b.String())
		scenarioLogFile.Close()
	}
}
