package mandate

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// MaxLifetime is the longest time a mandate can be valid.
const MaxLifetime = 30 * 24 * time.Hour

// MaxTargets is how many targets one action can have, so that a person can read them all in a question.
const MaxTargets = 20

// maxTargetName is the longest name of a target.
const maxTargetName = 40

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
			if err := grant.validateTargets(); err != nil {
				return fmt.Errorf("%w: the targets of %q: %w", ErrInvalid, action, err)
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

// validateTargets checks the list of targets, if there is one. Two equal names would make a question unclear: "landlord" could
// be either of them.
func (g Grant) validateTargets() error {
	if g.Targets == nil {
		return nil
	}
	if len(g.Targets) == 0 && g.Rule == Allow {
		return errors.New("the agent may do it alone, and the list is empty")
	}
	if len(g.Targets) > MaxTargets {
		return fmt.Errorf("there are more than %d", MaxTargets)
	}
	names, values := map[string]bool{}, map[string]bool{}
	for _, t := range g.Targets {
		if !ReadableName(t.Name) || t.Value == "" {
			return fmt.Errorf("each one needs a value, and a name of 1 to %d letters with no hidden characters", maxTargetName)
		}
		name := strings.ToLower(t.Name)
		if names[name] || values[t.Value] {
			return errors.New("a name or a value is there twice")
		}
		names[name], values[t.Value] = true, true
	}
	return nil
}

// ReadableName tells whether a text can be the name of a target: short, and a person sees all of it.
func ReadableName(name string) bool {
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return strings.TrimSpace(name) == name && name != "" && len([]rune(name)) <= maxTargetName
}
