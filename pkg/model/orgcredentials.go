package model

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	"tiga-bot/pkg/util"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// MaxProviderCredentialBytes is the longest key an admin may save.
const MaxProviderCredentialBytes = 1 << 10

// OrgProviderCredentials are the provider keys a team admin enters on the
// Settings page. The LLM proxy uses the model-provider keys for every model
// call the org's agents make (see
// llmproxy/tigabackend.Backend.ProviderCredentials), and the web search
// endpoint uses the ScrapingBee key (see handlers.HandleWebSearch); there is
// no server-wide fallback.
//
// The AWS keys are for Bedrock, which serves the Claude and Grok models. The
// OpenRouter key is for the openrouter/ models. The ScrapingBee key is for the
// agents' tiga_websearch tool. The secret values are stored only in encrypted
// form (util.EncryptString), and the API returns View, never the values.
type OrgProviderCredentials struct {
	AWSAccessKeyID        string     `json:"aws_access_key_id,omitempty"`
	AWSSecretAccessKeyEnc string     `json:"aws_secret_access_key_enc,omitempty"`
	AWSSecretLast4        string     `json:"aws_secret_last4,omitempty"`
	AWSUpdatedAt          *time.Time `json:"aws_updated_at,omitempty"`

	OpenAIAPIKeyEnc string     `json:"openai_api_key_enc,omitempty"`
	OpenAILast4     string     `json:"openai_last4,omitempty"`
	OpenAIUpdatedAt *time.Time `json:"openai_updated_at,omitempty"`

	OpenRouterAPIKeyEnc string     `json:"openrouter_api_key_enc,omitempty"`
	OpenRouterLast4     string     `json:"openrouter_last4,omitempty"`
	OpenRouterUpdatedAt *time.Time `json:"openrouter_updated_at,omitempty"`

	ScrapingBeeAPIKeyEnc string     `json:"scrapingbee_api_key_enc,omitempty"`
	ScrapingBeeLast4     string     `json:"scrapingbee_last4,omitempty"`
	ScrapingBeeUpdatedAt *time.Time `json:"scrapingbee_updated_at,omitempty"`
}

// OrgProviderCredentialsView is the API form of OrgProviderCredentials. It
// says which keys are set and shows a last-4 hint, and holds no key.
type OrgProviderCredentialsView struct {
	AWS         OrgAWSCredentialsView `json:"aws"`
	OpenAI      OrgAPIKeyView         `json:"openai"`
	OpenRouter  OrgAPIKeyView         `json:"openrouter"`
	ScrapingBee OrgAPIKeyView         `json:"scrapingbee"`
}

type OrgAWSCredentialsView struct {
	Configured       bool       `json:"configured"`
	AccessKeyIDLast4 string     `json:"access_key_id_last4"`
	SecretLast4      string     `json:"secret_last4"`
	UpdatedAt        *time.Time `json:"updated_at"`
}

// OrgAPIKeyView is the view of a provider that takes one API key.
type OrgAPIKeyView struct {
	Configured bool       `json:"configured"`
	Last4      string     `json:"last4"`
	UpdatedAt  *time.Time `json:"updated_at"`
}

// Value Marshal
func (c OrgProviderCredentials) Value() (driver.Value, error) {
	return jsonValue(c)
}

// Scan Unmarshal
func (c *OrgProviderCredentials) Scan(value interface{}) error {
	*c = OrgProviderCredentials{}
	return scanJSON(value, c)
}

// cleanProviderCredential trims value and reports whether it can be a key:
// not empty, one token, and within the size limit.
func cleanProviderCredential(label, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", label)
	}
	if len(value) > MaxProviderCredentialBytes {
		return "", fmt.Errorf("%s must be at most %d bytes", label, MaxProviderCredentialBytes)
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return "", fmt.Errorf("%s must not contain spaces or line breaks", label)
	}
	return value, nil
}

// encryptProviderCredential encrypts a cleaned key for storage.
func encryptProviderCredential(label, value string) (string, error) {
	// EncryptString passes an "enc:"-prefixed value through unchanged, so such
	// a value would be stored as if it were ciphertext.
	if util.IsEncryptedString(value) {
		return "", fmt.Errorf(`%s must not start with "enc:"`, label)
	}
	enc, err := util.EncryptString(value)
	if err != nil {
		return "", fmt.Errorf("encrypt %s: %w", label, err)
	}
	return enc, nil
}

