package ai_test

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"testing"

	"tiga-bot/pkg/ai"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	gopenai "github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/responses"
	"github.com/sashabaranov/go-openai"
	"github.com/sashabaranov/go-openai/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	util.LoadEnvByPath("../../.env")
	if _, err := testhelper.InitializeTestDatabase(); err != nil {
		log.Fatalf("failed to initialize test database: %v", err)
	}
	os.Exit(m.Run())
}

func getClient() *openai.Client {
	return openai.NewClient(os.Getenv("OPENAI_API_KEY"))
}

// Test JSON Schema output with gpt-5.4-mini (similar to listworker.go AIComputeTimezone)
func TestJSONSchema_GPT5Mini(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type timezoneResult struct {
		Timezone    string `json:"timezone"`
		Explanation string `json:"explanation"`
	}

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.4-mini",
		Messages: []openai.ChatCompletionMessage{
			{Role: "system", Content: "Help determine the timezone of a location"},
			{Role: "user", Content: `
			Timezones:
			"US/Alaska"
			"US/Central"
			"US/Eastern"
			"US/Mountain"
			"US/Pacific"
			"UTC"

			Location:
			city: San Francisco
			state: California
			country: USA

			What timezone is the Location in. Be sure to choose from the list of timezones you were given`},
		},
		ResponseFormat: &openai.ChatCompletionResponseFormat{
			Type: "json_schema",
			JSONSchema: &openai.ChatCompletionResponseFormatJSONSchema{
				Strict: true,
				Schema: &jsonschema.Definition{
					Type:                 jsonschema.Object,
					AdditionalProperties: false,
					Properties: map[string]jsonschema.Definition{
						"timezone": {
							Type:        jsonschema.String,
							Description: "The timezone for the location",
						},
						"explanation": {
							Type:        jsonschema.String,
							Description: "Reason for selection",
						},
					},
					Required: []string{"timezone", "explanation"},
				},
				Name: "timezone_selection_result",
			},
		},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")

	var result timezoneResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.Content), &result)
	require.NoError(t, err, "Should be able to parse JSON response")

	assert.Equal(t, "US/Pacific", result.Timezone, "San Francisco should be in US/Pacific timezone")
	assert.NotEmpty(t, result.Explanation, "Explanation should not be empty")
}

// Test JSON Schema output with gpt-5.1
func TestJSONSchema_GPT51(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type capitalResult struct {
		Capital     string `json:"capital"`
		Country     string `json:"country"`
		Explanation string `json:"explanation"`
	}

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.1",
		Messages: []openai.ChatCompletionMessage{
			{Role: "system", Content: "You are a geography expert. Answer questions about world capitals."},
			{Role: "user", Content: "What is the capital of France?"},
		},
		ResponseFormat: &openai.ChatCompletionResponseFormat{
			Type: "json_schema",
			JSONSchema: &openai.ChatCompletionResponseFormatJSONSchema{
				Strict: true,
				Schema: &jsonschema.Definition{
					Type:                 jsonschema.Object,
					AdditionalProperties: false,
					Properties: map[string]jsonschema.Definition{
						"capital": {
							Type:        jsonschema.String,
							Description: "The capital city",
						},
						"country": {
							Type:        jsonschema.String,
							Description: "The country name",
						},
						"explanation": {
							Type:        jsonschema.String,
							Description: "Brief explanation",
						},
					},
					Required: []string{"capital", "country", "explanation"},
				},
				Name: "capital_result",
			},
		},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")

	var result capitalResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.Content), &result)
	require.NoError(t, err, "Should be able to parse JSON response")

	assert.Equal(t, "Paris", result.Capital, "Capital of France should be Paris")
	assert.Equal(t, "France", result.Country, "Country should be France")
	assert.NotEmpty(t, result.Explanation, "Explanation should not be empty")
}

