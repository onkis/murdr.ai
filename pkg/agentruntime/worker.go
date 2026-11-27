package agentruntime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
)

var (
	ErrSessionNotRunning = errors.New("agent sandbox is not running")
	ErrFileNotFound      = errors.New("file not found in sandbox")
	ErrIsDirectory       = errors.New("path is a directory")
	ErrNotADirectory     = errors.New("path is not a directory")
	ErrIsSymlink         = errors.New("path is a symlink")
	ErrFileTooLarge      = errors.New("file too large")
)

// MaxDownloadBytes limits the size of files that this package streams from a sandbox.
// The package rejects larger files with ErrFileTooLarge to protect server memory.
const MaxDownloadBytes = 100 << 20 // 100 MiB

// MaxUploadBytes is the maximum size of one file that this package writes to a sandbox.
const MaxUploadBytes = 100 << 20 // 100 MiB

// UploadFile writes `body` to `path` in the agent sandbox.
// This operation moves a browser attachment into the running container for the agent to read.
//
// The function does these steps:
//  1. Reject data larger than MaxUploadBytes before other work.
//  2. Get the agent row to identify its sandbox.
//  3. Return an error if the agent has no running sandbox.
//  4. Get a sandbox client and use FsWriteBinary for the network write.
func UploadFile(ctx context.Context, id uuid.UUID, path string, body []byte) error {
	if int64(len(body)) > MaxUploadBytes {
		return ErrFileTooLarge
	}
	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", id).First(&cfg).Error; err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}

	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	return bx.FsWriteBinary(ctx, cfg.Settings.SandboxName, path, body)
}

// DownloadFile streams one regular file from the running agent sandbox.
// It returns the file body, base name, and size.
// It returns a typed error so the HTTP layer can select a status code.
//
// The function rejects symlinks, directories, and files that are too large.
// Close the returned ReadCloser.
func DownloadFile(ctx context.Context, id uuid.UUID, path string) (io.ReadCloser, string, int64, error) {
	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", id).First(&cfg).Error; err != nil {
		return nil, "", 0, fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return nil, "", 0, ErrSessionNotRunning
	}

	bx, err := sandboxClient()
	if err != nil {
		return nil, "", 0, err
	}

	stat, err := bx.FsStatPath(ctx, cfg.Settings.SandboxName, path)
	if err != nil {
		if errors.Is(err, ErrFileNotFound) {
			return nil, "", 0, ErrFileNotFound
		}
		return nil, "", 0, err
	}

	if stat.IsDir {
		return nil, "", 0, ErrIsDirectory
	}
	if stat.IsSymlink {
		return nil, "", 0, ErrIsSymlink
	}
	if stat.Size > MaxDownloadBytes {
		return nil, "", 0, ErrFileTooLarge
	}

	data, err := bx.FsReadBinary(ctx, cfg.Settings.SandboxName, path)
	if err != nil {
		if errors.Is(err, ErrFileNotFound) {
			return nil, "", 0, ErrFileNotFound
		}
		return nil, "", 0, err
	}
	if int64(len(data)) > MaxDownloadBytes {
		return nil, "", 0, ErrFileTooLarge
	}

	return io.NopCloser(bytes.NewReader(data)), filepath.Base(path), int64(len(data)), nil
}
