package agentruntime

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestValidateMemoryData fixes the size limit to the list-sync scan limit.
// The sync accepts exactly 1 MiB. One additional byte disables the row permanently.
func TestValidateMemoryData(t *testing.T) {
	assert.NoError(t, ValidateMemoryData(""))
	assert.NoError(t, ValidateMemoryData(strings.Repeat("x", 1<<20)))
	assert.Error(t, ValidateMemoryData(strings.Repeat("x", 1<<20+1)))
}

// TestValidateMemoryName fixes the memory name rules.
// The memory name must be a safe relative path that the sandbox memory tool lists.
// Otherwise, the list-sync disables the row permanently.
func TestValidateMemoryName(t *testing.T) {
	valid := []string{
		"notes.md",
		"outreach/messages.md",
		"a/b/c.md",
	}
	for _, name := range valid {
		assert.NoError(t, ValidateMemoryName(name), "expected %q to be valid", name)
	}

	invalid := []string{
		"",
		"   ",
		"/abs.md",
		"../x.md",
		"..",
		"a/../../x.md",
		"a/../x.md",
		"a//b.md",
		"a/./b.md",
		"./a.md",
		".hidden/x.md",
		"a/.hidden.md",
		"node_modules/x.md",
		"a/node_modules/b.md",
		"notes.txt",
		"notes",
		"dir/",
		"a\\b.md",
		"a\x00b.md",
		"a\nb.md",
		strings.Repeat("x", 600) + ".md",
	}
	for _, name := range invalid {
		assert.Error(t, ValidateMemoryName(name), "expected %q to be rejected", name)
	}
}
