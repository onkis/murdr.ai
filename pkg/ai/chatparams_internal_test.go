package ai

import (
	"testing"

	"github.com/sashabaranov/go-openai"
	"github.com/stretchr/testify/assert"
)

func TestStripUnsupportedChatParams(t *testing.T) {
	tests := []struct {
		model       string
		shouldStrip bool
	}{
		{model: "gpt-6-luna", shouldStrip: true},
		{model: "gpt-5.6-luna", shouldStrip: true},
		{model: "gpt-5.6-terra", shouldStrip: false},
	}

	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			original := openai.ChatCompletionRequest{
				Model:            tt.model,
				MaxTokens:        500,
				Temperature:      0.7,
				TopP:             0.9,
				N:                2,
				PresencePenalty:  0.5,
				FrequencyPenalty: 0.35,
			}
			request := original

			stripUnsupportedChatParams(&request)

			assert.Equal(t, tt.model, request.Model)
			if tt.shouldStrip {
				assert.Zero(t, request.MaxTokens)
				assert.Zero(t, request.Temperature)
				assert.Zero(t, request.TopP)
				assert.Zero(t, request.N)
				assert.Zero(t, request.PresencePenalty)
				assert.Zero(t, request.FrequencyPenalty)
			} else {
				assert.Equal(t, original.MaxTokens, request.MaxTokens)
				assert.Equal(t, original.Temperature, request.Temperature)
				assert.Equal(t, original.TopP, request.TopP)
				assert.Equal(t, original.N, request.N)
				assert.Equal(t, original.PresencePenalty, request.PresencePenalty)
				assert.Equal(t, original.FrequencyPenalty, request.FrequencyPenalty)
			}
		})
	}
}
