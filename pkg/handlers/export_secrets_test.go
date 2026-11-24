package handlers

import (
	"context"

	"tiga-bot/pkg/model"
)

// SetSyncSecretsFileForTest replaces the sandbox .env write of the secrets
// endpoints. It returns a restore func.
func SetSyncSecretsFileForTest(f func(context.Context, *model.AgentConfig) error) (restore func()) {
	prev := syncSecretsFile
	syncSecretsFile = f
	return func() { syncSecretsFile = prev }
}
