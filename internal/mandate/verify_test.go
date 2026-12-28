package mandate

import (
	"crypto/ed25519"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestVerify(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	_, strangerKey := newKeys(t)
	agentKey, _ := newKeys(t)

	valid := Mandate{
		ID:        "m-1",
		Person:    "dana",
		Agent:     "agent-1",
		AgentKey:  agentKey,
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}, "company-b": {"read_claim": {Ask, "m", nil, nil}}},
		// JWT stores whole seconds, so drop the rest to compare later.
		ExpiresAt: time.Now().Add(time.Hour).Truncate(time.Second),
	}
	expired := valid
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	noExpiry := valid.toClaims()
	noExpiry.ExpiresAt = nil

	validToken := signWith(t, jwt.SigningMethodEdDSA, valid.toClaims(), privateKey)

	tests := []struct {
		name    string
		token   string
		wantErr string // part of the error text; empty means the token is accepted
	}{
		{"valid", validToken, ""},
		{"expired", signWith(t, jwt.SigningMethodEdDSA, expired.toClaims(), privateKey), "token is expired"},
		{"no expiry", signWith(t, jwt.SigningMethodEdDSA, noExpiry, privateKey), "missing required claim"},
		{"changed payload", changeAction(t, validToken), "verification error"},
		{"last character changed", changeLastCharacter(t, validToken), "illegal base64"},
		{"wrong signing key", signWith(t, jwt.SigningMethodEdDSA, valid.toClaims(), strangerKey), "verification error"},
		{"algorithm none", signWith(t, jwt.SigningMethodNone, valid.toClaims(), jwt.UnsafeAllowNoneSignatureType), "signing method none is invalid"},
		// The attacker knows our public key and uses it as a shared secret.
		{"algorithm HS256", signWith(t, jwt.SigningMethodHS256, valid.toClaims(), []byte(publicKey)), "signing method HS256 is invalid"},
		{"not a token", "hello", "malformed"},
		{"empty", "", "malformed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Verify(tt.token, publicKey)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Verify: %v", err)
				}
				if !got.ExpiresAt.Equal(valid.ExpiresAt) {
					t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, valid.ExpiresAt)
				}
				got.ExpiresAt = valid.ExpiresAt
				if !reflect.DeepEqual(got, valid) {
					t.Errorf("mandate = %+v, want %+v", got, valid)
				}
				return
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
			}
			var want Mandate
			if tt.name == "expired" {
				want.ID = valid.ID // only the id, for the log: no person and no permissions
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("rejected token returned %+v, want %+v", got, want)
			}
		})
	}
}

// The same key also signs other texts. Everything here is a perfect mandate, except for the type.
func TestVerifyOnlyMandates(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	m := Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", AgentKey: publicKey,
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}}, ExpiresAt: time.Now().Add(time.Hour)}
	if _, err := Verify(signType(t, "mandate.5", jwt.SigningMethodEdDSA, m.toClaims(), privateKey), publicKey); err != nil {
		t.Fatalf("a mandate: %v", err)
	}
	for _, typ := range []any{"approval.1", "JWT", "mandate.1", "mandate.2", "mandate.3", "mandate.4", "mandate.6", "MANDATE.5", "", nil, 1} {
		got, err := Verify(signType(t, typ, jwt.SigningMethodEdDSA, m.toClaims(), privateKey), publicKey)
		if err == nil || got.ID != "" {
			t.Errorf("type %v: got %+v, %v, want an error", typ, got, err)
		}
	}
}

func newKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return publicKey, privateKey
}

// signWith signs with any algorithm, so that tests can also create bad tokens.
func signWith(t *testing.T, method jwt.SigningMethod, c claims, key any) string {
	t.Helper()
	return signType(t, tokenType, method, c, key)
}

func signType(t *testing.T, typ any, method jwt.SigningMethod, c jwt.Claims, key any) string {
	t.Helper()
	token := jwt.NewWithClaims(method, c)
	token.Header["typ"] = typ
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return signed
}

// changeLastCharacter writes the same signature with other characters. The last character
// holds 2 bits of the signature and 4 unused bits, and this changes an unused one.
func changeLastCharacter(t *testing.T, token string) string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := len(token) - 1
	changed := token[:last] + string(alphabet[strings.IndexByte(alphabet, token[last])^1])

	signature := func(token string) string {
		plain, err := base64.RawURLEncoding.DecodeString(token[strings.LastIndex(token, ".")+1:])
		if err != nil {
			t.Fatalf("decode signature: %v", err)
		}
		return string(plain)
	}
	if signature(changed) != signature(token) {
		t.Fatal("the signature itself was changed")
	}
	return changed
}

// changeAction edits the payload of a token and keeps the old signature.
func changeAction(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	plain, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	changed := strings.Replace(string(plain), "read_claim", "cancel_policy", 1)
	if changed == string(plain) {
		t.Fatal("payload was not changed")
	}
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(changed))
	return strings.Join(parts, ".")
}
