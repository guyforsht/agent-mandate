package mandate

import (
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/money"
	"agent-mandate/internal/proof"
)

// Memory is what must be remembered between requests. If it returns an error, the answer is no.
type Memory interface {
	// IsRevoked tells whether a person revoked a mandate.
	IsRevoked(person, id string) (bool, error)
	// UseProof saves the id of a proof until that time. It returns false if it was already saved.
	UseProof(mandateID, proofID string, until time.Time) (bool, error)
}

// Request is one request of an agent, before anything in it is trusted.
type Request struct {
	proof.Request        // what the agent signed, including the mandate
	Proof         string // the signature
	Company       string
	Action        string
	// Meaning comes from our copy of the form, and never from the agent. If it is empty, the answer is no.
	Meaning string
	// Amount is the money in the details, read with our copy of the form. It is nil if there is none.
	Amount *money.Amount
	// Target is to whom or to where the request goes, read in the same way. It is empty if there is none.
	Target string
}

// Check runs every check on one request, in order: the mandate is real and not expired, the
// agent that it names signed this request, it was not revoked, and it allows this action at this
// company, with the meaning that the person agreed to and within their limits, and whether the person knows the target.
// The returned mandate is empty if the token could not be trusted, and holds only the id if
// it expired.
func Check(r Request, key ed25519.PublicKey, memory Memory) (Mandate, Decision) {
	m, err := Verify(r.Mandate, key)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return m, Decision{Reason: "mandate expired"}
	}
	if err != nil {
		return Mandate{}, Decision{Reason: "mandate is not valid"}
	}

	if reason := checkProof(m, r, memory); reason != "" {
		return m, Decision{Reason: reason}
	}

	revoked, err := memory.IsRevoked(m.Person, m.ID)
	if err != nil {
		// We do not know whether it was revoked, so the answer is no.
		return m, Decision{Reason: "cannot check revocation"}
	}
	if revoked {
		return m, Decision{Reason: "mandate revoked"}
	}

	return m, m.decide(r.Company, r.Action, r.Meaning, r.Amount, r.Target)
}

// checkProof makes sure that the agent named in the mandate sent this request, now, for the first
// time. So a copy of the mandate is useless without the agent's private key. It returns the
// reason to deny, or "" if the proof is good. The mandate must already be verified.
func checkProof(m Mandate, r Request, memory Memory) string {
	if len(m.AgentKey) == 0 {
		// Without this, a mandate from before there were agent keys would skip the check.
		return "mandate has no agent key"
	}
	id, until, err := proof.Verify(r.Proof, r.Request, m.AgentKey, time.Now())
	if err != nil {
		return err.Error()
	}
	// Only after the signature: otherwise anyone could fill the memory with ids.
	first, err := memory.UseProof(m.ID, id, until)
	if err != nil {
		return "cannot check whether the proof was used"
	}
	if !first {
		return "the proof was already used"
	}
	return ""
}
