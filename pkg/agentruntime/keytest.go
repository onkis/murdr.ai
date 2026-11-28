package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tiga-bot/pkg/model"

	"github.com/go-resty/resty/v2"
)

// ValidateProviderKey checks BYOK credentials against the endpoint that the agent uses.
func ValidateProviderKey(ctx context.Context, s model.AgentSettings) error {
	if strings.TrimSpace(s.APIKey) == "" {
		return errors.New("API key is required")
	}

	provider := s.ProviderFromModel()
	if provider == "" {
		return fmt.Errorf("could not determine the provider from model %q", s.Model)
	}
	_, modelName, _ := strings.Cut(s.Model, "/")
	baseURL := strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")

	client := resty.New().SetTimeout(15 * time.Second)
	request := client.R().
		SetContext(ctx).
		SetBody(map[string]any{
			"model":    modelName,
			"messages": []map[string]string{{"role": "user", "content": "hi"}},
		})

	var (
		response *resty.Response
		err      error
		label    string
	)
	switch provider {
	case "anthropic":
		label = "Anthropic"
		if baseURL == "" {
			baseURL = "https://api.anthropic.com/v1"
		}
		response, err = request.
			SetHeaders(map[string]string{
				"x-api-key":         s.APIKey,
				"anthropic-version": "2023-06-01",
			}).
			Post(baseURL + "/messages")
	case "openai":
		label = "OpenAI"
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		response, err = request.SetAuthToken(s.APIKey).Post(baseURL + "/chat/completions")
	case "xai":
		label = "xAI"
		if baseURL == "" {
			baseURL = "https://api.x.ai/v1"
		}
		response, err = request.SetAuthToken(s.APIKey).Post(baseURL + "/chat/completions")
	case "openrouter":
		label = "OpenRouter"
		if baseURL == "" {
			baseURL = "https://openrouter.ai/api/v1"
		}
		response, err = request.SetAuthToken(s.APIKey).Post(baseURL + "/chat/completions")
	default:
		return fmt.Errorf("unsupported provider for API key validation: %s", provider)
	}

	if err != nil {
		return fmt.Errorf("could not reach %s to verify key: %w", label, err)
	}
	if response.IsSuccess() {
		return nil
	}
	if response.StatusCode() == http.StatusUnauthorized || response.StatusCode() == http.StatusForbidden {
		return fmt.Errorf("API key was rejected by %s (HTTP %d)", label, response.StatusCode())
	}
	detail := strings.TrimSpace(response.String())
	if len(detail) > 200 {
		detail = detail[:200]
	}
	return fmt.Errorf("%s key check failed at %s: HTTP %d %s", label, response.Request.URL, response.StatusCode(), detail)
}