// decryptProviderCredential returns the plaintext of a stored key. A value
// without the "enc:" prefix is an error: the setters always encrypt, so
// plaintext means the value was stored some other way.
func decryptProviderCredential(label, enc string) (string, error) {
	if !util.IsEncryptedString(enc) {
		return "", fmt.Errorf("stored %s is not encrypted", label)
	}
	value, err := util.DecryptString(enc)
	if err != nil {
		return "", fmt.Errorf("decrypt %s: %w", label, err)
	}
	if value == "" {
		return "", fmt.Errorf("stored %s is empty", label)
	}
	return value, nil
}

// SetAWS replaces the AWS key pair. Both parts are required.
func (c *OrgProviderCredentials) SetAWS(accessKeyID, secretAccessKey string) error {
	id, err := cleanProviderCredential("AWS access key ID", accessKeyID)
	if err != nil {
		return err
	}
	secret, err := cleanProviderCredential("AWS secret access key", secretAccessKey)
	if err != nil {
		return err
	}
	enc, err := encryptProviderCredential("AWS secret access key", secret)
	if err != nil {
		return err
	}
	now := time.Now()
	c.AWSAccessKeyID = id
	c.AWSSecretAccessKeyEnc = enc
	c.AWSSecretLast4 = secretLast4(secret)
	c.AWSUpdatedAt = &now
	return nil
}

// ClearAWS removes the AWS key pair.
func (c *OrgProviderCredentials) ClearAWS() {
	c.AWSAccessKeyID = ""
	c.AWSSecretAccessKeyEnc = ""
	c.AWSSecretLast4 = ""
	c.AWSUpdatedAt = nil
}

// SetOpenAI replaces the OpenAI API key.
func (c *OrgProviderCredentials) SetOpenAI(apiKey string) error {
	key, err := cleanProviderCredential("OpenAI API key", apiKey)
	if err != nil {
		return err
	}
	enc, err := encryptProviderCredential("OpenAI API key", key)
	if err != nil {
		return err
	}
	now := time.Now()
	c.OpenAIAPIKeyEnc = enc
	c.OpenAILast4 = secretLast4(key)
	c.OpenAIUpdatedAt = &now
	return nil
}

// ClearOpenAI removes the OpenAI API key.
func (c *OrgProviderCredentials) ClearOpenAI() {
	c.OpenAIAPIKeyEnc = ""
	c.OpenAILast4 = ""
	c.OpenAIUpdatedAt = nil
}

// SetOpenRouter replaces the OpenRouter API key.
func (c *OrgProviderCredentials) SetOpenRouter(apiKey string) error {
	key, err := cleanProviderCredential("OpenRouter API key", apiKey)
	if err != nil {
		return err
	}
	enc, err := encryptProviderCredential("OpenRouter API key", key)
	if err != nil {
		return err
	}
	now := time.Now()
	c.OpenRouterAPIKeyEnc = enc
	c.OpenRouterLast4 = secretLast4(key)
	c.OpenRouterUpdatedAt = &now
	return nil
}

// ClearOpenRouter removes the OpenRouter API key.
func (c *OrgProviderCredentials) ClearOpenRouter() {
	c.OpenRouterAPIKeyEnc = ""
	c.OpenRouterLast4 = ""
	c.OpenRouterUpdatedAt = nil
}

// SetScrapingBee replaces the ScrapingBee API key.
func (c *OrgProviderCredentials) SetScrapingBee(apiKey string) error {
	key, err := cleanProviderCredential("ScrapingBee API key", apiKey)
	if err != nil {
		return err
	}
	enc, err := encryptProviderCredential("ScrapingBee API key", key)
	if err != nil {
		return err
	}
	now := time.Now()
	c.ScrapingBeeAPIKeyEnc = enc
	c.ScrapingBeeLast4 = secretLast4(key)
	c.ScrapingBeeUpdatedAt = &now
	return nil
}

// ClearScrapingBee removes the ScrapingBee API key.
func (c *OrgProviderCredentials) ClearScrapingBee() {
	c.ScrapingBeeAPIKeyEnc = ""
	c.ScrapingBeeLast4 = ""
	c.ScrapingBeeUpdatedAt = nil
}

