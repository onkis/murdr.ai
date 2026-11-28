package agentruntime

import (
	"strings"
	"testing"
)

// TestMemoryToolSourceEmbed checks that each sandbox receives the unchanged memory tool.
// The test protects required asset content from edits that break deployment.
func TestMemoryToolSourceEmbed(t *testing.T) {
	if strings.TrimSpace(memoryToolSource) == "" {
		t.Fatal("memoryToolSource is empty; go:embed of assets/memory.ts failed")
	}
	for _, want := range []string{
		`"@earendil-works/pi-coding-agent"`,                   // This imports pi's extension API.
		`const MEMORY_ROOT = "/root/.config/opencode/memory"`, // This is the storage root.
		`const VIRTUAL_ROOT = "/memories"`,                    // This is the virtual path prefix.
		`MEMORY_ROOT + path.sep`,                              // This prevents path traversal.
		`name: "memory"`,                                      // The tool name the instructions refer to.
	} {
		if !strings.Contains(memoryToolSource, want) {
			t.Errorf("memory.ts missing %q", want)
		}
	}
	// The file must register one tool only.
	if strings.Count(memoryToolSource, "pi.registerTool(") != 1 {
		t.Error("memory.ts must register exactly one tool")
	}
}
