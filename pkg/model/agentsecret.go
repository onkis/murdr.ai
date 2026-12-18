package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"murdr/pkg/util"
	"time"
)

// AgentSecret is one user-entered credential for an agent.
// The value is stored only in encrypted form (util.EncryptString), and the API
// never returns it. Last4 lets the UI identify a value without revealing it.
// The agent receives the plaintext as an env var on the agent process and
// in the managed block of /home/workspace/.env.
type AgentSecret struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	ValueEnc    string    `json:"value_enc"`
	Last4       string    `json:"last4"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// AgentSecretView is the API form of an AgentSecret. It has no value.
type AgentSecretView struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Last4       string    `json:"last4"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const (
	MaxAgentSecrets              = 50
	MaxAgentSecretValueBytes     = 8 << 10
	MaxAgentSecretDescriptionLen = 200
)

var (
	ErrAgentSecretNotFound = errors.New("secret not found")
	ErrAgentSecretValue    = errors.New("secret value is required")

	agentSecretNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

	// reservedAgentSecretNames are env vars that the pi run, the LLM
	// proxy scrubber, or the shell already use. A user secret must not
	// replace them.
	reservedAgentSecretNames = map[string]bool{
		"MURDR_API_KEY": true, "MURDR_BASE": true, "MURDR_THREAD_ID": true,
		"TIGA_API_KEY": true, "TIGA_BASE": true, "TIGA_THREAD_ID": true,
		"AGENT_PROMPT": true, "IS_SANDBOX": true, "PROXY_TOKEN": true,
		"PI_MODEL": true, "PI_SESSION_ID": true, "PI_OFFLINE": true, "PI_TELEMETRY": true,
		"PATH": true, "HOME": true, "USER": true, "SHELL": true, "PWD": true,
	}
	// Legacy TIGA_/TIGABOT_/OPENCODE_ prefixes stay reserved alongside MURDR_.
	reservedAgentSecretPrefixes = []string{"MURDR_", "TIGA_", "TIGABOT_", "OPENCODE_", "PI_CODING_AGENT_", "BL_"}
)

// ValidateAgentSecretName reports whether name can be used as a secret name.
func ValidateAgentSecretName(name string) error {
	if !agentSecretNameRe.MatchString(name) {
		return fmt.Errorf("secret name must be UPPER_SNAKE_CASE (A-Z, 0-9, _), start with a letter, and be at most 64 characters")
	}
	if reservedAgentSecretNames[name] {
		return fmt.Errorf("secret name %s is reserved", name)
	}
	for _, p := range reservedAgentSecretPrefixes {
		if strings.HasPrefix(name, p) {
			return fmt.Errorf("secret names starting with %s are reserved", p)
		}
	}
	return nil
}

func validateAgentSecretDescription(desc string) error {
	if len(desc) > MaxAgentSecretDescriptionLen {
		return fmt.Errorf("description must be at most %d characters", MaxAgentSecretDescriptionLen)
	}
	// The description goes into AGENTS.md as one list item.
	if strings.ContainsAny(desc, "\r\n") {
		return errors.New("description must be a single line")
	}
	return nil
}

// secretLast4 returns the last 4 characters of value.
// A short value gets no hint, because 4 characters would reveal most of it.
func secretLast4(value string) string {
	r := []rune(value)
	if len(r) <= 8 {
		return ""
	}
	return string(r[len(r)-4:])
}

// SetSecret creates or replaces the secret name.
// A nil value keeps the current value and changes only the description.
// A new secret requires a value.
func (s *AgentSettings) SetSecret(name, description string, value *string) error {
	if err := ValidateAgentSecretName(name); err != nil {
		return err
	}
	description = strings.TrimSpace(description)
	if err := validateAgentSecretDescription(description); err != nil {
		return err
	}
	idx := -1
	for i := range s.Secrets {
		if s.Secrets[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 && (value == nil || *value == "") {
		return ErrAgentSecretValue
	}
	if idx < 0 && len(s.Secrets) >= MaxAgentSecrets {
		return fmt.Errorf("an agent can have at most %d secrets", MaxAgentSecrets)
	}

	sec := AgentSecret{Name: name}
	if idx >= 0 {
		sec = s.Secrets[idx]
	}
	sec.Description = description
	if value != nil {
		if *value == "" {
			return ErrAgentSecretValue
		}
		if len(*value) > MaxAgentSecretValueBytes {
			return fmt.Errorf("secret value must be at most %d bytes", MaxAgentSecretValueBytes)
		}
		enc, err := util.EncryptString(*value)
		if err != nil {
			return fmt.Errorf("encrypt secret: %w", err)
		}
		// EncryptString passes an "enc:"-prefixed value through unchanged, so
		// such a value would be stored as if it were ciphertext.
		if enc == *value {
			return errors.New(`secret value must not start with "enc:"`)
		}
		sec.ValueEnc = enc
		sec.Last4 = secretLast4(*value)
	}
	sec.UpdatedAt = time.Now()

	if idx >= 0 {
		s.Secrets[idx] = sec
	} else {
		s.Secrets = append(s.Secrets, sec)
	}
	return nil
}

// DeleteSecret removes the secret name and reports whether it existed.
func (s *AgentSettings) DeleteSecret(name string) bool {
	for i := range s.Secrets {
		if s.Secrets[i].Name == name {
			s.Secrets = append(s.Secrets[:i:i], s.Secrets[i+1:]...)
			return true
		}
	}
	return false
}

// SecretViews returns the secrets without their values, for the API.
func (s *AgentSettings) SecretViews() []AgentSecretView {
	out := make([]AgentSecretView, 0, len(s.Secrets))
	for _, sec := range s.Secrets {
		out = append(out, AgentSecretView{
			Name:        sec.Name,
			Description: sec.Description,
			Last4:       sec.Last4,
			UpdatedAt:   sec.UpdatedAt,
		})
	}
	return out
}

// DecryptedSecrets returns the plaintext of each secret, keyed by name.
// A secret that cannot be decrypted is left out, and its name is in failed.
// Callers decide whether a failure is fatal. A value without the "enc:"
// prefix is a failure too: SetSecret always encrypts, so plaintext means the
// value was stored some other way.
func (s *AgentSettings) DecryptedSecrets() (values map[string]string, failed []string) {
	values = make(map[string]string, len(s.Secrets))
	for _, sec := range s.Secrets {
		if !util.IsEncryptedString(sec.ValueEnc) {
			failed = append(failed, sec.Name)
			continue
		}
		v, err := util.DecryptString(sec.ValueEnc)
		if err != nil || v == "" {
			failed = append(failed, sec.Name)
			continue
		}
		values[sec.Name] = v
	}
	return values, failed
}
