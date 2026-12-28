package main

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/form"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// broker holds what the handlers need to answer requests.
type broker struct {
	publicKey ed25519.PublicKey // checks mandates and approvals. The broker has no key that signs
	authority *link.Client      // knows the revokes, and asks the person
	readers   *person.List      // the companies that may read their alerts, by a secret of their own
	db        *store.Store      // used proofs and the audit log
	audit     *audit.Log
	forms     form.Forms        // what each company offers
	policy    policy.Policy     // the rules in the forms
	companies map[string]string // name to address
	strangers recent            // which stolen mandates the authority heard about
	reports   sync.WaitGroup    // the reports that are on their way, see reportLater
}

// memory is what mandate.Check asks about: the broker remembers used proofs, and the authority knows the revokes.
type memory struct {
	*store.Store
	authority *link.Client
}

func (b *broker) memory() memory { return memory{b.db, b.authority} }

// IsRevoked asks the authority every time, so a revoke works at once. It hides the method of the store with the
// same name, because the database of the broker has no revokes.
func (m memory) IsRevoked(person, id string) (bool, error) {
	revoked, err := m.authority.IsRevoked(person, id)
	if err != nil {
		log.Printf("check revocation: %v", err) // the caller denies, and says only that it could not check
	}
	return revoked, err
}

// noAmountHere is the answer of /verify about a payment. It is not mandate.NoAmount, because that one counts as a sign of an
// attack, see internal/detect, and an agent that asks here did nothing wrong.
const noAmountHere = "a payment depends on the amount, so only a real request can be checked"

// noTargetHere is the same for an action that sends something to someone.
const noTargetHere = "this action depends on the target, so only a real request can be checked"

type verifyRequest struct {
	Mandate string `json:"mandate"`
	Company string `json:"company"`
	Action  string `json:"action"`
}

type verifyResponse struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// handleVerify answers POST /verify: may this mandate do this action at this company?
// The agent signs this request too, so a thief cannot use it to learn what a mandate allows.
// It only answers. For an action that needs approval it says so, and the person is not asked. It gets no details, so
// for a payment, and for an action with a target, it always says no: without the details nobody knows.
func (b *broker) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req verifyRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, web.MaxBodySize)) // all of it, because it is signed
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		const reason = "request is not valid JSON"
		b.logDecision("", "", "", policy.Decision{Reason: reason}, 0)
		web.WriteJSON(w, http.StatusBadRequest, verifyResponse{Reason: reason})
		return
	}

	m, fromMandate := mandate.Check(b.signedRequest(r, body, req.Mandate, req.Company, req.Action), b.publicKey, b.memory())
	switch fromMandate.Reason {
	case mandate.NoAmount:
		fromMandate.Reason = noAmountHere
	case mandate.NoTarget:
		fromMandate.Reason = noTargetHere
	}
	decision := b.logDecision(m.ID, req.Company, req.Action, b.policy.Decide(fromMandate, req.Company, req.Action), 0)
	web.WriteJSON(w, http.StatusOK, verifyResponse{Allowed: decision.Outcome == policy.Allow, Reason: decision.Reason})
}

// logDecision records a decision and returns the one to act on. Every decision must be in the
// log, with the amount if it is a payment. So if anything but a no cannot be saved, the answer becomes no.
func (b *broker) logDecision(mandateID, company, action string, d policy.Decision, amount money.Amount) policy.Decision {
	err := b.audit.About(amount).Decision(mandateID, company, action, d.Outcome, d.Reason)
	if err == nil {
		return d
	}
	log.Printf("log decision: %v", err)
	if d.Outcome != policy.Deny {
		return policy.Decision{Reason: "cannot log the decision"}
	}
	return d
}