// Test JSON Schema output with gpt-5.2
func TestJSONSchema_GPT52(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type mathResult struct {
		Answer      int    `json:"answer"`
		Calculation string `json:"calculation"`
	}

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.2",
		Messages: []openai.ChatCompletionMessage{
			{Role: "system", Content: "You are a math assistant. Solve arithmetic problems."},
			{Role: "user", Content: "What is 15 + 27?"},
		},
		ResponseFormat: &openai.ChatCompletionResponseFormat{
			Type: "json_schema",
			JSONSchema: &openai.ChatCompletionResponseFormatJSONSchema{
				Strict: true,
				Schema: &jsonschema.Definition{
					Type:                 jsonschema.Object,
					AdditionalProperties: false,
					Properties: map[string]jsonschema.Definition{
						"answer": {
							Type:        jsonschema.Integer,
							Description: "The numerical answer",
						},
						"calculation": {
							Type:        jsonschema.String,
							Description: "The calculation performed",
						},
					},
					Required: []string{"answer", "calculation"},
				},
				Name: "math_result",
			},
		},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")

	var result mathResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.Content), &result)
	require.NoError(t, err, "Should be able to parse JSON response")

	assert.Equal(t, 42, result.Answer, "15 + 27 should equal 42")
	assert.NotEmpty(t, result.Calculation, "Calculation should not be empty")
}

// Test function calling with gpt-5.4-mini
func TestFunctionCall_GPT5Mini(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type personInsight struct {
		Category    string `json:"category"`
		Insight     string `json:"insight"`
		InsightData string `json:"insight_data"`
		NotFound    bool   `json:"not_found"`
	}
	type insightResult struct {
		Insights []personInsight `json:"insights"`
	}

	functions := []openai.FunctionDefinition{
		{
			Name:        "research_person",
			Description: "Return the insights and research found for the person",
			Parameters: jsonschema.Definition{
				Type:     jsonschema.Object,
				Required: []string{"insights"},
				Properties: map[string]jsonschema.Definition{
					"insights": {
						Type: jsonschema.Array,
						Items: &jsonschema.Definition{
							Type:     jsonschema.Object,
							Required: []string{"category", "insight", "insight_data", "not_found"},
							Properties: map[string]jsonschema.Definition{
								"category":     {Type: jsonschema.String, Description: "The category or type of insight"},
								"insight":      {Type: jsonschema.String, Description: "A couple words to describe the insight"},
								"not_found":    {Type: jsonschema.Boolean, Description: "True if not found"},
								"insight_data": {Type: jsonschema.String, Description: "Describe the insight to help the reader understand"},
							},
						},
					},
				},
			},
		},
	}

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.4-mini",
		Messages: []openai.ChatCompletionMessage{
			{
				Role: "system",
				Content: `You are researching a person to find insights about them.
Return insights found from this data and categorize each insight.
Type Of Insights: experience, school, personal_interest

Profile Data:
Name: John Doe
Current Role: Senior Software Engineer at TechCorp since 2020
Previous: Junior Developer at StartupXYZ 2018-2020
Education: BS Computer Science from MIT 2018
Hobbies: Rock climbing, playing guitar`,
			},
		},
		Functions:    functions,
		FunctionCall: map[string]string{"name": "research_person"},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")
	require.NotNil(t, response.Choices[0].Message.FunctionCall, "Response should have a function call")
	assert.Equal(t, "research_person", response.Choices[0].Message.FunctionCall.Name)

	var result insightResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.FunctionCall.Arguments), &result)
	require.NoError(t, err, "Should be able to parse function arguments")
	assert.GreaterOrEqual(t, len(result.Insights), 1, "Should have at least one insight")
}

// Test function calling with gpt-5.1
func TestFunctionCall_GPT51(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type weatherResult struct {
		Location    string `json:"location"`
		Temperature int    `json:"temperature"`
		Unit        string `json:"unit"`
		Conditions  string `json:"conditions"`
	}

	functions := []openai.FunctionDefinition{
		{
			Name:        "get_weather",
			Description: "Get the current weather for a location",
			Parameters: jsonschema.Definition{
				Type:     jsonschema.Object,
				Required: []string{"location", "temperature", "unit", "conditions"},
				Properties: map[string]jsonschema.Definition{
					"location":    {Type: jsonschema.String, Description: "The city name"},
					"temperature": {Type: jsonschema.Integer, Description: "The temperature"},
					"unit":        {Type: jsonschema.String, Description: "Temperature unit (celsius or fahrenheit)"},
					"conditions":  {Type: jsonschema.String, Description: "Weather conditions (sunny, cloudy, rainy, etc.)"},
				},
			},
		},
	}

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.1",
		Messages: []openai.ChatCompletionMessage{
			{Role: "system", Content: "You are a weather assistant. When asked about weather, call the get_weather function with made-up but realistic data."},
			{Role: "user", Content: "What's the weather like in New York City today?"},
		},
		Functions:    functions,
		FunctionCall: map[string]string{"name": "get_weather"},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")
	require.NotNil(t, response.Choices[0].Message.FunctionCall, "Response should have a function call")
	assert.Equal(t, "get_weather", response.Choices[0].Message.FunctionCall.Name)

	var result weatherResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.FunctionCall.Arguments), &result)
	require.NoError(t, err, "Should be able to parse function arguments")
	assert.Contains(t, result.Location, "New York", "Location should contain New York")
}

