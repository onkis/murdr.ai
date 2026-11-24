package blaxelagent

import (
	"strings"
	"testing"
)

func TestShortSandboxID(t *testing.T) {
	cases := map[string]string{
		"oh-0a2dc628-7a0f-4dc9-a39f-1e46fb5b58be": "0a2dc628",
		"oh-pool-37c708f4":                        "pool-37c",
		"oh-short":                                "short",
		"":                                        "",
	}
	for in, want := range cases {
		if got := shortSandboxID(in); got != want {
			t.Errorf("shortSandboxID(%q): got %q, want %q", in, got, want)
		}
	}
}

func TestOpencodeStagePathIsBesideTarget(t *testing.T) {
	// The swap must be a rename in one filesystem, so that it is atomic and a running
	// opencode process keeps its open inode. A stage path in /tmp can be another mount.
	if opencodeStagePath != opencodeBinPath+".new" {
		t.Errorf("stage path %q is not beside %q", opencodeStagePath, opencodeBinPath)
	}
	// The image and the runner must agree on the binary path.
	if !containsPath(opencodeRunCmd, opencodeBinPath) {
		t.Errorf("opencodeRunCmd %q does not run %q", opencodeRunCmd, opencodeBinPath)
	}
}

func TestOpencodeVerifyCmdChecksTheBinaryAgainstTheDigest(t *testing.T) {
	const digest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	cmd := opencodeVerifyCmd(digest)

	// `sha256sum -c` needs "<digest>  <path>" with two spaces. A wrong separator makes it
	// reject every line, so each sandbox would look stale and receive a needless 133 MB transfer.
	if !strings.Contains(cmd, digest+"  "+opencodeBinPath) {
		t.Errorf("%q does not check %q against %q", cmd, opencodeBinPath, digest)
	}
	// The result must come from the exit code. Reading stdout would break on a Blaxel stream marker.
	if !strings.Contains(cmd, "sha256sum -c --status") {
		t.Errorf("%q does not report through the exit code", cmd)
	}
}

func containsPath(cmd, path string) bool {
	return len(cmd) >= len(path) && cmd[:len(path)] == path
}
