package proof

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func newKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

func TestVerify(t *testing.T) {
	public, private := newKeys(t)
	_, thief := newKeys(t)
	now := time.Now().Truncate(time.Second)
	request := Request{Method: "POST", URI: "/companies/company-a/actions/update_address",
		Body: []byte(`{"address":"5 New Street"}`), Mandate: "the-mandate"}

	sign := func(key ed25519.PrivateKey, at time.Time) string {
		t.Helper()
		text, err := Sign(request, key, at)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	// custom signs with the right key, but lets the test choose everything else.
	custom := func(method jwt.SigningMethod, key any, typ string, change func(*claims)) string {
		t.Helper()
		c := claims{Method: request.Method, URI: request.URI, Body: hash(request.Body), Mandate: hash([]byte(request.Mandate)),
			RegisteredClaims: jwt.RegisteredClaims{ID: "p-1", IssuedAt: jwt.NewNumericDate(now)}}
		if change != nil {
			change(&c)
		}
		token := jwt.NewWithClaims(method, c)
		token.Header["typ"] = typ
		text, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	eddsa := jwt.SigningMethodEdDSA
	same := func(*Request) {}

	tests := []struct {
		name   string
		proof  string
		change func(*Request) // the request that arrives
		want   error
	}{
		{"valid", sign(private, now), same, nil},
		{"valid, one minute old", sign(private, now.Add(-MaxAge)), same, nil},
		{"too old", sign(private, now.Add(-MaxAge-time.Second)), same, ErrTime},
		{"from the future", sign(private, now.Add(MaxAge+time.Second)), same, ErrTime},
		{"no proof", "", same, ErrNotSigned},
		{"not a token", "hello", same, ErrNotSigned},
		{"key of a thief", sign(thief, now), same, ErrNotSigned},
		{"algorithm none", custom(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, tokenType, nil), same, ErrNotSigned},
		{"public key as a shared secret", custom(jwt.SigningMethodHS256, []byte(public), tokenType, nil), same, ErrNotSigned},
		{"another type of token", custom(eddsa, private, "JWT", nil), same, ErrNotSigned},
		{"no id", custom(eddsa, private, tokenType, func(c *claims) { c.ID = "" }), same, ErrNotSigned},
		{"long id", custom(eddsa, private, tokenType, func(c *claims) { c.ID = strings.Repeat("a", maxID+1) }), same, ErrNotSigned},
		{"no time", custom(eddsa, private, tokenType, func(c *claims) { c.IssuedAt = nil }), same, ErrNotSigned},
		{"another method", sign(private, now), func(r *Request) { r.Method = "GET" }, ErrOther},
		{"another action", sign(private, now), func(r *Request) { r.URI = "/companies/company-a/actions/cancel_policy" }, ErrOther},
		{"another address", sign(private, now), func(r *Request) { r.Body = []byte(`{"address":"9 Thief Road"}`) }, ErrOther},
		{"another mandate", sign(private, now), func(r *Request) { r.Mandate = "wider-mandate" }, ErrOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arrived := request
			tt.change(&arrived)
			id, until, err := Verify(tt.proof, arrived, public, now)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if tt.want == nil && (id == "" || until.Before(now)) {
				t.Errorf("id = %q, until = %v", id, until)
			}
			if tt.want != nil && id != "" {
				t.Errorf("a rejected proof returned the id %q", id)
			}
		})
	}
}

// A key of the wrong size must be a no, and must not stop the program.
func TestWrongKeySize(t *testing.T) {
	_, private := newKeys(t)
	text, err := Sign(Request{}, private, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Verify(text, Request{}, nil, time.Now()); !errors.Is(err, ErrNotSigned) {
		t.Errorf("no public key: error = %v", err)
	}
	if _, err := Sign(Request{}, private[:5], time.Now()); err == nil {
		t.Error("signed with a short key")
	}
}
