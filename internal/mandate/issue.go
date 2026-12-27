package mandate

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"time"
)

// MaxLifetime is the longest time a mandate can be valid.
const MaxLifetime = 30 * 24 * time.Hour

// ErrInvalid means that the requested mandate is not acceptable.
var ErrInvalid = errors.New("invalid mandate")

// Issue checks a requested mandate, gives it a new random id and signs it.
// The caller must take the person from a verified credential, and compare every action with the form of the company:
// this package does not know which actions exist, and what they mean.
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
	if len(m.Companies) == 0 {
		return fmt.Errorf("%w: companies are missing", ErrInvalid)
	}
	for company, actions := range m.Companies {
		if company == "" {
			return fmt.Errorf("%w: a company has no name", ErrInvalid)
		}
		if len(actions) == 0 {
			return fmt.Errorf("%w: actions are missing at %q", ErrInvalid, company)
		}
		for action, grant := range actions {
			if action == "" {
				return fmt.Errorf("%w: an action has no name at %q", ErrInvalid, company)
			}
			if grant.Rule != Allow && grant.Rule != Ask {
				return fmt.Errorf("%w: unknown rule %q for %q", ErrInvalid, grant.Rule, action)
			}
			if grant.Meaning == "" {
				return fmt.Errorf("%w: the meaning of %q is missing", ErrInvalid, action)
			}
			if l := grant.Limit; l != nil {
				if l.Alone < 0 || l.Most <= 0 || l.Alone > l.Most {
					return fmt.Errorf("%w: the limits of %q do not make sense", ErrInvalid, action)
				}
				if l.AloneTotal < l.Alone || l.MostTotal < l.Most || l.AloneTotal > l.MostTotal {
					return fmt.Errorf("%w: the totals of %q are missing or too small", ErrInvalid, action)
				}
				if (grant.Rule == Allow) != (l.Alone > 0) || (l.Alone > 0) != (l.AloneTotal > 0) {
					return fmt.Errorf("%w: the rule of %q and its limit do not say the same", ErrInvalid, action)
				}
			}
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
