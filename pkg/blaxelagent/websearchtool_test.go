package blaxelagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	blaxel "github.com/blaxel-ai/sdk-go"
	"github.com/blaxel-ai/sdk-go/option"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWebSearchToolSourceEmbed checks that each sandbox receives the unchanged tiga_websearch tool.
// The test protects required asset content from edits that break deployment.
func TestWebSearchToolSourceEmbed(t *testing.T) {
	if strings.TrimSpace(webSearchToolSource) == "" {
		t.Fatal("webSearchToolSource is empty; go:embed of assets/tiga_websearch.ts failed")
	}
	for _, want := range []string{
		`"@opencode-ai/plugin"`,    // This imports the opencode tool helper.
		`/api/v1/web-search`,       // This is the Tiga endpoint that the tool calls.
		`process.env.TIGA_BASE`,    // The base URL comes from the process environment.
		`process.env.TIGA_API_KEY`, // The key comes from the process environment.
		`"X-Tiga-Auth"`,            // This is the Tiga API auth header.
		"export default tool(",     // One default export gives the tool the name "tiga_websearch".
	} {
		if !strings.Contains(webSearchToolSource, want) {
			t.Errorf("tiga_websearch.ts missing %q", want)
		}
	}
	// A named export with the default export registers a second tool (tiga_websearch_<name>) in opencode.
	// The file must contain only one export.
	if strings.Contains(webSearchToolSource, "export const") ||
		strings.Contains(webSearchToolSource, "export function") {
		t.Error("tiga_websearch.ts has named exports; these would register extra opencode tools")
	}
	// The tool text must not name the search provider.
	lower := strings.ToLower(webSearchToolSource)
	for _, banned := range []string{"google", "scrapingbee", "scraping bee"} {
		if strings.Contains(lower, banned) {
			t.Errorf("tiga_websearch.ts mentions %q; the provider must not appear in agent-facing text", banned)
		}
	}
}

// TestBuildOpencodeConfigWebSearchPermission checks that tiga_websearch is "allow"
// only when web search is enabled and absent otherwise, and that the built-in
// websearch stays "deny" in both cases, so a search provider appearing in a future
// image cannot open a second search path.
func TestBuildOpencodeConfigWebSearchPermission(t *testing.T) {
	on := buildOpencodeConfig("anthropic", nil, nil, opencodeToolFlags{WebSearch: true})["permission"].(map[string]any)
	if on["tiga_websearch"] != "allow" {
		t.Errorf("tiga_websearch permission: got %v, want allow", on["tiga_websearch"])
	}
	if on["websearch"] != "deny" {
		t.Errorf("built-in websearch permission: got %v, want deny", on["websearch"])
	}
	off := buildOpencodeConfig("anthropic", nil, nil, opencodeToolFlags{})["permission"].(map[string]any)
	if _, listed := off["tiga_websearch"]; listed {
		t.Errorf("tiga_websearch listed while web search is disabled: %v", off["tiga_websearch"])
	}
	if off["websearch"] != "deny" {
		t.Errorf("built-in websearch permission: got %v, want deny", off["websearch"])
	}
}

// fakeSandboxFS records the files that prepareBlaxelEnv writes to a sandbox.
// It serves the two filesystem calls of the Blaxel sandbox API: PUT writes and
// DELETE removes.
type fakeSandboxFS struct {
	mu      sync.Mutex
	files   map[string]string
	removed []string
}

func newFakeSandbox(t *testing.T) (*blaxel.SandboxInstance, *fakeSandboxFS) {
	t.Helper()
	fs := &fakeSandboxFS{files: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := "/" + strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/filesystem/"), "/")
		fs.mu.Lock()
		defer fs.mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body := struct {
				Content string `json:"content"`
			}{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			fs.files[p] = body.Content
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"message":"ok","path":"` + p + `"}`))
		case http.MethodDelete:
			fs.removed = append(fs.removed, p)
			delete(fs.files, p)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	client := blaxel.NewClient()
	inst := client.Sandboxes.FromSession(
		blaxel.SessionWithToken{Name: "sb-test", URL: srv.URL, Token: "test-token"},
		option.WithMaxRetries(0),
	)
	return inst, fs
}

func (f *fakeSandboxFS) file(path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[path]
	return v, ok
}

// seedEnvAgent stores a BYOK agent with a Tiga API key, which is all that
// prepareBlaxelEnv needs from the database.
func seedEnvAgent(t *testing.T) *model.AgentConfig {
	t.Helper()
	orgID, userID := uuid.New(), uuid.New()
	key := model.ApiKey{OrgId: orgID, UserId: userID}
	require.NoError(t, database.DB.Create(&key).Error)
	cfg := model.AgentConfig{
		OrgId: orgID, UserId: userID, Name: "env-" + uuid.NewString()[:6], Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{SandboxName: "sb-test", APIKey: "sk-test", TigaApiKeyId: key.ID.String()},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return &cfg
}

func preparedOpencodeConfig(t *testing.T, fs *fakeSandboxFS) map[string]any {
	t.Helper()
	raw, ok := fs.file(opencodeConfigPath)
	require.True(t, ok, "opencode config not written")
	doc := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	return doc
}

func TestPrepareBlaxelEnv_NoScrapingBeeKey_OmitsWebSearchTool(t *testing.T) {
	t.Setenv("SCRAPING_BEE_KEY", "")
	inst, fs := newFakeSandbox(t)
	cfg := seedEnvAgent(t)

	_, err := prepareBlaxelEnv(context.Background(), inst, cfg)
	require.NoError(t, err)

	_, written := fs.file(opencodeWebSearchToolPath)
	assert.False(t, written, "tiga_websearch tool must not be written without SCRAPING_BEE_KEY")
	doc := preparedOpencodeConfig(t, fs)
	permission := doc["permission"].(map[string]any)
	_, listed := permission["tiga_websearch"]
	assert.False(t, listed, "opencode config must not list tiga_websearch without SCRAPING_BEE_KEY")
	assert.NotContains(t, preparedConfigText(t, fs), "tiga_websearch")
}

func TestPrepareBlaxelEnv_WithScrapingBeeKey_WritesWebSearchTool(t *testing.T) {
	t.Setenv("SCRAPING_BEE_KEY", "sb-test-key")
	inst, fs := newFakeSandbox(t)
	cfg := seedEnvAgent(t)

	_, err := prepareBlaxelEnv(context.Background(), inst, cfg)
	require.NoError(t, err)

	got, written := fs.file(opencodeWebSearchToolPath)
	require.True(t, written, "tiga_websearch tool not written")
	assert.Equal(t, webSearchToolSource, got)
	permission := preparedOpencodeConfig(t, fs)["permission"].(map[string]any)
	assert.Equal(t, "allow", permission["tiga_websearch"])
}

func preparedConfigText(t *testing.T, fs *fakeSandboxFS) string {
	t.Helper()
	raw, _ := fs.file(opencodeConfigPath)
	return raw
}
