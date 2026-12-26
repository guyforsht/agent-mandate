// Package mandate holds the limited permission that a person gives to an agent.
package mandate

import (
	"crypto/ed25519"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// issuer is the name the broker puts in every mandate it creates.
const issuer = "agent-mandate-broker"

// Mandate is a limited permission that a person gives to one agent.
type Mandate struct {
	ID        string            // unique id, used for revocation
	Person    string            // who gave the permission
	Agent     string            // which agent received it
	AgentKey  ed25519.PublicKey // the agent must sign every request with the private half
	Companies []string          // where it is valid
	Actions   []string          // what is allowed; anything not listed is denied
	ExpiresAt time.Time         // when it stops being valid
}

// claims is the content of the JWT: the standard claims plus our own.
type claims struct {
	Agent   string   `json:"agent"`
	Actions []string `json:"actions"`
	// Names the agent's key. It is nil in a mandate from before there were agent keys.
	Confirm *confirmation `json:"cnf,omitempty"`
	jwt.RegisteredClaims
}

// toClaims maps a mandate to the claims that will be written in the JWT.
func (m Mandate) toClaims() claims {
	return claims{
		Agent:   m.Agent,
		Actions: m.Actions,
		Confirm: confirm(m.AgentKey),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			ID:        m.ID,
			Subject:   m.Person,
			Audience:  m.Companies,
			ExpiresAt: jwt.NewNumericDate(m.ExpiresAt),
		},
	}
}