// Test function calling with gpt-5.2 (similar to researchperson.go FindInsightsForPerson)
func TestFunctionCall_GPT52(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	type personInsight struct {
		Category         string `json:"category"`
		InsightEventDate string `json:"insight_event_date"`
		Insight          string `json:"insight"`
		NotFound         bool   `json:"not_found"`
		InsightData      string `json:"insight_data"`
	}
	type insightResult struct {
		Insights []personInsight `json:"insights"`
	}

	functions := []openai.FunctionDefinition{
		{
			Name:        "research_person",
			Description: "Return the insights and research found for the person",
			Parameters: jsonschema.Definition{
				Type:     jsonschema.Object,
				Required: []string{"insights"},
				Properties: map[string]jsonschema.Definition{
					"insights": {
						Type: jsonschema.Array,
						Items: &jsonschema.Definition{
							Type:     jsonschema.Object,
							Required: []string{"category", "insight", "insight_data", "not_found"},
							Properties: map[string]jsonschema.Definition{
								"category":           {Type: jsonschema.String, Description: "The category or type of insight"},
								"insight_event_date": {Type: jsonschema.String, Description: "The date that the insight took place YYYY-MM-DD"},
								"insight":            {Type: jsonschema.String, Description: "A couple words to describe the insight"},
								"not_found":          {Type: jsonschema.Boolean, Description: "True if not found"},
								"insight_data":       {Type: jsonschema.String, Description: "Describe the insight to help the reader understand"},
							},
						},
					},
				},
			},
		},
	}

	systemPrompt := `You are researching a person to find individual insights about them.
You are going to return the insights found from this data and categorize each insight.

Type Of Insights: award, experience, school

Profile Data:
Name: Jane Smith
Awards: Employee of the Year 2023 at TechCorp
Current Role: VP of Engineering at TechCorp since 2022
Previous: Senior Engineer at BigTech 2019-2022
Education: MS Computer Science from Stanford 2019, BS from Berkeley 2017`

	request := openai.ChatCompletionRequest{
		Model: "gpt-5.2",
		Messages: []openai.ChatCompletionMessage{
			{Role: "system", Content: systemPrompt},
		},
		Functions:    functions,
		FunctionCall: map[string]string{"name": "research_person"},
	}

	response, err := client.CreateChatCompletion(ctx, request)
	require.NoError(t, err, "API call should not return an error")
	require.NotEmpty(t, response.Choices, "Response should have choices")
	require.NotNil(t, response.Choices[0].Message.FunctionCall, "Response should have a function call")
	assert.Equal(t, "research_person", response.Choices[0].Message.FunctionCall.Name)

	var result insightResult
	err = json.Unmarshal([]byte(response.Choices[0].Message.FunctionCall.Arguments), &result)
	require.NoError(t, err, "Should be able to parse function arguments")
	assert.GreaterOrEqual(t, len(result.Insights), 2, "Should have at least 2 insights")

	// Check that we found at least some of the expected insight types
	foundCategories := make(map[string]bool)
	for _, insight := range result.Insights {
		foundCategories[insight.Category] = true
	}
	hasExpectedInsight := foundCategories["experience"] || foundCategories["school"] || foundCategories["award"]
	assert.True(t, hasExpectedInsight, "Should find at least one expected insight type")
}

