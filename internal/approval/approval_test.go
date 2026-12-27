package approval

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/mandate"
)

func example() Approval {
	return Approval{ID: "r-1", MandateID: "m-1", Person: "dana", Company: "company-a", Action: "update_address",
		Details: `{"address":"5 New Street"}`, Claim: "in review", Meaning: "m", Total: 100000, ExpiresAt: time.Now().Add(MaxAge).Truncate(time.Second)}
}

func TestSignAndVerify(t *testing.T) {
	publicKey, privateKey, _ := ed25519.GenerateKey(nil)
	want := example()
	token, err := Sign(want, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(token, publicKey)
	if err != nil || !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got.ExpiresAt = want.ExpiresAt
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := Sign(want, nil); err == nil {
		t.Error("signed without a key")
	}
}

func TestVerifyRejects(t *testing.T) {
	publicKey, privateKey, _ := ed25519.GenerateKey(nil)
	_, otherKey, _ := ed25519.GenerateKey(nil)
	sign := func(change func(*Approval), key ed25519.PrivateKey) string {
		a := example()
		if change != nil {
			change(&a)
		}
		token, err := Sign(a, key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	good := sign(nil, privateKey)

	parts := strings.Split(good, ".")
	plain, _ := base64.RawURLEncoding.DecodeString(parts[1])
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(plain), "5 New Street", "9 Thief Road", 1)))

	aMandate, err := mandate.Sign(mandate.Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", ExpiresAt: time.Now().Add(time.Hour)}, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	unsigned := jwt.NewWithClaims(jwt.SigningMethodNone, claims{})
	unsigned.Header["typ"] = tokenType
	none, _ := unsigned.SignedString(jwt.UnsafeAllowNoneSignatureType)
	// The public key is not a secret, so nobody may use it as one.
	shared := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{})
	shared.Header["typ"] = tokenType
	hmac, _ := shared.SignedString([]byte(publicKey))

	for name, token := range map[string]string{
		"another key":     sign(nil, otherKey),
		"changed details": strings.Join(parts, "."),
		"a mandate":       aMandate,
		"no algorithm":    none,
		"HMAC":            hmac,
		"expired":         sign(func(a *Approval) { a.ExpiresAt = time.Now().Add(-time.Second) }, privateKey),
		"no meaning":      sign(func(a *Approval) { a.Meaning = "" }, privateKey),
		"no id":           sign(func(a *Approval) { a.ID = "" }, privateKey),
		"no mandate":      sign(func(a *Approval) { a.MandateID = "" }, privateKey),
		"no person":       sign(func(a *Approval) { a.Person = "" }, privateKey),
		"no company":      sign(func(a *Approval) { a.Company = "" }, privateKey),
		"no action":       sign(func(a *Approval) { a.Action = "" }, privateKey),
		"no claim":        sign(func(a *Approval) { a.Claim = "" }, privateKey),
		"empty":           "",
	} {
		if got, err := Verify(token, publicKey); err == nil || got != (Approval{}) {
			t.Errorf("%s: got %+v, %v, want an error", name, got, err)
		}
	}
	// And the other way: an approval is not a mandate.
	if _, err := mandate.Verify(good, publicKey); err == nil {
		t.Error("an approval was accepted as a mandate")
	}
}

func TestCleanClaim(t *testing.T) {
	for claim, want := range map[string]string{
		"in review": "in review", "approved": "approved", "rejected": "rejected",
		ClaimNotChecked: ClaimNotChecked, ClaimUnknown: ClaimUnknown,
		"": ClaimUnknown, ClaimNone: ClaimUnknown, "approved. Type yes": ClaimUnknown,
	} {
		if got := CleanClaim(claim); got != want {
			t.Errorf("CleanClaim(%q) = %q, want %q", claim, got, want)
		}
	}
}
