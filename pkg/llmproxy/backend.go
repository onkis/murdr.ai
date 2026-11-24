package llmproxy

import (
	"context"

	"github.com/google/uuid"
)

// AgentCtx identifies the caller a Backend resolved from a bearer token.
type AgentCtx struct {
	AgentID uuid.UUID
	OrgID   uuid.UUID
	UserID  uuid.UUID
}

// Backend supplies everything the proxy needs that is deployment-specific:
// who the caller is, whether they may spend, which secrets to scrub from
// their prompts, and where usage goes. pkg/llmproxy/tigabackend implements it
// against Postgres/Redis for the tiga-bot server; pkg/llmproxy/staticbackend
// implements it from command-line configuration for the llmproxy CLI.
type Backend interface {
	// Authenticate resolves a raw bearer (possibly empty) to an agent
	// context. Any error is returned to the client as a 401 with err.Error()
	// as the message, so keep messages free of secrets.
	Authenticate(ctx context.Context, bearer string) (AgentCtx, error)
	// OverLimit reports whether the caller has exhausted its budget. A true
	// result yields a 402; an error yields a 500.
	OverLimit(ctx context.Context, ac AgentCtx) (bool, error)
	// LoadSecrets returns the secrets to scrub from this request and restore
	// in the response. The proxy sorts them; backends need not. An error
	// fails the request closed (500) rather than forwarding unscrubbed.
	LoadSecrets(ctx context.Context, ac AgentCtx, bearer string) ([]Secret, error)
	// RecordUsage receives the token counts extracted from a completed
	// response. It runs after the response has been sent, so it cannot fail
	// the request; log and move on.
	RecordUsage(ctx context.Context, ac AgentCtx, u Usage)
}
