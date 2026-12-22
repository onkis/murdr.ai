// Package murdrbackend implements llmproxy.Backend against the murdr.ai
// database stack: HMAC agent tokens, org and agent credit limits,
// per-org provider keys, per-agent Tiga API key scrubbing, and TokenUseTrack
// usage accounting.
package murdrbackend

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"murdr/pkg/cache"
	"time"

	"murdr/pkg/ai"
	"murdr/pkg/creditusage"
	"murdr/pkg/database"
	"murdr/pkg/keylock"
	"murdr/pkg/llmproxy"
	"murdr/pkg/model"
	"murdr/pkg/util"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	authCacheTTL    = 30 * time.Second
	authCachePrefix = "llmproxy:auth:"
)

// Backend is the database-backed llmproxy.Backend.
type Backend struct{}

// New returns the server backend. It reads database.DB at
// request time, so it can be constructed before the database is connected.
func New() *Backend { return &Backend{} }

var _ llmproxy.Backend = (*Backend)(nil)

func authCacheKey(raw string) string {
	return authCachePrefix + raw[:min(len(raw), 48)]
}

// ClearAgentTokenCache invalidates the old proxy credential after an ownership
// transfer. The caller passes the agent's pre-transfer nonce.
func ClearAgentTokenCache(previous *model.AgentConfig) {
	if len(previous.ProxyTokenNonce) == 0 {
		return
	}
	secret, err := tokenSecret()
	if err != nil {
		return // Authenticate also rejects all tokens without a configured secret.
	}
	key := authCacheKey(previous.DeriveToken(secret))
	defer keylock.Lock(key)()
	cache.Del(key)
}

// Authenticate verifies a bearer token, checks the org-level kill switch, and
// returns the resolved agent context. Positive results are cached in memory for
// 30s to avoid DB hits during streamed conversations.
//
// Revocation lag: rotating an agent's nonce or flipping the org-level
// llm_proxy_disabled flag takes effect within 30s of the next request.
// Restarting the server empties the cache, for an urgent revocation.
func (b *Backend) Authenticate(ctx context.Context, raw string) (llmproxy.AgentCtx, error) {
	if raw == "" {
		return llmproxy.AgentCtx{}, errors.New("missing api key")
	}
	secret, err := tokenSecret()
	if err != nil {
		return llmproxy.AgentCtx{}, err
	}
	agentID, nonce, err := parseToken(secret, raw)
	if err != nil {
		return llmproxy.AgentCtx{}, fmt.Errorf("token: %w", err)
	}

	// Fast path — cached positive verification.
	cacheKey := authCacheKey(raw)
	if cached, ok := cache.Get(cacheKey); ok {
		var ac llmproxy.AgentCtx
		if unmarshalAgentCtx(cached, &ac) == nil {
			return ac, nil
		}
	}

	// An in-flight cache fill must finish before a transfer evicts the token.
	defer keylock.Lock(cacheKey)()
	var cfg model.AgentConfig
	if dberr := database.DB.Where("id = ?", agentID).First(&cfg).Error; dberr != nil {
		return llmproxy.AgentCtx{}, fmt.Errorf("load agent: %w", dberr)
	}
	// IMPORTANT: nonce is on cfg.ProxyTokenNonce (top-level), not inside Settings.
	if len(cfg.ProxyTokenNonce) == 0 || !hmac.Equal(cfg.ProxyTokenNonce, nonce) {
		return llmproxy.AgentCtx{}, errors.New("nonce mismatch")
	}

	var org model.Org
	if dberr := database.DB.Where("id = ?", cfg.OrgId).First(&org).Error; dberr != nil {
		return llmproxy.AgentCtx{}, fmt.Errorf("load org: %w", dberr)
	}
	if org.LLMProxyDisabled {
		return llmproxy.AgentCtx{}, errors.New("llm_proxy_disabled")
	}

	ac := llmproxy.AgentCtx{AgentID: agentID, OrgID: cfg.OrgId, UserID: cfg.UserId}
	cache.Set(cacheKey, marshalAgentCtx(ac), authCacheTTL)
	return ac, nil
}

