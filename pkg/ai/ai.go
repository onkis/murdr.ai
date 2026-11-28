package ai

import (
	"context"
	"errors"
	"fmt"
	"tiga-bot/pkg/creditusage"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"log"
	"math"
	"strings"
	"tiga-bot/pkg/util"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/sashabaranov/go-openai"
	"gorm.io/gorm"
)

const (
	// Features
	AI_FEATURE_OPENHANDS_AGENT = "openhands_agent"
	EMAIL_REPLY                = creditusage.FeatureEmailReply
	PROXY_REQUEST              = "proxy_request"
	SB_GOOGLE_REQUEST          = "sb_google_request"

	/*
		1 tiga credit == $0.001
		More info on how this is all computed:
		https://docs.google.com/spreadsheets/d/1yoJ3qsu3IaRpJ4GngxurG-RXL021BZVKVmehuKZb0L0/edit?gid=0#gid=0
	*/

	SB_GOOGLE_REQUEST_CREDIT_COST = 8

	PROXY_REQUEST_COST        = 0.002
	PROXY_REQUEST_CREDIT_COST = 2

	/*
		This is here because when we first started collecting AI usage data
		we weren't tracking which feature was responsible for the usage.
		In order to make the existing data backwards compatible we
		need to have a default value for "feature".
	*/
	OTHER = "other"
)

// ErrOrgHasReachedCreditLimit aliases the shared value so errors.Is matches
// util.ErrorOrgHasReachedCreditLimit and creditusage.ErrUserHasReachedCreditLimit.
var ErrOrgHasReachedCreditLimit = creditusage.ErrOrgHasReachedCreditLimit

func shouldRejectForSpendingLimit(hasReachedSpendingLimit bool, feature string) bool {
	return hasReachedSpendingLimit && feature != EMAIL_REPLY
}

