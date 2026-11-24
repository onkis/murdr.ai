package util

import (
	"strings"
	"testing"
)

func TestEncryptDecryptStringRoundTrip(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	enc, err := EncryptString("sk-live-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "enc:") || strings.Contains(enc, "sk-live-123") {
		t.Fatalf("not encrypted: %q", enc)
	}
	again, err := EncryptString("sk-live-123")
	if err != nil {
		t.Fatal(err)
	}
	if again == enc {
		t.Error("two encryptions of one value are the same; the nonce is not random")
	}
	got, err := DecryptString(enc)
	if err != nil {
		t.Fatal(err)
	}
	if got != "sk-live-123" {
		t.Errorf("got %q", got)
	}
}

func TestEncryptStringPassThrough(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	for _, in := range []string{"", "enc:already"} {
		out, err := EncryptString(in)
		if err != nil || out != in {
			t.Errorf("EncryptString(%q) = %q, %v; want unchanged", in, out, err)
		}
	}
}

func TestDecryptStringPlainTextPassesThrough(t *testing.T) {
	t.Setenv("AES_SECRET", "")
	got, err := DecryptString("legacy-plain")
	if err != nil || got != "legacy-plain" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestEncryptDecryptStringNeedKey(t *testing.T) {
	t.Setenv("AES_SECRET", "k")
	enc, err := EncryptString("value")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AES_SECRET", "")
	if _, err := EncryptString("value"); err == nil {
		t.Error("EncryptString without AES_SECRET: want error")
	}
	if _, err := DecryptString(enc); err == nil {
		t.Error("DecryptString without AES_SECRET: want error")
	}
	t.Setenv("AES_SECRET", "other-key")
	if _, err := DecryptString(enc); err == nil {
		t.Error("DecryptString with the wrong key: want error")
	}
}
