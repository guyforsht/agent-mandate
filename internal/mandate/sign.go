package mandate

import (
	"crypto/ed25519"
	"errors"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// Sign turns a mandate into a signed JWT. Only the broker holds the private key.
func Sign(m Mandate, key ed25519.PrivateKey) (string, error) {
	// A key of the wrong size would crash the program, so return an error instead.
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("sign mandate: invalid private key size")
	}

	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, m.toClaims())
	token.Header["typ"] = tokenType
	signed, err := token.SignedString(key)
	if err != nil {
		return "", fmt.Errorf("sign mandate: %w", err)
	}
	return signed, nil
}
