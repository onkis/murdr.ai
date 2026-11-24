package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The CLI must stay free of the server's database stack. This runs `go list`
// over the binary's full dependency graph and fails on any leak.
func TestCLI_DependencyGraphHasNoDatabase(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	forbidden := []string{
		"tiga-bot/pkg/database",
		"tiga-bot/pkg/model",
		"tiga-bot/pkg/ai",
		"tiga-bot/pkg/util",
		"gorm.io/gorm",
		"github.com/redis/go-redis",
	}
	deps := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, dep := range deps {
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, f+"/") {
				t.Errorf("cli depends on %s", dep)
			}
		}
	}
	// Guard against this test going vacuous: the binary must actually wire
	// the proxy core and the static backend.
	for _, want := range []string{"tiga-bot/pkg/llmproxy", "tiga-bot/pkg/llmproxy/staticbackend"} {
		found := false
		for _, dep := range deps {
			if dep == want {
				found = true
			}
		}
		if !found {
			t.Errorf("cli does not depend on %s", want)
		}
	}
}