func (c OrgProviderCredentials) hasAWS() bool {
	return c.AWSAccessKeyID != "" && c.AWSSecretAccessKeyEnc != ""
}

// DecryptedAWS returns the AWS key pair. ok is false when none is set. An
// error means a pair is set but cannot be read.
func (c OrgProviderCredentials) DecryptedAWS() (accessKeyID, secretAccessKey string, ok bool, err error) {
	if !c.hasAWS() {
		return "", "", false, nil
	}
	secret, err := decryptProviderCredential("AWS secret access key", c.AWSSecretAccessKeyEnc)
	if err != nil {
		return "", "", false, err
	}
	return c.AWSAccessKeyID, secret, true, nil
}

// DecryptedOpenAIKey returns the OpenAI API key. ok is false when none is
// set. An error means a key is set but cannot be read.
func (c OrgProviderCredentials) DecryptedOpenAIKey() (apiKey string, ok bool, err error) {
	if c.OpenAIAPIKeyEnc == "" {
		return "", false, nil
	}
	key, err := decryptProviderCredential("OpenAI API key", c.OpenAIAPIKeyEnc)
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// DecryptedOpenRouterKey returns the OpenRouter API key. ok is false when
// none is set. An error means a key is set but cannot be read.
func (c OrgProviderCredentials) DecryptedOpenRouterKey() (apiKey string, ok bool, err error) {
	if c.OpenRouterAPIKeyEnc == "" {
		return "", false, nil
	}
	key, err := decryptProviderCredential("OpenRouter API key", c.OpenRouterAPIKeyEnc)
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// HasScrapingBeeKey reports whether a ScrapingBee API key is set.
func (c OrgProviderCredentials) HasScrapingBeeKey() bool {
	return c.ScrapingBeeAPIKeyEnc != ""
}

// DecryptedScrapingBeeKey returns the ScrapingBee API key. ok is false when
// none is set. An error means a key is set but cannot be read.
func (c OrgProviderCredentials) DecryptedScrapingBeeKey() (apiKey string, ok bool, err error) {
	if !c.HasScrapingBeeKey() {
		return "", false, nil
	}
	key, err := decryptProviderCredential("ScrapingBee API key", c.ScrapingBeeAPIKeyEnc)
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// View returns the credentials without their values, for the API.
func (c OrgProviderCredentials) View() OrgProviderCredentialsView {
	v := OrgProviderCredentialsView{}
	if c.hasAWS() {
		v.AWS = OrgAWSCredentialsView{
			Configured:       true,
			AccessKeyIDLast4: secretLast4(c.AWSAccessKeyID),
			SecretLast4:      c.AWSSecretLast4,
			UpdatedAt:        c.AWSUpdatedAt,
		}
	}
	if c.OpenAIAPIKeyEnc != "" {
		v.OpenAI = OrgAPIKeyView{
			Configured: true,
			Last4:      c.OpenAILast4,
			UpdatedAt:  c.OpenAIUpdatedAt,
		}
	}
	if c.OpenRouterAPIKeyEnc != "" {
		v.OpenRouter = OrgAPIKeyView{
			Configured: true,
			Last4:      c.OpenRouterLast4,
			UpdatedAt:  c.OpenRouterUpdatedAt,
		}
	}
	if c.HasScrapingBeeKey() {
		v.ScrapingBee = OrgAPIKeyView{
			Configured: true,
			Last4:      c.ScrapingBeeLast4,
			UpdatedAt:  c.ScrapingBeeUpdatedAt,
		}
	}
	return v
}

// LoadOrgProviderCredentials reads only the credentials column of one org.
func LoadOrgProviderCredentials(db *gorm.DB, orgId uuid.UUID) (OrgProviderCredentials, error) {
	org := Org{}
	err := db.Select("provider_credentials").Where("id = ?", orgId).First(&org).Error
	if err != nil {
		return OrgProviderCredentials{}, fmt.Errorf("load org provider credentials: %w", err)
	}
	return org.ProviderCredentials, nil
}

// SaveOrgProviderCredentials writes only the credentials column of one org.
func SaveOrgProviderCredentials(db *gorm.DB, orgId uuid.UUID, c OrgProviderCredentials) error {
	err := db.Model(&Org{}).Where("id = ?", orgId).Update("provider_credentials", c).Error
	if err != nil {
		return fmt.Errorf("save org provider credentials: %w", err)
	}
	return nil
}
