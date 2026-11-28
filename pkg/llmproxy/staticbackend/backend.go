// Package staticbackend implements llmproxy.Backend from static, command-line
// style configuration: a fixed set of accepted bearer tokens, secrets to scrub
// read from the process environment, provider keys from the environment too,
// no spend limits, and usage written as
// JSON lines. It has no database dependency; the llmproxy CLI uses it.
package staticbackend

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"tiga-bot/pkg/llmproxy"

	"github.com/google/uuid"
)

// identityNamespace is the fixed UUID namespace under which bearer tokens
// are hashed into agent identities (uuid.NewSHA1). Stable across restarts.
var identityNamespace = uuid.MustParse("5b5c2e1a-9f2d-4a4b-9d6e-1c7f0e2a3b4c")

// Config is everything the backend needs, already resolved from flags.
type Config struct {
	// Tokens are the accepted bearer values.
	Tokens []string
	// NoAuth accepts every request, including ones with no bearer at all.
	NoAuth bool
	// ScrubEnv names environment variables whose values are scrubbed from
	// prompts as TIGABOT_SECRET_<NAME>. Values are read once, in New.
	ScrubEnv []string
	// UsageOut receives one JSON line per completed request. Nil means stderr.
	UsageOut io.Writer
}

// Backend is the static llmproxy.Backend.
type Backend struct {
	tokens  []string
	noAuth  bool
	secrets []llmproxy.Secret

	credsOnce sync.Once
	creds     llmproxy.Credentials
	credsErr  error

	mu  sync.Mutex
	enc *json.Encoder
}

var _ llmproxy.Backend = (*Backend)(nil)

// New validates cfg and builds the backend. It fails when no token is
// configured without NoAuth, and when a ScrubEnv variable is unset or holds a
// value that cannot be scrubbed at the byte level, so misconfiguration is
// caught at startup rather than silently forwarding unscrubbed prompts.
func New(cfg Config) (*Backend, error) {
	if len(cfg.Tokens) == 0 && !cfg.NoAuth {
		return nil, errors.New("no tokens configured; pass --token, --token-env or --no-auth")
	}
	var secrets []llmproxy.Secret
	for _, name := range cfg.ScrubEnv {
		v := os.Getenv(name)
		if v == "" {
			return nil, fmt.Errorf("--scrub-env %s: variable is unset or empty", name)
		}
		s, ok := llmproxy.NewSecret(name, v)
		if !ok {
			return nil, fmt.Errorf("--scrub-env %s: value cannot be scrubbed (must be 8+ chars of [A-Za-z0-9_.-])", name)
		}
		secrets = append(secrets, s)
	}
	out := cfg.UsageOut
	if out == nil {
		out = os.Stderr
	}
	return &Backend{
		tokens:  append([]string(nil), cfg.Tokens...),
		noAuth:  cfg.NoAuth,
		secrets: secrets,
		enc:     json.NewEncoder(out),
	}, nil
}

// Authenticate accepts a configured token (constant-time compare) or, with
// NoAuth, anything. The identity is derived from the bearer so usage lines
// can be told apart without ever logging the token itself.
func (b *Backend) Authenticate(_ context.Context, bearer string) (llmproxy.AgentCtx, error) {
	if !b.noAuth {
		if bearer == "" {
			return llmproxy.AgentCtx{}, errors.New("missing api key")
		}
		ok := false
		for _, t := range b.tokens {
			if subtle.ConstantTimeCompare([]byte(t), []byte(bearer)) == 1 {
				ok = true
			}
		}
		if !ok {
			return llmproxy.AgentCtx{}, errors.New("invalid api key")
		}
	}
	id := uuid.NewSHA1(identityNamespace, []byte(bearer))
	return llmproxy.AgentCtx{AgentID: id, OrgID: id, UserID: id}, nil
}

// OverLimit never limits: the CLI has no credit ledger.
func (b *Backend) OverLimit(context.Context, llmproxy.AgentCtx) (bool, error) {
	return false, nil
}

// ProviderCredentials returns the same keys for every caller, read from the
// environment on first use (see llmproxy.EnvCredentials). They are read once
// because resolving the AWS default chain can mean a network call.
func (b *Backend) ProviderCredentials(ctx context.Context, _ llmproxy.AgentCtx) (llmproxy.Credentials, error) {
	b.credsOnce.Do(func() {
		b.creds, b.credsErr = llmproxy.EnvCredentials(ctx)
	})
	return b.creds, b.credsErr
}

// LoadSecrets returns the bearer (as PROXY_TOKEN, when scrubbable) plus the
// secrets loaded from the environment in New.
func (b *Backend) LoadSecrets(_ context.Context, _ llmproxy.AgentCtx, bearer string) ([]llmproxy.Secret, error) {
	out := make([]llmproxy.Secret, 0, len(b.secrets)+1)
	if s, ok := llmproxy.NewSecret("PROXY_TOKEN", bearer); ok {
		out = append(out, s)
	}
	return append(out, b.secrets...), nil
}

type usageLine struct {
	TS                string `json:"ts"`
	AgentID           string `json:"agent_id"`
	Model             string `json:"model"`
	PromptTokens      int    `json:"prompt_tokens"`
	CompletionTokens  int    `json:"completion_tokens"`
	TotalTokens       int    `json:"total_tokens"`
	CacheReadTokens   int    `json:"cache_read_tokens"`
	CacheCreateTokens int    `json:"cache_create_tokens"`
	ReasoningTokens   int    `json:"reasoning_tokens"`
}

// RecordUsage writes one JSON line. Encoding errors are dropped: the response
// has already been sent and there is nowhere better to report them.
func (b *Backend) RecordUsage(_ context.Context, ac llmproxy.AgentCtx, u llmproxy.Usage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.enc.Encode(usageLine{
		TS:                time.Now().UTC().Format(time.RFC3339Nano),
		AgentID:           ac.AgentID.String(),
		Model:             u.Model,
		PromptTokens:      u.PromptTokens,
		CompletionTokens:  u.CompletionTokens,
		TotalTokens:       u.TotalTokens,
		CacheReadTokens:   u.CacheReadTokens,
		CacheCreateTokens: u.CacheCreateTokens,
		ReasoningTokens:   u.ReasoningTokens,
	})
}
