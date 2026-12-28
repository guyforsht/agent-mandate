package mandate

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestSign(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	m := Mandate{
		ID:        "m-1",
		Person:    "dana",
		Agent:     "agent-1",
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}},
		ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	token, err := Sign(m, privateKey)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}
	header, payload := parts[0], parts[1]
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}

	if !ed25519.Verify(publicKey, []byte(header+"."+payload), signature) {
		t.Error("signature does not match the original token")
	}

	// Change one action in the payload and keep the old signature.
	plain, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	changed := strings.Replace(string(plain), "read_claim", "cancel_policy", 1)
	if changed == string(plain) {
		t.Fatal("payload was not changed, so the next check would prove nothing")
	}
	forged := base64.RawURLEncoding.EncodeToString([]byte(changed))
	if ed25519.Verify(publicKey, []byte(header+"."+forged), signature) {
		t.Error("signature still matches after the payload was changed")
	}
}

func TestSignRejectsInvalidKey(t *testing.T) {
	if _, err := Sign(Mandate{}, nil); err == nil {
		t.Error("Sign with no key returned no error")
	}
}
