package agentruntime

import (
	"context"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePublicURLs(t *testing.T) {
	const public = "https://bot.example.com"
	cases := []struct {
		name, host, proxy string
		wantErr           string // "" means no error; otherwise a substring of the error
	}{
		{"empty HOST", "", public, "HOST"},
		{"localhost HOST", "http://localhost:3000", public, "HOST"},
		{"loopback HOST", "127.0.0.1", public, "HOST"},
		{"both public", public, public, ""},
		{"empty LLM_PROXY_PUBLIC_URL", public, "", "LLM_PROXY_PUBLIC_URL"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOST", c.host)
			t.Setenv("LLM_PROXY_PUBLIC_URL", c.proxy)
			err := ValidatePublicURLs()
			if c.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), c.wantErr)
		})
	}
}

// A run on a server whose public URLs a sandbox cannot reach fails before it
// touches the sandbox, and the reason shows in the thread as an error row.
func TestRunOpencodeMessage_UnreachablePublicURL_FailsRunWithErrorRow(t *testing.T) {
	t.Setenv("HOST", "http://localhost:3000")
	t.Setenv("LLM_PROXY_PUBLIC_URL", "https://bot.example.com")
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)

	err := RunOpencodeMessage(context.Background(), database.DB, cfg.ID, thread, parent.ID, "hello")
	require.Error(t, err)
	require.Contains(t, err.Error(), "HOST")

	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.Where("parent_user_message_id = ? AND kind = ?", parent.ID, model.OH_MSG_KIND_ERROR).Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Equal(t, model.OH_MSG_ROLE_ERROR, rows[0].Role)
	assert.Equal(t, thread, rows[0].AgentConvoThreadId)
	assert.Contains(t, rows[0].Content, "HOST")

	var got model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", parent.ID).First(&got).Error)
	assert.Equal(t, model.OH_MSG_STATUS_ERRORED, got.Status)
}

// HOST is always needed for sandbox callbacks; the LLM proxy URL only when the
// agent uses the proxy rather than its own provider key.
func TestValidatePublicURLsFor_ProxyURLOnlyForProxyMode(t *testing.T) {
	t.Setenv("HOST", "https://bot.example.com")
	t.Setenv("LLM_PROXY_PUBLIC_URL", "")

	require.NoError(t, ValidatePublicURLsFor(false), "BYOK run")
	err := ValidatePublicURLsFor(true)
	require.Error(t, err, "proxy-mode run")
	require.Contains(t, err.Error(), "LLM_PROXY_PUBLIC_URL")

	t.Setenv("HOST", "")
	err = ValidatePublicURLsFor(false)
	require.Error(t, err, "BYOK run still needs HOST")
	require.Contains(t, err.Error(), "HOST")
}

func TestRunOpencodeMessage_ProxyURLCheckedOnlyForProxyMode(t *testing.T) {
	t.Setenv("HOST", "https://bot.example.com")
	t.Setenv("LLM_PROXY_PUBLIC_URL", "")
	errorRows := func(parentID uuid.UUID) []model.AgentMessageLog {
		var rows []model.AgentMessageLog
		require.NoError(t, database.DB.Where("parent_user_message_id = ? AND kind = ?", parentID, model.OH_MSG_KIND_ERROR).Find(&rows).Error)
		return rows
	}

	byok := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	require.NoError(t, database.DB.Model(&byok).Update("settings", model.AgentSettings{SandboxName: byok.Settings.SandboxName, APIKey: "sk-test"}).Error)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, byok, thread, `{}`)
	// The run still fails later (no sandbox in tests), but not on the proxy URL.
	err := RunOpencodeMessage(context.Background(), database.DB, byok.ID, thread, parent.ID, "hello")
	if err != nil {
		assert.NotContains(t, err.Error(), "LLM_PROXY_PUBLIC_URL")
	}
	assert.Empty(t, errorRows(parent.ID), "no public-URL error row for a BYOK run")

	proxy := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread = uuid.New()
	parent = seedClaimedPrompt(t, proxy, thread, `{}`)
	err = RunOpencodeMessage(context.Background(), database.DB, proxy.ID, thread, parent.ID, "hello")
	require.Error(t, err)
	require.Contains(t, err.Error(), "LLM_PROXY_PUBLIC_URL")
	rows := errorRows(parent.ID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "LLM_PROXY_PUBLIC_URL")
}
