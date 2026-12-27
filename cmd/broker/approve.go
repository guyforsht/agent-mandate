package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

const (
	// approvalTime is how long a person has to answer. No answer means no.
	approvalTime = time.Hour
)

// waitingResponse is what the agent gets instead of an answer from the company.
type waitingResponse struct {
	Status  string `json:"status"`
	Request string `json:"request"`
}

// approvalResponse is one request, as the person sees it.
type approvalResponse struct {
	ID        string    `json:"id"`
	Agent     string    `json:"agent"`
	Company   string    `json:"company"`
	Action    string    `json:"action"`
	Details   string    `json:"details"`
	Claim     string    `json:"claim"` // from the company, see readClaim
	ExpiresAt time.Time `json:"expires_at"`
}

// askPerson keeps the request until the person answers. Nothing is sent to the company.
// The mandate and the details must already be checked.
func (b *broker) askPerson(w http.ResponseWriter, r *http.Request, m mandate.Mandate, company, action, details string) {
	deny := func(reason string) {
		b.logDecision(m.ID, company, action, policy.Decision{Reason: reason})
		web.WriteError(w, http.StatusForbidden, reason)
	}

	now := time.Now()
	expires := now.Add(approvalTime)
	if m.ExpiresAt.Before(expires) {
		expires = m.ExpiresAt // the mandate must still be valid when the person answers
	}
	a := store.Approval{
		MandateID: m.ID, Person: m.Person, Agent: m.Agent,
		Company: company, Action: action, Details: details, ExpiresAt: expires,
	}
	id, err := b.db.FindApproval(a, now)
	if err == nil && id == "" { // a new question, so find out what the person should know
		// Also if the agent hangs up. Otherwise it could choose to ask without the facts.
		a.Claim = b.readClaim(context.WithoutCancel(r.Context()), m.Person, company)
		id, err = b.db.AskApproval(a, now)
	}
	if errors.Is(err, store.ErrRefused) || errors.Is(err, store.ErrTooManyWaiting) {
		deny(err.Error())
		return
	}
	if err != nil {
		log.Printf("ask for approval: %v", err)
		deny("cannot save the request for approval")
		return
	}

	// If this line cannot be saved, the agent gets a no. The request may stay in the list, but
	// approving it needs a log line of its own.
	d := b.logDecision(m.ID, company, action, policy.Decision{Outcome: policy.NeedsApproval, Reason: "waiting for the person, request " + id})
	if d.Outcome != policy.NeedsApproval {
		web.WriteError(w, http.StatusForbidden, d.Reason)
		return
	}
	web.WriteJSON(w, http.StatusAccepted, waitingResponse{Status: "waiting for approval", Request: id})
}

// handleWaiting answers GET /approvals: the requests that wait for this person.
func (b *broker) handleWaiting(w http.ResponseWriter, r *http.Request) {
	name, ok := b.identify(r)
	if !ok {
		b.refuse(w, http.StatusUnauthorized, "list approvals", "", "a valid personal secret is required")
		return
	}
	found, err := b.db.Waiting(name, time.Now())
	if err != nil {
		log.Printf("list approvals: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not read the requests")
		return
	}
	list := []approvalResponse{} // not nil, so that an empty list is [] in JSON
	for _, a := range found {
		list = append(list, approvalResponse{a.ID, a.Agent, a.Company, a.Action, a.Details, a.Claim, a.ExpiresAt})
	}
	web.WriteJSON(w, http.StatusOK, list)
}

// handleRefuse answers POST /approvals/{id}/refuse.
func (b *broker) handleRefuse(w http.ResponseWriter, r *http.Request) {
	a, ok := b.answer(w, r, false)
	if !ok {
		return
	}
	b.logDecision(a.MandateID, a.Company, a.Action, policy.Decision{Reason: "refused by the person, request " + a.ID})
	web.WriteJSON(w, http.StatusOK, map[string]string{"status": "refused"})
}

// handleApprove answers POST /approvals/{id}/approve. The broker sends the request that it
// saved, so the agent cannot change it after the person has seen it.
func (b *broker) handleApprove(w http.ResponseWriter, r *http.Request) {
	// From here on the request can never be approved again, also if something below fails.
	// Otherwise a mistake could carry out the same action twice.
	a, ok := b.answer(w, r, true)
	if !ok {
		return
	}
	// The person has decided, so finish even if they close the program that waits for the answer.
	ctx := context.WithoutCancel(r.Context())
	claim := b.readClaim(ctx, a.Person, a.Company) // slow, so it comes before the other checks
	decision := b.logDecision(a.MandateID, a.Company, a.Action, b.recheck(a, claim, time.Now()))
	if decision.Outcome != policy.Allow {
		web.WriteError(w, http.StatusForbidden, decision.Reason)
		return
	}

	status := b.send(ctx, w, a.Person, a.Company, a.Action, []byte(a.Details))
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

// answer checks who is answering, and closes the request. If it returns false, it has already
// written the response.
func (b *broker) answer(w http.ResponseWriter, r *http.Request, yes bool) (store.Approval, bool) {
	operation := "refuse"
	if yes {
		operation = "approve"
	}
	name, ok := b.identify(r)
	if !ok {
		b.refuse(w, http.StatusUnauthorized, operation, "", "a valid personal secret is required")
		return store.Approval{}, false
	}
	a, err := b.db.Answer(name, r.PathValue("id"), yes, time.Now())
	if errors.Is(err, store.ErrNotWaiting) {
		b.refuse(w, http.StatusNotFound, operation, name, err.Error())
		return store.Approval{}, false
	}
	if err != nil {
		log.Printf("%s: %v", operation, err)
		web.WriteError(w, http.StatusInternalServerError, "could not save the answer")
		return store.Approval{}, false
	}
	return a, true
}

// recheck decides again after the person said yes, because time has passed. The signature and
// the content of the mandate were checked when the agent asked. What can change since then is a
// revoke, the time, the settings of the broker after a restart, and what the person was told.
func (b *broker) recheck(a store.Approval, claim string, now time.Time) policy.Decision {
	if !now.Before(a.ExpiresAt) { // the mandate may have ended while the company was answering
		return policy.Decision{Reason: "the request expired"}
	}
	revoked, err := b.db.IsRevoked(a.Person, a.MandateID)
	if err != nil {
		return policy.Decision{Reason: "cannot check revocation"}
	}
	if revoked {
		return policy.Decision{Reason: "mandate revoked"}
	}
	if _, known := b.companies[a.Company]; !known {
		return policy.Decision{Reason: "unknown company"}
	}
	if b.policy.Rule(a.Company, a.Action) == policy.Deny { // also when it is no longer in the policy
		return policy.Decision{Reason: "denied by the policy"}
	}
	if claim != a.Claim {
		return policy.Decision{Reason: "the claim status changed after the person was asked"}
	}
	return policy.Decision{Outcome: policy.Allow, Reason: "approved by the person, request " + a.ID}
}

// expireEveryMinute writes a deny in the log for each request that nobody answered. A late
// answer is refused even without it.
func (b *broker) expireEveryMinute() {
	for {
		b.expire(time.Now())
		time.Sleep(time.Minute)
	}
}

func (b *broker) expire(now time.Time) {
	list, err := b.db.ExpireWaiting(now)
	if err != nil {
		log.Printf("expire approvals: %v", err)
		return
	}
	for _, a := range list {
		b.logDecision(a.MandateID, a.Company, a.Action, policy.Decision{Reason: "nobody answered in time, request " + a.ID})
	}
}
