// Package proof is how an agent shows that a request is really its own: it signs the request
// with a private key that only this agent has.
//
// The agent's program and the broker both use this package, so there is one definition of what is
// signed. The idea comes from DPoP (RFC 9449), but this is not DPoP: here the body is signed too.
package proof

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// Header is the HTTP header that carries the proof.
	Header = "Agent-Proof"
	// MaxAge is how long a proof can be used, and also how far the two clocks may be apart.
	MaxAge = time.Minute

	tokenType = "agent-proof+jwt" // so that no other signed text can be used as a proof
	maxID     = 64                // the broker saves the id, so it must not be long
)

// Errors that the agent may see. They do not say anything about the mandate.
var (
	ErrNotSigned = errors.New("the request is not signed by the agent's key")
	ErrOther     = errors.New("the proof belongs to another request")
	ErrTime      = errors.New("the proof is too old, or the clock is wrong")
)

// Request is what the agent signs. Changing any part of it makes the proof useless.
type Request struct {
	Method  string
	URI     string // as it is sent, for example /companies/company-a/actions/read_claim
	Body    []byte
	Mandate string
}

// claims holds hashes of the body and the mandate, so a proof is short and leaks neither.
type claims struct {
	Method  string `json:"htm"`
	URI     string `json:"uri"`
	Body    string `json:"body"`
	Mandate string `json:"ath"`
	jwt.RegisteredClaims
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Sign makes a proof for one request. It can be used once.
func Sign(r Request, key ed25519.PrivateKey, now time.Time) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("sign request: invalid private key size")
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		Method: r.Method, URI: r.URI, Body: hash(r.Body), Mandate: hash([]byte(r.Mandate)),
		RegisteredClaims: jwt.RegisteredClaims{ID: rand.Text(), IssuedAt: jwt.NewNumericDate(now)},
	})
	token.Header["typ"] = tokenType
	signed, err := token.SignedString(key)
	if err != nil {
		return "", fmt.Errorf("sign request: %w", err)
	}
	return signed, nil
}

// Verify checks that key signed exactly this request, a short time ago. The key must come from the
// verified mandate, never from the proof: a thief can sign with a key of their own.
//
// It cannot know whether the proof was used before. The caller must save the id until the time
// that is returned, and refuse the same id until then.
func Verify(proof string, r Request, key ed25519.PublicKey, now time.Time) (id string, until time.Time, err error) {
	var c claims
	token, err := jwt.ParseWithClaims(proof, &c, func(*jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithStrictDecoding(),
		jwt.WithoutClaimsValidation(), // the time is checked below
	)
	if err != nil || token.Header["typ"] != tokenType || c.ID == "" || len(c.ID) > maxID || c.IssuedAt == nil {
		return "", time.Time{}, ErrNotSigned
	}
	if c.Method != r.Method || c.URI != r.URI || c.Body != hash(r.Body) || c.Mandate != hash([]byte(r.Mandate)) {
		return "", time.Time{}, ErrOther
	}
	if age := now.Sub(c.IssuedAt.Time); age > MaxAge || age < -MaxAge {
		return "", time.Time{}, ErrTime
	}
	return c.ID, c.IssuedAt.Add(MaxAge), nil
}
