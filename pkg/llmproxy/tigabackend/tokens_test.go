package tigabackend

import (
	"bytes"
	"context"
	"encoding/hex"
	"strings"
	"testing"

	"tiga-bot/pkg/model"

	"github.com/google/uuid"
)

func TestDeriveAndParseToken_Roundtrip(t *testing.T) {
	secret := bytes.Repeat([]byte{0xAB}, 32)
	agentID := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	nonce, _ := hex.DecodeString("0011223344556677")

	cfg := &model.AgentConfig{ID: agentID, ProxyTokenNonce: nonce}
	tok := cfg.DeriveToken(secret)
	if !hasPrefix(tok, model.OpenHandsTokenPrefix) {
		t.Fatalf("token missing prefix: %q", tok)
	}

	gotAgent, gotNonce, err := parseToken(secret, tok)
	if err != nil {
		t.Fatalf("parseToken: %v", err)
	}
	if gotAgent != agentID {
		t.Errorf("agent mismatch: got %v want %v", gotAgent, agentID)
	}
	if !bytes.Equal(gotNonce, nonce) {
		t.Errorf("nonce mismatch: got %x want %x", gotNonce, nonce)
	}
}

func TestParseToken_MutatedPayloadFails(t *testing.T) {
	secret := bytes.Repeat([]byte{0x01}, 32)
	agentID := uuid.New()
	nonce := []byte("abcdefgh")
	cfg := &model.AgentConfig{ID: agentID, ProxyTokenNonce: nonce}
	tok := cfg.DeriveToken(secret)

	mutated := []byte(tok)
	mutated[len(model.OpenHandsTokenPrefix)] ^= 0x01

	if _, _, err := parseToken(secret, string(mutated)); err == nil {
		t.Fatal("expected parseToken to reject mutated token")
	}
}

func TestParseToken_WrongSecretFails(t *testing.T) {
	s1 := bytes.Repeat([]byte{0x01}, 32)
	s2 := bytes.Repeat([]byte{0x02}, 32)
	cfg := &model.AgentConfig{ID: uuid.New(), ProxyTokenNonce: []byte("abcdefgh")}
	tok := cfg.DeriveToken(s1)

	if _, _, err := parseToken(s2, tok); err == nil {
		t.Fatal("expected parseToken to reject token signed with different secret")
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func TestParseToken_EmptyStringFails(t *testing.T) {
	secret := bytes.Repeat([]byte{0x05}, 32)
	if _, _, err := parseToken(secret, ""); err == nil {
		t.Fatal("expected error on empty token")
	}
}

func TestParseToken_MissingDotFails(t *testing.T) {
	secret := bytes.Repeat([]byte{0x05}, 32)
	if _, _, err := parseToken(secret, "tgp_live_abcdef"); err == nil {
		t.Fatal("expected error when signature separator missing")
	}
}

func TestParseToken_BadBase64PayloadFails(t *testing.T) {
	secret := bytes.Repeat([]byte{0x05}, 32)
	if _, _, err := parseToken(secret, "tgp_live_!!!.abc"); err == nil {
		t.Fatal("expected error on malformed payload base64")
	}
}

func TestParseToken_MissingPrefixFails(t *testing.T) {
	secret := bytes.Repeat([]byte{0x05}, 32)
	if _, _, err := parseToken(secret, "not_a_token.xyz"); err == nil {
		t.Fatal("expected error when prefix missing")
	}
}

// --- Authenticate fails fast, before any DB access, on unusable bearers ---

func TestAuthenticate_EmptyBearer_MissingAPIKey(t *testing.T) {
	t.Setenv("LLM_PROXY_TOKEN_SECRET", string(bytes.Repeat([]byte{0x05}, 32)))
	_, err := New().Authenticate(context.Background(), "")
	if err == nil || err.Error() != "missing api key" {
		t.Fatalf("err: got %v want 'missing api key'", err)
	}
}

func TestAuthenticate_MalformedToken_RejectedWithoutDB(t *testing.T) {
	t.Setenv("LLM_PROXY_TOKEN_SECRET", string(bytes.Repeat([]byte{0x05}, 32)))
	_, err := New().Authenticate(context.Background(), "not_a_token")
	if err == nil || !strings.HasPrefix(err.Error(), "token: ") {
		t.Fatalf("err: got %v want token parse error", err)
	}
}
