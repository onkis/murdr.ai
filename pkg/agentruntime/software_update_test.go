package agentruntime

import (
	"os"
	"strings"
	"testing"
)

func TestSoftwareUpdateCmd(t *testing.T) {
	cmd := softwareUpdateCmd()
	for _, want := range []string{
		"set -e",
		"DPkg::Lock::Timeout=120",
		"--force-confold",
		"upgrade -y",
		"pip install -U",
		"uv self update || true",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("softwareUpdateCmd() does not contain %q", want)
		}
	}
	for _, pkg := range softwarePipPackages {
		if !strings.Contains(cmd, " "+pkg) {
			t.Errorf("softwareUpdateCmd() does not upgrade %q", pkg)
		}
	}
}

// TestSoftwareUpdateCmdKeepsTheOpencodePlugin guards the pinned @opencode-ai/plugin.
// A version that does not agree with the opencode binary broke each new sandbox on 2026-08-07.
func TestSoftwareUpdateCmdKeepsTheOpencodePlugin(t *testing.T) {
	cmd := softwareUpdateCmd()
	for _, bad := range []string{".config/opencode", "@opencode-ai/plugin", opencodeBinPath} {
		if strings.Contains(cmd, bad) {
			t.Errorf("softwareUpdateCmd() touches %q", bad)
		}
	}
}

// TestSoftwarePipPackagesAgreeWithTheDockerfile catches a package that the image adds or removes
// without a change to softwarePipPackages.
func TestSoftwarePipPackagesAgreeWithTheDockerfile(t *testing.T) {
	raw, err := os.ReadFile("../../infra/agent-base.Dockerfile")
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	// Collect the words of the `pip install` step: from "pip install" to the end of its continued lines.
	text := string(raw)
	start := strings.Index(text, "&& pip install")
	if start < 0 {
		t.Fatal("Dockerfile has no pip install step")
	}
	var words []string
	for _, line := range strings.Split(text[start+len("&& pip install"):], "\n") {
		trimmed := strings.TrimSpace(line)
		cont := strings.HasSuffix(trimmed, "\\")
		words = append(words, strings.Fields(strings.TrimSuffix(trimmed, "\\"))...)
		if !cont {
			break
		}
	}

	want := map[string]bool{}
	for _, w := range words {
		want[w] = true
	}
	have := map[string]bool{}
	for _, p := range softwarePipPackages {
		have[p] = true
		if !want[p] {
			t.Errorf("softwarePipPackages has %q, but the Dockerfile does not install it", p)
		}
	}
	for w := range want {
		if !have[w] {
			t.Errorf("the Dockerfile installs %q, but softwarePipPackages does not have it", w)
		}
	}
}
