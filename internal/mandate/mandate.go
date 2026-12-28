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
const tokenType = "mandate.5"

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
	// Targets is there if, and only if, the action sends something to someone. The person is asked about a target that is not
	// here. An empty list means that they are always asked, and no list at all means "no".
	Targets []Target `json:"targets,omitzero"` // omitzero keeps an empty list, and omitempty would not
}

// Target is one place or person that the agent may send to, such as an account or an email address. This package does not know
// what the value means, and only compares it.
type Target struct {
	Name  string `json:"name"` // the word of the person for it. The agent never sends a name, because whoever tricked it could choose one
	Value string `json:"value"`
}

// Limit is how much the agent may pay. Alone and Most are for one payment. The totals are for all the payments with this
// mandate together, for this action at this company. Without them, an agent could pay a small amount many times.
type Limit struct {
	Alone      money.Amount `json:"alone,omitempty"`       // up to this the person is not asked. Zero means that they always are
	AloneTotal money.Amount `json:"alone_total,omitempty"` // the same, for everything that the person was not asked about
	Most       money.Amount `json:"most"`                  // more than this is denied, also if the person would say yes
	MostTotal  money.Amount `json:"most_total"`            // the same, for everything together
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
