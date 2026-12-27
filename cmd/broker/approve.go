package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// waitingResponse is what the agent gets instead of an answer from the company.
type waitingResponse struct {
	Status  string `json:"status"`
	Request string `json:"request"`
}

// askPerson passes the request to the authority, which asks the person. Nothing is sent to the company, and the
// broker does not keep the request: it comes back inside the signed approval.
// The mandate and the details must already be checked.
func (b *broker) askPerson(w http.ResponseWriter, r *http.Request, m mandate.Mandate, signed mandate.Request, before money.Amount) {
	// Also if the agent hangs up. Otherwise it could choose to ask without the facts.
	claim := b.readClaim(context.WithoutCancel(r.Context()), m.Person, signed.Company)
	paid := ""
	if signed.Amount != nil {
		paid = before.String()
	}
	id, err := b.authority.Ask(signed.Request, signed.Proof, claim, paid)
	decision := policy.Decision{Outcome: policy.NeedsApproval, Reason: "waiting for the person, request " + id}
	var notAsked *link.NotAsked
	if errors.As(err, &notAsked) {
		decision = policy.Decision{Reason: notAsked.Reason}
	} else if err != nil {
		log.Printf("ask for approval: %v", err)
		decision = policy.Decision{Reason: "cannot ask the person"}
	}
	// If this line cannot be saved, the agent gets a no. The person may still see the question, but
	// carrying it out needs a log line of its own.
	decision = b.logDecision(m.ID, signed.Company, signed.Action, decision)
	if decision.Outcome != policy.NeedsApproval {
		web.WriteError(w, http.StatusForbidden, decision.Reason)
		b.report(m, signed, decision)
		return
	}
	web.WriteJSON(w, http.StatusAccepted, waitingResponse{Status: "waiting for approval", Request: id})
}

// handleApproval answers POST /approvals: the authority sends the signed yes of a person. Anyone can reach this
// address, also an agent, so only the signature counts. The request that is sent to the company comes from the
// approval, so it is what the person saw.
func (b *broker) handleApproval(w http.ResponseWriter, r *http.Request) {
	var sent link.Approval
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, web.MaxBodySize))
	if err == nil {
		err = json.Unmarshal(body, &sent)
	}
	var a approval.Approval
	if err == nil {
		a, err = approval.Verify(sent.Approval, b.publicKey)
	}
	if err != nil {
		d := b.logDecision("", "", "", policy.Decision{Reason: "approval is not valid"})
		web.WriteError(w, http.StatusForbidden, d.Reason)
		return
	}

	// The person has decided, so finish even if the authority does not wait for the answer.
	ctx := context.WithoutCancel(r.Context())
	decision, content := b.recheck(ctx, a)
	payment := store.Payment{MandateID: a.MandateID, Company: a.Company, Action: a.Action}
	if amount := b.forms.Amount(a.Company, a.Action, []byte(content)); amount != nil {
		payment.Amount = *amount
	}
	// The person approved this payment, and not going over the total that they signed.
	decision, c := b.count(payment, mandate.Limit{MostTotal: a.Total}, decision)
	decision = b.logDecision(a.MandateID, a.Company, a.Action, decision)
	if decision.Outcome != policy.Allow {
		web.WriteError(w, http.StatusForbidden, decision.Reason)
		return
	}

	status := b.send(ctx, w, a.Person, a.Company, a.Action, []byte(content), c.id)
	result, reason := "done", fmt.Sprintf("the company answered %d, request %s", status, a.ID)
	if status == 0 {
		result, reason = "unknown", "no usable answer from the company, request "+a.ID
	} else if status != http.StatusOK {
		result = "failed"
	}
	if err := b.audit.Sent(a.MandateID, a.Company, a.Action, result, reason); err != nil {
		log.Printf("log sent: %v", err)
	}
}

// recheck decides about a request that the person approved. The mandate was checked when the agent asked. What
// can change since then is a revoke, the settings of the broker, and what the person was told. It also returns
// the details to send.
func (b *broker) recheck(ctx context.Context, a approval.Approval) (policy.Decision, string) {
	no := func(reason string) (policy.Decision, string) { return policy.Decision{Reason: reason}, "" }

	// First, so that a copy of an approval can never be used after a fault below. The word "approval" keeps
	// these ids apart from the ids that agents choose for their proofs.
	first, err := b.db.UseProof("approval "+a.MandateID, a.ID, a.ExpiresAt.Add(time.Second))
	if err != nil {
		return no("cannot check whether the approval was used")
	}
	if !first {
		return no("the approval was already used")
	}
	if _, known := b.companies[a.Company]; !known {
		return no("unknown company")
	}
	if b.policy.Rule(a.Company, a.Action) == policy.Deny { // also when it is no longer in the policy
		return no("denied by the policy")
	}
	if a.Meaning != b.forms.Meaning(a.Company, a.Action) { // an approval always has one
		return no(mandate.Changed)
	}
	content, err := b.forms.Check(a.Company, a.Action, []byte(a.Details))
	if err != nil {
		return no(err.Error())
	}
	if b.readClaim(ctx, a.Person, a.Company) != a.Claim {
		return no("the claim status changed after the person was asked")
	}
	// Last, because reading the claim is slow, and the person may revoke in the meantime.
	revoked, err := b.authority.IsRevoked(a.Person, a.MandateID)
	if err != nil {
		log.Printf("check revocation: %v", err)
		return no("cannot check revocation")
	}
	if revoked {
		return no("mandate revoked")
	}
	if !time.Now().Before(a.ExpiresAt) {
		return no("the approval expired")
	}
	return policy.Decision{Outcome: policy.Allow, Reason: "approved by the person, request " + a.ID}, content
}
