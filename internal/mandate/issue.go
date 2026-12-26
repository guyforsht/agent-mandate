package mandate

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"
)

// MaxLifetime is the longest time a mandate can be valid.
const MaxLifetime = 30 * 24 * time.Hour

// ErrInvalid means that the requested mandate is not acceptable.
var ErrInvalid = errors.New("invalid mandate")

// knownActions are the only actions that a mandate may contain.
var knownActions = []string{"read_claim", "update_address", "cancel_policy"}

// Issue checks a requested mandate, gives it a new random id and signs it.
// The caller must take the person from a verified credential.
func Issue(m Mandate, key ed25519.PrivateKey) (id, token string, err error) {
	if err := m.validate(time.Now()); err != nil {
		return "", "", err
	}
	m.ID = rand.Text()
	token, err = Sign(m, key)
	if err != nil {
		return "", "", err
	}
	return m.ID, token, nil
}

func (m Mandate) validate(now time.Time) error {
	if m.Person == "" {
		return fmt.Errorf("%w: person is missing", ErrInvalid)
	}
	if m.Agent == "" {
		return fmt.Errorf("%w: agent is missing", ErrInvalid)
	}
	if len(m.AgentKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: agent key is missing", ErrInvalid)
	}
	if len(m.Companies) == 0 || slices.Contains(m.Companies, "") {
		return fmt.Errorf("%w: companies are missing", ErrInvalid)
	}
	if len(m.Actions) == 0 {
		return fmt.Errorf("%w: actions are missing", ErrInvalid)
	}
	for _, action := range m.Actions {
		if !slices.Contains(knownActions, action) {
			return fmt.Errorf("%w: unknown action %q", ErrInvalid, action)
		}
	}
	if !m.ExpiresAt.After(now) {
		return fmt.Errorf("%w: expires_at must be in the future", ErrInvalid)
	}
	if m.ExpiresAt.After(now.Add(MaxLifetime)) {
		return fmt.Errorf("%w: expires_at is more than 30 days away", ErrInvalid)
	}
	return nil
}