// Values are in dollars
var ModelCost = map[string]float32{
	"text-embedding-ada-002-prompt":    0.0000001,
	"text-embedding-ada-002-complete":  0.0,
	"gpt-6.1-sol-prompt":               0.000002,
	"gpt-6.1-sol-complete":             0.00001,
	"gpt-6.1-terra-prompt":             0.000001,
	"gpt-6.1-terra-complete":           0.000005,
	"gpt-6-luna-prompt":                0.0000001,
	"gpt-6-luna-complete":              0.0000005,
	"gpt-6-astra-prompt":               0.00001,
	"gpt-6-astra-complete":             0.00005,
	"gpt-5.6-sol-prompt":               0.000004,
	"gpt-5.6-sol-complete":             0.00002,
	"gpt-5.6-luna-prompt":              0.00000044,
	"gpt-5.6-luna-complete":            0.00000198,
	"gpt-5.6-terra-prompt":             0.000002,
	"gpt-5.6-terra-complete":           0.000012,
	"gpt-5.6-prompt":                   0.000004,
	"gpt-5.6-complete":                 0.00002,
	"gpt-5.5-prompt":                   0.000005,
	"gpt-5.5-complete":                 0.00003,
	"gpt-5.5-2026-04-23-prompt":        0.000005,
	"gpt-5.5-2026-04-23-complete":      0.00003,
	"gpt-5.4-2026-03-05-prompt":        0.0000025,
	"gpt-5.4-2026-03-05-complete":      0.000015,
	"gpt-5.2-2025-12-11-prompt":        0.00000175,
	"gpt-5.2-2025-12-11-complete":      0.000014,
	"gpt-5.1-2025-11-13-prompt":        0.00000125,
	"gpt-5.1-2025-11-13-complete":      0.00001,
	"gpt-5.4-mini-prompt":              0.00000075,
	"gpt-5.4-mini-complete":            0.0000045,
	"gpt-5.4-mini-2026-03-17-prompt":   0.00000075,
	"gpt-5.4-mini-2026-03-17-complete": 0.0000045,
	"gpt-4o-prompt":                    0.000005,
	"gpt-4o-complete":                  0.000015,
	"gpt-4-0125-preview-prompt":        0.00001,
	"gpt-4-0125-preview-complete":      0.00003,
	"gpt-4-turbo-prompt":               0.00001,
	"gpt-4-turbo-complete":             0.00003,
	"gpt-4-turbo-preview-prompt":       0.00001,
	"gpt-4-turbo-preview-complete":     0.00003,
	"gpt-4-turbo-2024-04-09-prompt":    0.00001,
	"gpt-4-turbo-2024-04-09-complete":  0.00003,
	"gpt-4-1106-preview-prompt":        0.00001,
	"gpt-4-1106-preview-complete":      0.00003,
	"gpt-4-0613-prompt":                0.00003,
	"gpt-4-0613-complete":              0.00006,
	"gpt-4-prompt":                     0.00003,
	"gpt-4-complete":                   0.00006,
	"gpt-4.1-2025-04-14-prompt":        0.000002,
	"gpt-4.1-2025-04-14-complete":      0.000008,
	"gpt-4.1-prompt":                   0.000002,
	"gpt-4.1-complete":                 0.000008,
	"gpt-4o-mini-prompt":               0.00000015,
	"gpt-4o-mini-complete":             0.0000006,
	"gpt-4o-mini-2024-07-18-prompt":    0.00000015,
	"gpt-4o-mini-2024-07-18-complete":  0.0000006,
	"gpt-4.1-mini-prompt":              0.0000004,
	"gpt-4.1-mini-complete":            0.0000016,
	"gpt-4.1-mini-2025-04-14-prompt":   0.0000004,
	"gpt-4.1-mini-2025-04-14-complete": 0.0000016,
	"o4-mini-deep-research-prompt":     0.002,
	"o4-mini-deep-research-complete":   0.008,
	"gpt-4.1-nano-2025-04-14-prompt":   0.0000001,
	"gpt-4.1-nano-2025-04-14-complete": 0.0000004,
	"gpt-3.5-turbo-prompt":             0.000001,
	"gpt-3.5-turbo-complete":           0.0000015,
	"gpt-3.5-turbo-16k-prompt":         0.000001,
	"gpt-3.5-turbo-16k-complete":       0.0000015,
	"gpt-3.5-turbo-1106-prompt":        0.000001,
	"gpt-3.5-turbo-1106-complete":      0.0000015,
	"gpt-3.5-turbo-0125-prompt":        0.0000005,
	"gpt-3.5-turbo-0125-complete":      0.0000015,

	"sonar-prompt":       0.000001,
	"sonar-complete":     0.000001,
	"sonar-pro-prompt":   0.000003,
	"sonar-pro-complete": 0.000003,

	// Anthropic — verify against https://www.anthropic.com/pricing before merging.
	// Values are $/token (pricing pages quote $/million; divide by 1e6).
	// Sonnet 5 uses the standard $3/$15 rate, not the $2/$10 promo that
	// ends 2026-08-31, so credits don't undercharge after the promo lapses.
	// Claude 5.5 rates are from https://aws.amazon.com/bedrock/pricing/
	// (the proxy routes Anthropic through Bedrock).
	"claude-opus-5-5-prompt":              0.000004,
	"claude-opus-5-5-complete":            0.00002,
	"claude-sonnet-5-5-prompt":            0.000002,
	"claude-sonnet-5-5-complete":          0.00001,
	"claude-haiku-5-5-prompt":             0.0000001,
	"claude-haiku-5-5-complete":           0.0000005,
	"claude-fable-5-1-prompt":             0.00001,
	"claude-fable-5-1-complete":           0.00005,
	"claude-opus-5-prompt":                0.000005,
	"claude-opus-5-complete":              0.000025,
	"claude-opus-4-8-prompt":              0.000005,
	"claude-opus-4-8-complete":            0.000025,
	"claude-opus-4-7-prompt":              0.000005,
	"claude-opus-4-7-complete":            0.000025,
	"claude-opus-4-6-prompt":              0.000005,
	"claude-opus-4-6-complete":            0.000025,
	"claude-sonnet-5-prompt":              0.000002,
	"claude-sonnet-5-complete":            0.00001,
	"claude-sonnet-4-6-prompt":            0.000003,
	"claude-sonnet-4-6-complete":          0.000015,
	"claude-sonnet-4-5-20250929-prompt":   0.000003,
	"claude-sonnet-4-5-20250929-complete": 0.000015,
	"claude-haiku-4-5-20251001-prompt":    0.0000008,
	"claude-haiku-4-5-20251001-complete":  0.000004,
	// The LLM proxy records the undated name it receives from clients.
	"claude-haiku-4-5-prompt":   0.000001,
	"claude-haiku-4-5-complete": 0.000005,

	// xAI via Amazon Bedrock (US cross-region inference profiles us.xai.grok-*).
	// Verify against the Bedrock model card before merging.
	"grok-4.7-prompt":   0.0000022,
	"grok-4.7-complete": 0.0000066,
	"grok-4.6-prompt":   0.0000022,
	"grok-4.6-complete": 0.0000066,
}