// ProviderCredentials returns the provider keys the caller's org saved on the
// Settings page (model.OrgProviderCredentials). A provider the org has no key
// for is left zero, and the proxy answers 403 for it; the server's own
// environment is never a fallback. The keys are read from the database on every
// request and not cached, so a key an admin changes or removes applies at
// once.
func (b *Backend) ProviderCredentials(ctx context.Context, ac llmproxy.AgentCtx) (llmproxy.Credentials, error) {
	if ac.OrgID == uuid.Nil {
		return llmproxy.Credentials{}, errors.New("orgId is nil | backend.go#ProviderCredentials")
	}
	saved, err := model.LoadOrgProviderCredentials(database.DB.WithContext(ctx), ac.OrgID)
	if err != nil {
		return llmproxy.Credentials{}, err
	}

	out := llmproxy.Credentials{}
	openAIKey, _, err := saved.DecryptedOpenAIKey()
	if err != nil {
		return llmproxy.Credentials{}, err
	}
	out.OpenAIKey = openAIKey

	openRouterKey, _, err := saved.DecryptedOpenRouterKey()
	if err != nil {
		return llmproxy.Credentials{}, err
	}
	out.OpenRouterKey = openRouterKey

	accessKeyID, secretAccessKey, hasAWS, err := saved.DecryptedAWS()
	if err != nil {
		return llmproxy.Credentials{}, err
	}
	if hasAWS {
		out.AWS = credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, "")
	}
	return out, nil
}

func marshalAgentCtx(a llmproxy.AgentCtx) string {
	return a.AgentID.String() + "|" + a.OrgID.String() + "|" + a.UserID.String()
}

func unmarshalAgentCtx(s string, out *llmproxy.AgentCtx) error {
	parts := strings.SplitN(s, "|", 4)
	if len(parts) != 3 {
		return errors.New("bad cache format")
	}
	var err error
	if out.AgentID, err = uuid.Parse(parts[0]); err != nil {
		return err
	}
	if out.OrgID, err = uuid.Parse(parts[1]); err != nil {
		return err
	}
	out.UserID, err = uuid.Parse(parts[2])
	return err
}

// OverLimit returns true if the org or the agent has exhausted its credit
// budget, or the agent's owner has been disabled. Mirrors pkg/ai's ErrOrgHasReachedCreditLimit gate. The only
// difference: no feature-specific bypass (no EMAIL_REPLY exception).
func (b *Backend) OverLimit(ctx context.Context, ac llmproxy.AgentCtx) (bool, error) {
	/* 💂 Validation(s) */
	if ac.OrgID == uuid.Nil {
		return false, errors.New("orgId is nil | backend.go#OverLimit")
	}

	// Check the org-wide limit first — cheapest check, and if the whole org
	// is over budget there's no need to look at the individual agent.
	isOrgOverLimit, orgErr := util.HasOrgReachedSpendingLimit(ctx, database.DB, ac.OrgID)
	if orgErr != nil {
		return false, orgErr
	}
	if isOrgOverLimit {
		return true, nil
	}

	// Org is fine, so load this specific agent to check its own daily/
	// weekly/absolute limits.
	agent := model.AgentConfig{}
	if getAgentErr := database.DB.Where("id = ?", ac.AgentID).First(&agent).Error; getAgentErr != nil {
		return false, getAgentErr
	}
	// A disabled owner's agents may not spend: no live role, reject.
	if _, ownerLive, roleErr := model.FindLiveRole(ctx, database.DB, agent.UserId, agent.OrgId); roleErr != nil {
		return false, roleErr
	} else if !ownerLive {
		return true, nil
	}

	limitReached, _, limitErr := agent.HasAgentReachedSpendingLimit(ctx, database.DB)
	if limitErr != nil {
		return false, limitErr
	}
	if limitReached {
		return true, nil
	}

	// Agent spend also counts toward its owner's personal credit limit.
	userLimitErr := model.CheckUserSpendingLimitForOwner(ctx, database.DB, agent.OrgId, agent.UserId, ai.AI_FEATURE_OPENHANDS_AGENT)
	if errors.Is(userLimitErr, creditusage.ErrUserHasReachedCreditLimit) {
		return true, nil
	}
	return false, userLimitErr
}

