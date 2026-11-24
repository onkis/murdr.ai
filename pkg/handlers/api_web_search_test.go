package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/scrapingbee"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	"github.com/stretchr/testify/assert"
)

func TestApiWebSearch(t *testing.T) {
	setup, err := setupApiTest()
	if err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	_, agentKey, err := testhelper.CreateAgentApiKey(setup.Org.ID, setup.Users[0].ID)
	if err != nil {
		t.Fatalf("agent key: %v", err)
	}
	apiKey := agentKey.Key
	const path = "/api/v1/web-search"

	// The validation cases need web search to be configured; the key is never
	// used because each request fails validation before the search runs.
	t.Setenv("SCRAPING_BEE_KEY", "test-key")

	t.Run("auth required", func(t *testing.T) {
		testhelper.AssertRequiresApiKey(t, setup.App, "POST", path)
	})

	t.Run("invalid JSON body", func(t *testing.T) {
		resp, err := testhelper.MakeApiRequest(setup.App, "POST", path, apiKey, bytes.NewReader([]byte("not json")))
		assert.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode)
	})

	t.Run("empty query", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"query": "   "})
		resp, err := testhelper.MakeApiRequest(setup.App, "POST", path, apiKey, bytes.NewReader(body))
		assert.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode)
	})

	t.Run("unknown search_type", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{"query": "tiga", "search_type": "images"})
		resp, err := testhelper.MakeApiRequest(setup.App, "POST", path, apiKey, bytes.NewReader(body))
		assert.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode)
	})

	t.Run("valid body runs the search and charges credits", func(t *testing.T) {
		var gotQuery string
		stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotQuery = r.URL.Query().Get("search")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"organic_results":[{"title":"Agent harness","url":"https://example.test/a","position":1}]}`))
		}))
		t.Cleanup(stub.Close)
		prevBase := scrapingbee.BaseURL
		scrapingbee.BaseURL = stub.URL
		t.Cleanup(func() { scrapingbee.BaseURL = prevBase })

		var before int64
		assert.NoError(t, database.DB.Model(&model.ApiUse{}).Where("org_id = ?", setup.Org.ID).Count(&before).Error)

		body, _ := json.Marshal(map[string]any{"query": "open source agent harness", "num_results": 5})
		resp, err := testhelper.MakeApiRequest(setup.App, "POST", path, apiKey, bytes.NewReader(body))
		assert.NoError(t, err)
		raw, _ := io.ReadAll(resp.Body)
		assert.Equal(t, 200, resp.StatusCode, string(raw))
		assert.Contains(t, string(raw), "Agent harness")
		assert.Equal(t, "open source agent harness", gotQuery)

		var after int64
		assert.NoError(t, database.DB.Model(&model.ApiUse{}).Where("org_id = ?", setup.Org.ID).Count(&after).Error)
		assert.Equal(t, before+1, after, "one credit row for the search")
	})
}

// An org at its max credit budget cannot run web searches, even when the
// agent and its owner are under their own limits.
func TestApiWebSearch_OrgOverBudgetReturns402(t *testing.T) {
	setup, err := setupApiTest()
	if err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	_, agentKey, err := testhelper.CreateAgentApiKey(setup.Org.ID, setup.Users[0].ID)
	if err != nil {
		t.Fatalf("agent key: %v", err)
	}
	t.Setenv("SCRAPING_BEE_KEY", "test-key")
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("ScrapingBee must not be called for an org over budget")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(stub.Close)
	prevBase := scrapingbee.BaseURL
	scrapingbee.BaseURL = stub.URL
	t.Cleanup(func() { scrapingbee.BaseURL = prevBase })

	ctx := context.Background()
	key := util.OrgSpendingLimitRedisKey(setup.Org.ID)
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })
	assert.NoError(t, database.DB.Model(&model.Org{}).Where("id = ?", setup.Org.ID).Update("max_credit_budget", 100).Error)
	assert.NoError(t, database.DB.Create(&model.ApiUse{OrgId: setup.Org.ID, CreditsUsed: 100}).Error)
	_, err = util.RefreshOrgSpendingLimitCache(ctx, database.DB, database.REDIS, setup.Org.ID)
	assert.NoError(t, err)

	body, _ := json.Marshal(map[string]any{"query": "open source agent harness"})
	resp, err := testhelper.MakeApiRequest(setup.App, "POST", "/api/v1/web-search", agentKey.Key, bytes.NewReader(body))
	assert.NoError(t, err)
	assert.Equal(t, 402, resp.StatusCode)
}

// TestHandleWebSearch_NoKey_Returns503 checks that web search is optional: without
// SCRAPING_BEE_KEY the endpoint says so plainly and records no credit use.
func TestHandleWebSearch_NoKey_Returns503(t *testing.T) {
	setup, err := setupApiTest()
	if err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	t.Setenv("SCRAPING_BEE_KEY", "")
	_, agentKey, err := testhelper.CreateAgentApiKey(setup.Org.ID, setup.Users[0].ID)
	if err != nil {
		t.Fatalf("agent key: %v", err)
	}

	countUses := func() int64 {
		var n int64
		if err := database.DB.Model(&model.ApiUse{}).Where("org_id = ?", setup.Org.ID).Count(&n).Error; err != nil {
			t.Fatalf("count api uses: %v", err)
		}
		return n
	}
	before := countUses()

	body, _ := json.Marshal(map[string]any{"query": "open source agent harness"})
	resp, err := testhelper.MakeApiRequest(setup.App, "POST", "/api/v1/web-search", agentKey.Key, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assert.Equal(t, 503, resp.StatusCode)
	raw, _ := io.ReadAll(resp.Body)
	assert.JSONEq(t, `{"error":"web search is not configured (SCRAPING_BEE_KEY)"}`, string(raw))
	assert.Equal(t, before, countUses(), "no credit row may be written")
}
