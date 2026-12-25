package mandate

import (
	"crypto/ed25519"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// Verify checks the signature and expiry of a token and returns the mandate inside it.
// It does not check the company, the action or revocation.
func Verify(token string, key ed25519.PublicKey) (Mandate, error) {
	// The key is always ours. It is never chosen by anything written in the token.
	useOurKey := func(*jwt.Token) (any, error) { return key, nil }

	var c claims
	_, err := jwt.ParseWithClaims(token, &c, useOurKey,
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Mandate{}, fmt.Errorf("verify mandate: %w", err)
	}

	return Mandate{
		ID:        c.ID,
		Person:    c.Subject,
		Agent:     c.Agent,
		Companies: c.Audience,
		Actions:   c.Actions,
		ExpiresAt: c.ExpiresAt.Time,
	}, nil
}