// LoadSecrets resolves the secrets the sandbox for ac holds: the proxy
// bearer token the request carries, and the agent's Tiga API key. Both the
// agent config and the api_keys row are looked up under ac.OrgID, so a key
// owned by another organization is never loaded (and so never restored into
// a reply). A missing, deleted, or foreign Tiga key is a normal state; any
// other DB failure is returned so the caller fails closed (never proxy
// unscrubbed). Values are never logged.
func (b *Backend) LoadSecrets(ctx context.Context, ac llmproxy.AgentCtx, bearer string) ([]llmproxy.Secret, error) {
	var out []llmproxy.Secret
	add := func(name, value string) {
		s, ok := llmproxy.NewSecret(name, value)
		if !ok {
			if value != "" {
				log.Printf("llmproxy: secret %s not scrubbable; skipping (agent=%s)", name, ac.AgentID)
			}
			return
		}
		out = append(out, s)
	}
	add("PROXY_TOKEN", bearer)

	var cfg model.AgentConfig
	err := database.DB.WithContext(ctx).
		Where("id = ?", ac.AgentID).
		Where("org_id = ?", ac.OrgID).
		Where("user_id = ?", ac.UserID).
		First(&cfg).Error
	if err != nil {
		return nil, fmt.Errorf("load agent: %w", err)
	}
	if cfg.Settings.TigaApiKeyId != "" {
		key, err := cfg.TigaAPIKey(database.DB.WithContext(ctx))
		switch {
		case err == nil:
			add("MURDR_API_KEY", key)
		case errors.Is(err, gorm.ErrRecordNotFound):
			log.Printf("llmproxy: agent api key row missing (agent=%s); not scrubbing it", ac.AgentID)
		default:
			return nil, fmt.Errorf("load agent api key: %w", err)
		}
	}
	// The user secrets of the agent (Customize > Secrets). The USER_ prefix
	// keeps their placeholders apart from the built-in ones above. A secret
	// that cannot be decrypted or scrubbed fails the request: never proxy
	// unscrubbed. The secrets endpoint rejects unscrubbable values, so this
	// is only a backstop.
	userSecrets, failed := cfg.Settings.DecryptedSecrets()
	if len(failed) > 0 {
		return nil, fmt.Errorf("decrypt agent secrets %s", strings.Join(failed, ", "))
	}
	for name, value := range userSecrets {
		s, ok := llmproxy.NewSecret("USER_"+name, value)
		if !ok {
			failed = append(failed, name)
			continue
		}
		out = append(out, s)
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return nil, fmt.Errorf("agent secrets not scrubbable %s", strings.Join(failed, ", "))
	}
	return out, nil
}

// RecordUsage builds a TokenUseTrack from a Usage and hands it to
// ai.TrackTokenUse. Errors are logged, not returned — the request has already
// succeeded from the caller's perspective.
func (b *Backend) RecordUsage(ctx context.Context, ac llmproxy.AgentCtx, u llmproxy.Usage) {
	/* 💂 Validation(s) */
	if ctx == nil {
		log.Println("ctx is nil | backend.go#RecordUsage")
		return
	}
	if ac.OrgID == uuid.Nil {
		log.Println("orgID is nil | backend.go#RecordUsage")
		return
	}

	// A provider that reports its own dollar cost (OpenRouter) is charged from
	// it; there is no price table for its models. Everything else is priced
	// from the token counts.
	var credits int
	if u.CostUSD > 0 {
		credits = ai.CreditsFromUSD(u.CostUSD)
	} else {
		if strings.HasPrefix(u.Model, "openrouter/") {
			log.Printf("llmproxy: OpenRouter usage without a cost (model=%s agent=%s); charging the minimum", u.Model, ac.AgentID)
		}
		credits = ai.CalculateCreditCost(u.Model, u.PromptTokens, u.CompletionTokens)
	}

	if trackErr := ai.TrackTokenUse(ctx, database.DB, model.TokenUseTrack{
		AgentId: uuid.NullUUID{
			UUID:  ac.AgentID,
			Valid: true,
		},
		Model:            u.Model,
		OrgId:            ac.OrgID,
		Feature:          ai.AI_FEATURE_OPENHANDS_AGENT,
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		CreditsUsed:      credits,
	}); trackErr != nil {
		log.Println("problem tracking token use | backend.go#RecordUsage", trackErr)
	}
}
