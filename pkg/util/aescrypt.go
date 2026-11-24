package util

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// encryptedPrefix marks a value that EncryptString produced.
const encryptedPrefix = "enc:"

// aesGCM builds the AES-256-GCM cipher from $AES_SECRET.
// The key is zero-padded or truncated to 32 bytes, as the stored values expect.
func aesGCM() (cipher.AEAD, error) {
	key := os.Getenv("AES_SECRET")
	if key == "" {
		return nil, errors.New("AES_SECRET environment variable not set")
	}
	keyBytes := make([]byte, 32)
	copy(keyBytes, []byte(key))
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", err)
	}
	return gcm, nil
}

// IsEncryptedString reports whether s has the EncryptString prefix.
func IsEncryptedString(s string) bool {
	return strings.HasPrefix(s, encryptedPrefix)
}

// EncryptString encrypts plain with AES-256-GCM and returns
// "enc:" + base64(nonce||ciphertext). An empty value stays empty, and a value
// that is already encrypted is returned unchanged.
func EncryptString(plain string) (string, error) {
	if plain == "" || IsEncryptedString(plain) {
		return plain, nil
	}
	gcm, err := aesGCM()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("failed to generate nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return encryptedPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptString reverses EncryptString. A value without the "enc:" prefix is
// plain text from before encryption and is returned as-is.
func DecryptString(s string) (string, error) {
	if !IsEncryptedString(s) {
		return s, nil
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, encryptedPrefix))
	if err != nil {
		return "", fmt.Errorf("failed to decode encrypted value: %w", err)
	}
	gcm, err := aesGCM()
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("failed to decrypt value: %w", err)
	}
	return string(plaintext), nil
}