func TestClaudeModelCostEntries(t *testing.T) {
	for _, key := range []string{
		"claude-opus-5-5-prompt",
		"claude-opus-5-5-complete",
		"claude-sonnet-5-5-prompt",
		"claude-sonnet-5-5-complete",
		"claude-haiku-5-5-prompt",
		"claude-haiku-5-5-complete",
		"claude-fable-5-1-prompt",
		"claude-fable-5-1-complete",
		"claude-opus-5-prompt",
		"claude-opus-5-complete",
		"claude-opus-4-8-prompt",
		"claude-opus-4-8-complete",
		"claude-opus-4-7-prompt",
		"claude-opus-4-7-complete",
		"claude-sonnet-5-prompt",
		"claude-sonnet-5-complete",
		"claude-sonnet-4-6-prompt",
		"claude-sonnet-4-6-complete",
		"claude-haiku-4-5-20251001-prompt",
		"claude-haiku-4-5-20251001-complete",
		"claude-haiku-4-5-prompt",
		"claude-haiku-4-5-complete",
	} {
		if _, ok := ai.ModelCost[key]; !ok {
			t.Errorf("ModelCost missing %q", key)
		}
	}
}

// CalculateCreditCost prices by response.Model, which OpenAI returns as the
// dated snapshot, so the dated keys must exist or the call is charged 0.
func TestDatedMiniModelCosts(t *testing.T) {
	for _, key := range []string{
		"gpt-4.1-mini-2025-04-14-prompt",
		"gpt-4.1-mini-2025-04-14-complete",
		"gpt-4o-mini-2024-07-18-prompt",
		"gpt-4o-mini-2024-07-18-complete",
		"gpt-6-luna-prompt",
		"gpt-6-luna-complete",
		"gpt-5.4-mini-2026-03-17-prompt",
		"gpt-5.4-mini-2026-03-17-complete",
	} {
		assert.NotZero(t, ai.ModelCost[key], key)
	}
	assert.Greater(t, ai.CalculateCreditCost("gpt-4.1-mini-2025-04-14", 1000, 1000), 0)
}

func TestGPT56ModelCosts(t *testing.T) {
	expected := map[string]float32{
		"gpt-5.6-sol-prompt":     0.000004,
		"gpt-5.6-sol-complete":   0.00002,
		"gpt-5.6-terra-prompt":   0.000002,
		"gpt-5.6-terra-complete": 0.000012,
		"gpt-5.6-prompt":         0.000004,
		"gpt-5.6-complete":       0.00002,
	}

	for key, cost := range expected {
		assert.Equal(t, cost, ai.ModelCost[key], key)
	}
}

func TestGPT6AstraModelCosts(t *testing.T) {
	assert.Equal(t, float32(0.00001), ai.ModelCost["gpt-6-astra-prompt"])
	assert.Equal(t, float32(0.00005), ai.ModelCost["gpt-6-astra-complete"])
}

func TestGPT6SolLunaModelCosts(t *testing.T) {
	assert.Equal(t, float32(0.000002), ai.ModelCost["gpt-6.1-sol-prompt"])
	assert.Equal(t, float32(0.00001), ai.ModelCost["gpt-6.1-sol-complete"])
	assert.Equal(t, float32(0.0000001), ai.ModelCost["gpt-6-luna-prompt"])
	assert.Equal(t, float32(0.0000005), ai.ModelCost["gpt-6-luna-complete"])
	assert.Equal(t, float32(0.000001), ai.ModelCost["gpt-6.1-terra-prompt"])
	assert.Equal(t, float32(0.000005), ai.ModelCost["gpt-6.1-terra-complete"])
}

// Long-context models bill the whole request at the higher rate only once the
// prompt is strictly over the threshold.
func TestCalculateCreditCostLongContext(t *testing.T) {
	cases := []struct {
		model            string
		promptTokens     int
		completionTokens int
		want             int
	}{
		// Haiku 5.5: $0.10/$0.50 standard, $0.50/$2.50 over 100K.
		{"claude-haiku-5-5", 100_000, 10_000, 15},
		{"claude-haiku-5-5", 100_001, 10_000, 75},
		// GPT-6.1 Sol: $2/$10 standard, $4/$15 over 272K.
		{"gpt-6.1-sol", 272_000, 10_000, 644},
		{"gpt-6.1-sol", 272_001, 10_000, 1238},
		// GPT-6 Luna: $0.10/$0.50 standard, $0.20/$0.75 over 272K.
		{"gpt-6-luna", 272_000, 10_000, 32},
		{"gpt-6-luna", 272_001, 10_000, 62},
		// GPT-6.1 Terra: $1/$5 standard, $2/$7.50 over 272K.
		{"gpt-6.1-terra", 272_000, 10_000, 322},
		{"gpt-6.1-terra", 272_001, 10_000, 619},
		// Models without a long-context tier are unaffected.
		{"claude-sonnet-5-5", 500_000, 10_000, 1100},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, ai.CalculateCreditCost(c.model, c.promptTokens, c.completionTokens), "%s @ %d", c.model, c.promptTokens)
	}
}