type longContextRate struct {
	Threshold int // prompt tokens; the long rate applies above this
	Prompt    float32
	Complete  float32
}

// LongContextModelCost holds models whose provider bills the whole request at
// a higher rate once the prompt exceeds a token threshold. Values are in
// dollars per token, like ModelCost. The threshold is checked against prompt
// tokens only; cache-read tokens are not counted toward it.
var LongContextModelCost = map[string]longContextRate{
	"claude-haiku-5-5": {Threshold: 100_000, Prompt: 0.0000005, Complete: 0.0000025},
	"gpt-6.1-sol":      {Threshold: 272_000, Prompt: 0.000004, Complete: 0.000015},
	"gpt-6.1-terra":    {Threshold: 272_000, Prompt: 0.000002, Complete: 0.0000075},
	"gpt-6-luna":       {Threshold: 272_000, Prompt: 0.0000002, Complete: 0.00000075},
}

// modelRates returns the per-token prompt and completion cost for a request,
// using the long-context rate when the prompt is over the model's threshold.
func modelRates(modelName string, promptTokens int) (float32, float32) {
	if long, ok := LongContextModelCost[modelName]; ok && promptTokens > long.Threshold {
		return long.Prompt, long.Complete
	}
	return ModelCost[modelName+"-prompt"], ModelCost[modelName+"-complete"]
}

type Client struct {
	OpenaiClient *openai.Client
	OrgId        uuid.UUID
	AgentId      uuid.UUID
	Redis        *redis.Client
}

func NewClient(openAIKey string, orgId uuid.UUID, agentId uuid.UUID) *Client {
	redis := database.REDIS

	client := Client{
		OpenaiClient: openai.NewClient(openAIKey),
		OrgId:        orgId,
		AgentId:      agentId,
		Redis:        redis,
	}
	return &client
}

// Note 5.1, 5.2, 5.4, and luna models do not support these params
func stripUnsupportedChatParams(request *openai.ChatCompletionRequest) {
	if strings.Contains(request.Model, "5.1") || strings.Contains(request.Model, "5.2") || strings.Contains(request.Model, "5.4") || strings.Contains(request.Model, "luna") {
		request.MaxTokens = 0
		request.Temperature = 0
		request.TopP = 0
		request.N = 0
		request.PresencePenalty = 0
		request.FrequencyPenalty = 0
	}
}

