package mandate

import (
	"crypto/ed25519"
	"errors"

	"github.com/golang-jwt/jwt/v5"
)

// RevocationChecker is anything that can tell whether a person revoked a mandate.
type RevocationChecker interface {
	IsRevoked(person, id string) (bool, error)
}

// Check runs every check on one request, in order: the token is real and not expired,
// it was not revoked, and it allows this action at this company.
// The returned mandate is empty if the token could not be trusted, and holds only the id if
// it expired.
func Check(token string, key ed25519.PublicKey, revocations RevocationChecker, company, action string) (Mandate, Decision) {
	m, err := Verify(token, key)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return m, Decision{Reason: "mandate expired"}
	}
	if err != nil {
		return Mandate{}, Decision{Reason: "mandate is not valid"}
	}

	revoked, err := revocations.IsRevoked(m.Person, m.ID)
	if err != nil {
		// We do not know whether it was revoked, so the answer is no.
		return m, Decision{Reason: "cannot check revocation"}
	}
	if revoked {
		return m, Decision{Reason: "mandate revoked"}
	}

	return m, m.decide(company, action)
}
