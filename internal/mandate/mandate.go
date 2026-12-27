// Package mandate holds the limited permission that a person gives to an agent.
package mandate

import (
	"crypto/ed25519"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/money"
)

// tokenType is in the header of every mandate, so that no other text that we sign can be used as a
// mandate. The number changes when an old mandate must stop working.
const tokenType = "mandate.3"

// issuer is in every mandate. The name is from the time when the broker signed them.
const issuer = "agent-mandate-broker"

// Mandate is a limited permission that a person gives to one agent.
type Mandate struct {
	ID        string            // unique id, used for revocation
	Person    string            // who gave the permission
	Agent     string            // which agent received it
	AgentKey  ed25519.PublicKey // the agent must sign every request with the private half
	Companies Companies         // what is allowed at each company; anything not listed is denied
	ExpiresAt time.Time         // when it stops being valid
}

// Rule is what the person agreed to for one action at one company. An empty Rule means "no".
type Rule string

const (
	Allow Rule = "allow" // the agent may do it alone
	Ask   Rule = "ask"   // the person is asked every time
)

// Grant is what the person agreed to for one action at one company.
type Grant struct {
	Rule Rule `json:"rule"` // the choice of the person, which may be stricter than the rule of the company
	// Meaning is a fingerprint of the text that the person read before they agreed, see form.Action. If the company
	// changes what the action means, the fingerprint is different and the agent needs a new mandate.
	Meaning string `json:"meaning"`
	// Limit is there if, and only if, the action has an amount of money.
	Limit *Limit `json:"limit,omitempty"`
}

// Limit is how much one request may cost. It does not count requests: ten payments that are under the limit all pass.
type Limit struct {
	Alone money.Amount `json:"alone,omitempty"` // up to this the person is not asked. Zero means that they always are
	Most  money.Amount `json:"most"`            // more than this is denied, also if the person would say yes
}

// Companies holds what the person agreed to for each action at each company.
type Companies map[string]map[string]Grant

// claims is the content of the JWT: the standard claims plus our own.
type claims struct {
	Agent     string    `json:"agent"`
	Companies Companies `json:"companies"`
	// Names the agent's key. It is nil in a mandate from before there were agent keys.
	Confirm *confirmation `json:"cnf,omitempty"`
	jwt.RegisteredClaims
}

// toClaims maps a mandate to the claims that will be written in the JWT.
func (m Mandate) toClaims() claims {
	return claims{
		Agent:     m.Agent,
		Companies: m.Companies,
		Confirm:   confirm(m.AgentKey),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			ID:        m.ID,
			Subject:   m.Person,
			ExpiresAt: jwt.NewNumericDate(m.ExpiresAt),
		},
	}
}
