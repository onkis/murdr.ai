package handlers

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareSkillArchivePackagesPlainFiles(t *testing.T) {
	content := []byte("---\nname: ignored name\ndescription: ignored description\n---\nDo the work.\n")

	for _, tt := range []struct {
		filename string
		name     string
	}{
		{filename: "research.md", name: "research"},
		{filename: "RESEARCH.TXT", name: "RESEARCH"},
	} {
		t.Run(tt.filename, func(t *testing.T) {
			archive, name, description, err := prepareSkillArchive(tt.filename, content)
			require.NoError(t, err)
			assert.Equal(t, tt.name, name)
			assert.Empty(t, description)

			zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
			require.NoError(t, err)
			require.Len(t, zr.File, 1)
			assert.Equal(t, "SKILL.md", zr.File[0].Name)
			rc, err := zr.File[0].Open()
			require.NoError(t, err)
			got, err := io.ReadAll(rc)
			require.NoError(t, err)
			require.NoError(t, rc.Close())
			assert.Equal(t, content, got)
		})
	}
}

func TestPrepareSkillArchivePassesThroughZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("example/SKILL.md")
	require.NoError(t, err)
	_, err = entry.Write([]byte("---\nname: From metadata\ndescription: Zip description\n---\n"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	for _, filename := range []string{"plugin.zip", "plugin.SKILL"} {
		t.Run(filename, func(t *testing.T) {
			archive, name, description, err := prepareSkillArchive(filename, buf.Bytes())
			require.NoError(t, err)
			assert.Equal(t, buf.Bytes(), archive)
			assert.Equal(t, "From metadata", name)
			assert.Equal(t, "Zip description", description)
		})
	}
}

func TestPrepareSkillArchiveRejectsInvalidPlainFiles(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		content  []byte
		message  string
	}{
		{name: "empty", filename: "empty.md", content: []byte(" \n\t"), message: "skill file is empty"},
		{name: "invalid UTF-8", filename: "invalid.txt", content: []byte{0xff}, message: "valid UTF-8"},
		{name: "unsupported extension", filename: "skill.pdf", content: []byte("instructions"), message: "unsupported skill file type"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, err := prepareSkillArchive(tt.filename, tt.content)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.message)
		})
	}
}
