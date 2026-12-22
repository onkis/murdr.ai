package murdrbackend

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"murdr/pkg/database"
	"murdr/pkg/model"

	"github.com/google/uuid"
)

// parseToken verifies HMAC and returns (agentID, nonce).
func parseToken(secret []byte, raw string) (uuid.UUID, []byte, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, model.OpenHandsTokenPrefix) {
		return uuid.Nil, nil, errors.New("missing prefix")
	}
	raw = raw[len(model.OpenHandsTokenPrefix):]

	dot := strings.IndexByte(raw, '.')
	if dot < 0 {
		return uuid.Nil, nil, errors.New("missing signature separator")
	}
	payloadEnc, sigEnc := raw[:dot], raw[dot+1:]

	enc := base64.RawURLEncoding
	payload, err := enc.DecodeString(payloadEnc)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("payload b64: %w", err)
	}
	sig, err := enc.DecodeString(sigEnc)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("sig b64: %w", err)
	}
	if len(payload) < 16+1 {
		return uuid.Nil, nil, errors.New("payload too short")
	}

	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	want := mac.Sum(nil)[:16]
	if !hmac.Equal(sig, want) {
		return uuid.Nil, nil, errors.New("bad signature")
	}

	var agentID uuid.UUID
	copy(agentID[:], payload[:16])
	nonce := make([]byte, len(payload)-16)
	copy(nonce, payload[16:])
	return agentID, nonce, nil
}

// tokenSecret returns the HMAC secret used to sign/verify proxy tokens.
// Requires LLM_PROXY_TOKEN_SECRET to be set to at least 32 bytes.
//
// Note: len(s) is the byte length of the env var. If you generate the secret
// as hex or base64, the 32-byte floor applies to the encoded string — the
// underlying entropy is lower. For full HMAC-SHA256 strength (256 bits),
// generate 32+ raw random bytes directly (e.g. `openssl rand -base64 48` to
// comfortably clear the threshold, or set raw bytes via a secret manager).
func tokenSecret() ([]byte, error) {
	s := os.Getenv("LLM_PROXY_TOKEN_SECRET")
	if len(s) < 32 {
		return nil, errors.New("LLM_PROXY_TOKEN_SECRET unset or <32 bytes")
	}
	return []byte(s), nil
}

// EnsureAgentToken returns the current proxy token for cfg, minting a nonce
// if one isn't persisted yet. No-op for BYOK (APIKey != "").
func EnsureAgentToken(cfg *model.AgentConfig) (string, error) {
	if cfg.Settings.APIKey != "" {
		return "", errors.New("agent is in BYOK mode; no proxy token")
	}
	secret, err := tokenSecret()
	if err != nil {
		return "", err
	}
	// IMPORTANT: nonce lives on cfg.ProxyTokenNonce (top-level column), NOT
	// cfg.Settings.ProxyTokenNonce. Task 1 moved it out of Settings because
	// Settings uses json.Marshal for its JSONB Value(), which strips json:"-".
	if len(cfg.ProxyTokenNonce) == 0 {
		nonce := make([]byte, 8)
		if _, rerr := rand.Read(nonce); rerr != nil {
			return "", fmt.Errorf("mint nonce: %w", rerr)
		}
		cfg.ProxyTokenNonce = nonce
		result := database.DB.Model(cfg).
			Where("org_id = ?", cfg.OrgId).
			Where("user_id = ?", cfg.UserId).
			UpdateColumn("proxy_token_nonce", nonce)
		if result.Error != nil {
			return "", fmt.Errorf("persist nonce: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return "", errors.New("agent no longer belongs to this owner")
		}
	}
	return cfg.DeriveToken(secret), nil
}
