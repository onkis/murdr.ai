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
		`"@opencode-ai/plugin"`,                               // This imports the opencode tool helper.
		`const MEMORY_ROOT = "/root/.config/opencode/memory"`, // This is the storage root.
		`const VIRTUAL_ROOT = "/memories"`,                    // This is the virtual path prefix.
		`MEMORY_ROOT + path.sep`,                              // This prevents path traversal.
		"export default tool(",                                // One default export gives the tool the name "memory".
	} {
		if !strings.Contains(memoryToolSource, want) {
			t.Errorf("memory.ts missing %q", want)
		}
	}
	// A named export with the default export registers a second tool (memory_<name>) in opencode.
	// The file must contain only one export.
	if strings.Contains(memoryToolSource, "export const") ||
		strings.Contains(memoryToolSource, "export function") {
		t.Error("memory.ts has named exports; these would register extra opencode tools")
	}
}
