package mandate

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// brokenChecker acts like a revocation store that cannot be read.
type brokenChecker struct{}

func (brokenChecker) IsRevoked(string, string) (bool, error) {
	return false, errors.New("store is down")
}

// fakeChecker holds pairs of person and mandate id that were revoked.
type fakeChecker map[[2]string]bool

func (f fakeChecker) IsRevoked(person, id string) (bool, error) {
	return f[[2]string{person, id}], nil
}

func TestCheck(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	_, strangerKey := newKeys(t)

	active := Mandate{
		ID:        "m-active",
		Person:    "dana",
		Agent:     "agent-1",
		Companies: []string{"company-a", "company-b"},
		Actions:   []string{"read_claim"},
		ExpiresAt: time.Now().Add(time.Hour),
	}
	revoked := active
	revoked.ID = "m-revoked"
	expired := active
	expired.ID = "m-expired"
	expired.ExpiresAt = time.Now().Add(-time.Hour)

	activeToken := signWith(t, jwt.SigningMethodEdDSA, active.toClaims(), privateKey)
	revokedToken := signWith(t, jwt.SigningMethodEdDSA, revoked.toClaims(), privateKey)
	expiredToken := signWith(t, jwt.SigningMethodEdDSA, expired.toClaims(), privateKey)
	strangerToken := signWith(t, jwt.SigningMethodEdDSA, active.toClaims(), strangerKey)
	expiredStrangerToken := signWith(t, jwt.SigningMethodEdDSA, expired.toClaims(), strangerKey)

	list := fakeChecker{
		{"dana", revoked.ID}: true,
		{"yossi", active.ID}: true, // not yossi's mandate, so it must keep working
	}

	tests := []struct {
		name            string
		token           string
		revocations     RevocationChecker
		company, action string
		wantID          string // empty when the token could not be trusted
		want            Decision
	}{
		{"allowed", activeToken, list, "company-a", "read_claim", active.ID, Decision{true, "allowed"}},
		{"revoked at first company", revokedToken, list, "company-a", "read_claim", revoked.ID, Decision{false, "mandate revoked"}},
		{"revoked at second company", revokedToken, list, "company-b", "read_claim", revoked.ID, Decision{false, "mandate revoked"}},
		{"cannot check revocation", activeToken, brokenChecker{}, "company-a", "read_claim", active.ID, Decision{false, "cannot check revocation"}},
		{"expired", expiredToken, list, "company-a", "read_claim", expired.ID, Decision{false, "mandate expired"}},
		// Anyone could have written this id, so it must not get into the log.
		{"expired with a wrong signing key", expiredStrangerToken, list, "company-a", "read_claim", "", Decision{false, "mandate is not valid"}},
		{"changed payload", changeAction(t, activeToken), list, "company-a", "cancel_policy", "", Decision{false, "mandate is not valid"}},
		{"wrong signing key", strangerToken, list, "company-a", "read_claim", "", Decision{false, "mandate is not valid"}},
		{"wrong company", activeToken, list, "company-c", "read_claim", active.ID, Decision{false, "company not allowed"}},
		{"action not allowed", activeToken, list, "company-a", "cancel_policy", active.ID, Decision{false, "action not allowed"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, got := Check(tt.token, publicKey, tt.revocations, tt.company, tt.action)
			if got != tt.want {
				t.Errorf("decision = %+v, want %+v", got, tt.want)
			}
			if m.ID != tt.wantID {
				t.Errorf("mandate id = %q, want %q", m.ID, tt.wantID)
			}
		})
	}
}