func TestCalculateCreditCostExported(t *testing.T) {
	got := ai.CalculateCreditCost("claude-sonnet-4-6", 1000, 500)
	if got == 0 {
		t.Fatalf("expected non-zero credit cost")
	}
}

func TestOpenHandsAgentFeatureConstant(t *testing.T) {
	if ai.AI_FEATURE_OPENHANDS_AGENT != "openhands_agent" {
		t.Errorf("feature constant drifted: %q", ai.AI_FEATURE_OPENHANDS_AGENT)
	}
}

func TestXAIModelCostEntries(t *testing.T) {
	for _, key := range []string{
		"grok-4.7-prompt",
		"grok-4.7-complete",
		"grok-4.6-prompt",
		"grok-4.6-complete",
	} {
		if _, ok := ai.ModelCost[key]; !ok {
			t.Errorf("ModelCost missing %q", key)
		}
	}
}

var lunaModels = []string{"gpt-6-luna", "gpt-5.6-luna"}

// Test JSON object output with luna models, shaped like a ChatCompletion signal after param stripping
func TestJSONSchema_Luna(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := getClient()

	for _, lunaModel := range lunaModels {
		t.Run(lunaModel, func(t *testing.T) {
			request := openai.ChatCompletionRequest{
				Model: lunaModel,
				Messages: []openai.ChatCompletionMessage{
					{Role: "system", Content: `Respond in JSON with the keys "found" (boolean) and "output" (string).`},
					{Role: "user", Content: "What is the capital of France?"},
				},
				ResponseFormat: &openai.ChatCompletionResponseFormat{
					Type: openai.ChatCompletionResponseFormatTypeJSONObject,
				},
			}

			resp, err := client.CreateChatCompletion(ctx, request)
			require.NoError(t, err)
			require.NotEmpty(t, resp.Choices)

			var result struct {
				Found  bool   `json:"found"`
				Output string `json:"output"`
			}
			require.NoError(t, json.Unmarshal([]byte(resp.Choices[0].Message.Content), &result))
			assert.True(t, result.Found)
			assert.Contains(t, result.Output, "Paris")
		})
	}
}

// Test web search with luna models, shaped like an Agentic signal request (computedcolumn.go#AIGen)
func TestWebSearch_Luna(t *testing.T) {
	if os.Getenv("OPENAI_API_KEY") == "" {
		t.Skip("OPENAI_API_KEY not set; skipping")
	}
	ctx := context.Background()
	client := gopenai.NewClient(option.WithAPIKey(os.Getenv("OPENAI_API_KEY")))

	for _, lunaModel := range lunaModels {
		t.Run(lunaModel, func(t *testing.T) {
			request := responses.ResponseNewParams{
				Model:           lunaModel,
				MaxOutputTokens: param.NewOpt(int64(2024)),
				MaxToolCalls:    param.NewOpt(int64(10)),
				Instructions:    param.NewOpt("Every factual conclusion must have at least one URL citation."),
				Input: responses.ResponseNewParamsInputUnion{
					OfString: param.NewOpt("Who is the current CEO of Microsoft? Cite a source."),
				},
				Tools: []responses.ToolUnionParam{
					{OfWebSearchPreview: &responses.WebSearchToolParam{
						Type:              "web_search_preview",
						SearchContextSize: "high",
					}},
				},
				ToolChoice: responses.ResponseNewParamsToolChoiceUnion{
					OfToolChoiceMode: param.NewOpt(responses.ToolChoiceOptionsRequired),
				},
			}

			resp, err := client.Responses.New(ctx, request)
			require.NoError(t, err)

			usedWebSearch := false
			citations := 0
			for _, output := range resp.Output {
				if output.Type == "web_search_call" {
					usedWebSearch = true
				}
				for _, content := range output.Content {
					for _, annotation := range content.Annotations {
						if annotation.Type == "url_citation" && annotation.URL != "" {
							citations++
						}
					}
				}
			}
			assert.True(t, usedWebSearch, "expected a web_search_call output item")
			assert.Greater(t, citations, 0, "expected at least one url citation")
			assert.NotEmpty(t, resp.OutputText())
		})
	}
}
