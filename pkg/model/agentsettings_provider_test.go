package model_test

import (
	"testing"

	"tiga-bot/pkg/model"
)

func TestAgentSettings_ProviderFromModel(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  string
	}{
		{"anthropic/claude-opus-5", "anthropic"},
		{"openai/gpt-5.6-terra", "openai"},
		{"xai/grok-4.6", "xai"},
		{"openrouter/google/gemini-2.5-pro", "openrouter"},
		{"mistral/mixtral-8x7b", ""},
		{"claude-opus-5", ""},
		{"", ""},
	} {
		got := model.AgentSettings{Model: tc.model}.ProviderFromModel()
		if got != tc.want {
			t.Errorf("ProviderFromModel(%q) = %q, want %q", tc.model, got, tc.want)
		}
	}
}