// This is a wrapper around CreateChatCompletion intended to allow compression
func CreateChatCompletionWithTracking(
	client *Client,
	ctx context.Context,
	feature string,
	request openai.ChatCompletionRequest,
) (openai.ChatCompletionResponse, error) {
	var response openai.ChatCompletionResponse
	/* 💂 Validation(s) */
	if client == nil {
		return response, errors.New("client is nil | pkg/ai/ai.go#CreateChatCompletionWithTracking")
	}
	if ctx == nil {
		return response, fmt.Errorf("ctx is nil | pkg/ai/ai.go#CreateChatCompletionWithTracking")
	}
	if feature == "" {
		return response, fmt.Errorf("feature is required | pkg/ai/ai.go#CreateChatCompletionWithTracking")
	}

	/* 💸 Check credit limit? */
	hasReachedSpendingLimit, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, client.Redis, client.OrgId)
	if err != nil {
		return response, err
	}

	/* 🧑🏻‍💻 We will ignore credit limit for EMAIL_REPLY */
	if shouldRejectForSpendingLimit(hasReachedSpendingLimit, feature) {
		return response, ErrOrgHasReachedCreditLimit
	}

	/* 💸 Has agent reached spending limit */
	if limitErr := model.CheckAgentAndUserSpendingLimit(ctx, database.DB, database.REDIS, client.OrgId, client.AgentId, feature); limitErr != nil {
		return response, limitErr
	}

	stripUnsupportedChatParams(&request)

	response, err = client.OpenaiClient.CreateChatCompletion(ctx, request)
	if err != nil {
		return response, err
	}

	creditCost := CalculateCreditCost(response.Model, response.Usage.PromptTokens, response.Usage.CompletionTokens)

	if trackErr := TrackTokenUse(ctx, database.DB, model.TokenUseTrack{
		UserId: creditusage.DirectSpendUserId(ctx, client.AgentId),
		OrgId:  client.OrgId,
		AgentId: uuid.NullUUID{
			UUID:  client.AgentId,
			Valid: client.AgentId != uuid.Nil,
		},
		Model:            request.Model,
		Feature:          feature,
		PromptTokens:     response.Usage.PromptTokens,
		CompletionTokens: response.Usage.CompletionTokens,
		TotalTokens:      response.Usage.TotalTokens,
		CreditsUsed:      creditCost,
	}); trackErr != nil {
		log.Println("problem tracking token use in CreateChatCompletionWithTracking", trackErr)
	}
	return response, err
}

// TrackTokenUse writes a usage event directly to api_uses, replacing the Redis buffer.
// Errors are logged but should not block callers — tracking failure is non-fatal.
func TrackTokenUse(ctx context.Context, db *gorm.DB, track model.TokenUseTrack) error {
	if db == nil {
		return errors.New("db is nil")
	}
	if track.Feature == "" {
		track.Feature = OTHER
	}

	modelName := fmt.Sprintf("%s%s", track.Model, string(track.EmbeddingModel))

	var completeCost, promptCost float32
	switch track.Feature {
	case PROXY_REQUEST:
		completeCost = PROXY_REQUEST_COST
	default:
		promptCost, completeCost = modelRates(modelName, track.PromptTokens)
	}

	record := model.ApiUse{
		OrgId:            track.OrgId,
		UserId:           track.UserId,
		AgentId:          track.AgentId,
		CallsMade:        1,
		Model:            modelName,
		Feature:          track.Feature,
		TotalTokens:      track.TotalTokens,
		PromptTokens:     track.PromptTokens,
		CompletionTokens: track.CompletionTokens,
		PromptCost:       promptCost,
		CompletionCost:   completeCost,
		CreditsUsed:      track.CreditsUsed,
	}

	return db.Create(&record).Error
}

// creditsPerUSD is the credit price of one dollar of model spend: each cent
// is worth 10 credits, as in CalculateCreditCost.
const creditsPerUSD = 1000

// CreditsFromUSD prices a call whose provider reported its own cost in
// dollars (OpenRouter). It rounds to the nearest credit, and a call never
// costs less than 1 credit, as in CalculateCreditCost.
func CreditsFromUSD(costUSD float64) int {
	credits := int(math.Round(costUSD * creditsPerUSD))
	if credits < 1 {
		credits = 1
	}
	return credits
}

func CalculateCreditCost(model string, promptTokens int, completionTokens int) int {
	promptTokenCost, completionTokenCost := modelRates(model, promptTokens)

	promptCostDollars := float64((float32(promptTokens) * promptTokenCost))
	completionCostDollars := float64((float32(completionTokens) * completionTokenCost))

	promptCostCents := promptCostDollars * 100
	completionCostCents := completionCostDollars * 100

	// Each cent is worth 10 credits
	creditCost := int(math.Round((promptCostCents + completionCostCents) * 10))

	/*
		Creating embeddings is so cheap that they're subject to rounding errors but these small
		costs could potentially add up so we'll make the minimum cost of an LLM operation 1 credit
	*/
	if creditCost == 0 {
		creditCost = 1
	}

	return creditCost
}
