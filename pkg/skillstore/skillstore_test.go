package skillstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPutThenGet(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("TIGA_DATA_DIR", dataDir)
	slug := uuid.NewString()

	require.NoError(t, Put(slug, []byte("first")))
	got, err := Get(slug)
	require.NoError(t, err)
	assert.Equal(t, []byte("first"), got)

	// The zip is the only file, at user-skills/<slug>.zip, readable by the owner only.
	entries, err := os.ReadDir(filepath.Join(dataDir, "user-skills"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, slug+".zip", entries[0].Name())
	info, err := entries[0].Info()
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	require.NoError(t, Put(slug, []byte("second")))
	got, err = Get(slug)
	require.NoError(t, err)
	assert.Equal(t, []byte("second"), got)
}

func TestGetMissingIsErrNotFound(t *testing.T) {
	t.Setenv("TIGA_DATA_DIR", t.TempDir())

	_, err := Get(uuid.NewString())

	require.ErrorIs(t, err, ErrNotFound)
	assert.Contains(t, err.Error(), "upload the skill again")
}

func TestRejectsSlugsThatAreNotUUIDs(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("TIGA_DATA_DIR", dataDir)
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "secret.zip"), []byte("secret"), 0o600))

	valid := uuid.NewString()
	for _, slug := range []string{
		"", "skill", "../secret", "a/b", "/etc/passwd", "..",
		valid + "/../../secret",
		"{" + valid + "}", // uuid.Parse accepts this form; the store must not
	} {
		_, getErr := Get(slug)
		assert.ErrorContains(t, getErr, "invalid skill slug", "Get(%q)", slug)
		assert.ErrorContains(t, Put(slug, []byte("x")), "invalid skill slug", "Put(%q)", slug)
	}
	_, err := os.Stat(filepath.Join(dataDir, "user-skills"))
	assert.True(t, os.IsNotExist(err), "nothing is written for a rejected slug")
}
