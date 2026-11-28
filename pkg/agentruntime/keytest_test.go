package agentruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/model"
)

func TestProviderKey_Request(t *testing.T) {
	for _, test := range []struct {
		name       string
		model      string
		basePath   string
		wantPath   string
		wantHeader string
		wantValue  string
		wantModel  string
	}{
		{"OpenAI versioned base", "openai/gpt-5.5", "/v1", "/v1/chat/completions", "Authorization", "Bearer sk-good", "gpt-5.5"},
		{"OpenAI gateway base", "openai/gpt-5.5", "/gateway/v2/", "/gateway/v2/chat/completions", "Authorization", "Bearer sk-good", "gpt-5.5"},
		{"Anthropic versioned base", "anthropic/claude-opus-4-8", "/v1", "/v1/messages", "x-api-key", "sk-good", "claude-opus-4-8"},
		{"xAI versioned base", "xai/grok-4.6", "/v1", "/v1/chat/completions", "Authorization", "Bearer sk-good", "grok-4.6"},
		{"OpenRouter keeps the author in the model id", "openrouter/google/gemini-2.5-pro", "/api/v1", "/api/v1/chat/completions", "Authorization", "Bearer sk-good", "google/gemini-2.5-pro"},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method: got %s, want POST", r.Method)
				}
				if r.URL.Path != test.wantPath {
					t.Errorf("path: got %s, want %s", r.URL.Path, test.wantPath)
				}
				if got := r.Header.Get(test.wantHeader); got != test.wantValue {
					t.Errorf("%s: got %q, want %q", test.wantHeader, got, test.wantValue)
				}
				var body struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatalf("decode body: %v", err)
				}
				if body.Model != test.wantModel {
					t.Errorf("model: got %q, want %q", body.Model, test.wantModel)
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			err := ValidateProviderKey(context.Background(), model.AgentSettings{
				Model: test.model, BaseURL: srv.URL + test.basePath, APIKey: "sk-good",
			})
			if err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
		})
	}
}

func TestProviderKey_Rejected(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
		}))

		err := ValidateProviderKey(context.Background(), model.AgentSettings{
			Model: "openai/gpt-5.5", BaseURL: srv.URL, APIKey: "sk-bad",
		})
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "rejected") {
			t.Errorf("HTTP %d: expected rejected error, got %v", status, err)
		}
	}
}

func TestProviderKey_FailureIncludesURLAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"unknown model"}`))
	}))
	defer srv.Close()

	err := ValidateProviderKey(context.Background(), model.AgentSettings{
		Model: "openai/gpt-5.5", BaseURL: srv.URL, APIKey: "sk-good",
	})
	if err == nil || !strings.Contains(err.Error(), "/chat/completions") || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("expected URL and provider response, got %v", err)
	}
}

func TestProviderKey_InvalidSettings(t *testing.T) {
	for _, settings := range []model.AgentSettings{
		{Model: "openai/gpt-5.5"},
		{Model: "mistral/mixtral-8x7b", APIKey: "key"},
		{Model: "claude-opus-4-8", APIKey: "key"},
	} {
		if err := ValidateProviderKey(context.Background(), settings); err == nil {
			t.Errorf("settings %+v: expected error", settings)
		}
	}
}

func TestProviderKey_TransportAndContextErrors(t *testing.T) {
	t.Run("transport", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		baseURL := srv.URL
		srv.Close()
		if err := ValidateProviderKey(context.Background(), model.AgentSettings{
			Model: "openai/gpt-5.5", BaseURL: baseURL, APIKey: "key",
		}); err == nil || !strings.Contains(err.Error(), "could not reach") {
			t.Fatalf("expected transport error, got %v", err)
		}
	})

	t.Run("context", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(200 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if err := ValidateProviderKey(ctx, model.AgentSettings{
			Model: "openai/gpt-5.5", BaseURL: srv.URL, APIKey: "key",
		}); err == nil {
			t.Fatal("expected context timeout error")
		}
	})
}
