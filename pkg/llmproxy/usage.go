package llmproxy

// Usage carries normalized per-request token counts extracted from provider
// responses. Cache/reasoning counts are recorded for visibility but not yet
// priced in v1.
type Usage struct {
	Model             string
	PromptTokens      int
	CompletionTokens  int
	TotalTokens       int
	CacheReadTokens   int
	CacheCreateTokens int
	ReasoningTokens   int
}

// UsageExtractor parses SSE events or a non-streaming JSON body and produces a
// final Usage record when the response completes.
type UsageExtractor interface {
	Feed(event string, data []byte)
	ParseBody(body []byte)
	Result() (Usage, bool)
}
