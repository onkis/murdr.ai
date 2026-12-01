// Package skillstore keeps the zips of user-uploaded skills on disk, in the
// user-skills directory next to the database ($TIGA_DATA_DIR/user-skills).
package skillstore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"tiga-bot/pkg/database"
)

// dirName is the directory under the data directory that holds the zips.
const dirName = "user-skills"

// ErrNotFound is returned by Get when the server has no zip for the slug.
var ErrNotFound = errors.New("skill file is not stored on this server; upload the skill again")

// Dir returns the directory that holds the zips, without creating it.
func Dir() string {
	return filepath.Join(database.DataDir(), dirName)
}

// zipPath returns the file for slug. The path is built from the slug alone,
// and the slug must be a UUID (the slug of every uploaded skill), so no input
// can name a file outside the directory.
func zipPath(slug string) (string, error) {
	id, err := uuid.Parse(slug)
	if err != nil || id.String() != slug {
		return "", fmt.Errorf("invalid skill slug %q", slug)
	}
	return filepath.Join(Dir(), slug+".zip"), nil
}

// Put stores the zip of the skill slug, replacing an earlier one. It writes a
// temporary file and renames it, so a reader never sees a partial zip.
func Put(slug string, zip []byte) error {
	target, err := zipPath(slug)
	if err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create skill directory %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, slug+".*.tmp") // created with mode 0600
	if err != nil {
		return fmt.Errorf("create temporary skill file: %w", err)
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(zip)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write skill file: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("store skill file: %w", err)
	}
	return nil
}

// Get returns the zip of the skill slug, or ErrNotFound when there is none.
func Get(slug string) ([]byte, error) {
	target, err := zipPath(slug)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("skill %q: %w", slug, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read skill file: %w", err)
	}
	return raw, nil
}
