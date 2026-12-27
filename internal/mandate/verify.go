package mandate

import (
	"crypto/ed25519"
	"errors"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// Verify checks the signature, the type and the expiry of a token and returns the mandate inside it.
// It does not check the company, the action or revocation.
//
// For an expired token it returns the error and a mandate with only the id, so that the log
// can say which mandate it was. For any other error the mandate is empty.
func Verify(token string, key ed25519.PublicKey) (Mandate, error) {
	// The key is always ours. It is never chosen by anything written in the token.
	useOurKey := func(t *jwt.Token) (any, error) {
		if t.Header["typ"] != tokenType {
			return nil, errors.New("not a mandate") // maybe signed by us, but as something else
		}
		return key, nil
	}

	var c claims
	_, err := jwt.ParseWithClaims(token, &c, useOurKey,
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithStrictDecoding(), // one signature can be written in only one way
	)
	if errors.Is(err, jwt.ErrTokenExpired) {
		// The library checks the signature before the expiry, so this id is really ours.
		return Mandate{ID: c.ID}, fmt.Errorf("verify mandate: %w", err)
	}
	if err != nil {
		return Mandate{}, fmt.Errorf("verify mandate: %w", err)
	}

	return Mandate{
		ID:        c.ID,
		Person:    c.Subject,
		Agent:     c.Agent,
		AgentKey:  c.Confirm.agentKey(),
		Companies: c.Companies,
		ExpiresAt: c.ExpiresAt.Time,
	}, nil
}
