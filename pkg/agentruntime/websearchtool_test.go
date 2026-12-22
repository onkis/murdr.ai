package agentruntime

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"murdr/pkg/database"
	"murdr/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWebSearchToolSourceEmbed checks that each sandbox receives the unchanged murdr_websearch tool.
// The test protects required asset content from edits that break deployment.
func TestWebSearchToolSourceEmbed(t *testing.T) {
	if strings.TrimSpace(webSearchToolSource) == "" {
		t.Fatal("webSearchToolSource is empty; go:embed of assets/murdr_websearch.ts failed")
	}
	for _, want := range []string{
		`"@earendil-works/pi-coding-agent"`, // This imports pi's extension API.
		`/api/v1/web-search`,                // This is the Tiga endpoint that the tool calls.
		`process.env.MURDR_BASE`,             // The base URL comes from the process environment.
		`process.env.MURDR_API_KEY`,          // The key comes from the process environment.
		`"X-Murdr-Auth"`,                     // This is the Tiga API auth header.
		`name: "murdr_websearch"`,            // The tool name the instructions refer to.
	} {
		if !strings.Contains(webSearchToolSource, want) {
			t.Errorf("murdr_websearch.ts missing %q", want)
		}
	}
	// The file must register one tool only.
	if strings.Count(webSearchToolSource, "pi.registerTool(") != 1 {
		t.Error("murdr_websearch.ts must register exactly one tool")
	}
	// The tool text must not name the search provider.
	lower := strings.ToLower(webSearchToolSource)
	for _, banned := range []string{"google", "scrapingbee", "scraping bee"} {
		if strings.Contains(lower, banned) {
			t.Errorf("murdr_websearch.ts mentions %q; the provider must not appear in agent-facing text", banned)
		}
	}
}

// fakeSandboxFS records the files that prepareSandboxEnv writes to a sandbox.
// It stands in for sandboxd's two file routes that the function uses: PUT
// writes and DELETE removes. The real daemon would write to this machine's
// /root, so these tests do not use it.
type fakeSandboxFS struct {
	mu      sync.Mutex
	files   map[string]string
	removed []string
}

func newFakeSandbox(t *testing.T) (*SandboxClient, *fakeSandboxFS) {
	t.Helper()
	fs := &fakeSandboxFS{files: map[string]string{}}
	bx := newClientForDaemon(t, "sb-test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		fs.mu.Lock()
		defer fs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "PUT /v1/files/content":
			body, _ := io.ReadAll(r.Body)
			fs.files[p] = string(body)
			_, _ = w.Write([]byte(`{"path":"` + p + `","type":"file"}`))
		case "DELETE /v1/files":
			if _, ok := fs.files[p]; !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no such file"}}`))
				return
			}
			fs.removed = append(fs.removed, p)
			delete(fs.files, p)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"unexpected route"}}`))
		}
	}))
	return bx, fs
}

func (f *fakeSandboxFS) file(path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[path]
	return v, ok
}

// seedEnvAgent stores a BYOK agent with a Tiga API key in a new org that has
// no provider keys, which is all that prepareSandboxEnv needs from the database.
func seedEnvAgent(t *testing.T) *model.AgentConfig {
	t.Helper()
	org := model.Org{Name: "env-" + uuid.NewString()[:6]}
	require.NoError(t, database.DB.Create(&org).Error)
	orgID, userID := org.ID, uuid.New()
	agentID := uuid.New()
	key := model.ApiKey{OrgId: orgID, UserId: userID, AgentId: agentID}
	require.NoError(t, database.DB.Create(&key).Error)
	cfg := model.AgentConfig{
		ID: agentID, OrgId: orgID, UserId: userID, Name: "env-" + uuid.NewString()[:6], Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{SandboxName: "sb-test", APIKey: "sk-test", TigaApiKeyId: key.ID.String()},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return &cfg
}

// giveOrgScrapingBeeKey saves a ScrapingBee key for the agent's org, which is
// what gives its runs the web search tool.
func giveOrgScrapingBeeKey(t *testing.T, cfg *model.AgentConfig) {
	t.Helper()
	t.Setenv("AES_SECRET", "test-aes-secret")
	var creds model.OrgProviderCredentials
	require.NoError(t, creds.SetScrapingBee("sb-test-key-abcdefgh"))
	require.NoError(t, model.SaveOrgProviderCredentials(database.DB, cfg.OrgId, creds))
}

func TestPrepareSandboxEnv_NoScrapingBeeKey_OmitsWebSearchTool(t *testing.T) {
	// The server env must not turn web search on: only the org's key does.
	t.Setenv("SCRAPING_BEE_KEY", "sb-env-key")
	bx, fs := newFakeSandbox(t)
	cfg := seedEnvAgent(t)

	_, err := prepareSandboxEnv(context.Background(), bx, cfg)
	require.NoError(t, err)

	_, written := fs.file(piWebSearchToolPath)
	assert.False(t, written, "murdr_websearch tool must not be written for an org with no ScrapingBee key")
	md, _ := fs.file(piAgentsPath)
	assert.NotContains(t, md, "murdr_websearch", "the instructions must not name a tool the agent lacks")
}

func TestPrepareSandboxEnv_WithScrapingBeeKey_WritesWebSearchTool(t *testing.T) {
	bx, fs := newFakeSandbox(t)
	cfg := seedEnvAgent(t)
	giveOrgScrapingBeeKey(t, cfg)

	_, err := prepareSandboxEnv(context.Background(), bx, cfg)
	require.NoError(t, err)

	got, written := fs.file(piWebSearchToolPath)
	require.True(t, written, "murdr_websearch tool not written")
	assert.Equal(t, webSearchToolSource, got)
	md, _ := fs.file(piAgentsPath)
	assert.Contains(t, md, "murdr_websearch")
}

// pi has no permission list: a tool exists exactly when its file does. Sandboxes
// persist, so a tool the agent no longer has must be removed, not just left unwritten.
func TestWritePiFiles_OptionalToolsFollowTheFlags(t *testing.T) {
	bx, fs := newFakeSandbox(t)
	in := sandboxInputs{Model: "openai/gpt-5.5", Provider: "openai", APIKey: "k",
		Tools: toolFlags{Board: true, Delegate: true, WebSearch: true}}
	optional := []string{piWebSearchToolPath, piBoardPostToolPath, piBoardReadToolPath, piDelegateToolPath}

	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	for _, path := range optional {
		_, ok := fs.file(path)
		assert.True(t, ok, "%s not written for a lead with web search", path)
	}

	// The agent leaves its group and the server loses its search key.
	in.Tools = toolFlags{}
	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	for _, path := range optional {
		_, ok := fs.file(path)
		assert.False(t, ok, "%s left behind after the agent lost the tool", path)
	}
	_, ok := fs.file(piMemoryToolPath)
	assert.True(t, ok, "the memory tool is always present")

	// A member who does not lead gets the board, not the delegate tool.
	in.Tools = toolFlags{Board: true}
	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	_, ok = fs.file(piBoardPostToolPath)
	assert.True(t, ok)
	_, ok = fs.file(piDelegateToolPath)
	assert.False(t, ok)
}
