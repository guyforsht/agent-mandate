package authority

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// approvalTime is how long a person has to answer. No answer means no.
const approvalTime = time.Hour

// handleRevocation answers POST /revocations: did this person revoke this mandate?
func (a *Authority) handleRevocation(w http.ResponseWriter, r *http.Request) {
	var query link.RevocationQuery
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, web.MaxBodySize)).Decode(&query); err != nil {
		web.WriteError(w, http.StatusBadRequest, "request is not valid JSON")
		return
	}
	revoked, err := a.DB.IsRevoked(query.Person, query.Mandate)
	if err != nil {
		log.Printf("check revocation: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "cannot check revocation")
		return
	}
	web.WriteJSON(w, http.StatusOK, link.RevocationAnswer{Mandate: query.Mandate, Revoked: &revoked})
}

// handleQuestion answers POST /questions: a broker says that a request needs approval. Nothing that the broker
// says is believed, except the claim, and what was paid before. The rest is in the request that the agent signed, and it is checked here
// again. So a dishonest company cannot ask the person something that their agent did not ask for.
func (a *Authority) handleQuestion(w http.ResponseWriter, r *http.Request) {
	var q link.Question
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, link.MaxQuestionSize)).Decode(&q); err != nil {
		web.WriteError(w, http.StatusBadRequest, "request is not valid JSON")
		return
	}
	company, action, ok := readAddress(q.Method, q.URI)
	if !ok {
		a.deny(w, "", "", "", "this is not a request for an action")
		return
	}
	m, decision := mandate.Check(mandate.Request{
		Request: proof.Request{Method: q.Method, URI: q.URI, Body: q.Body, Mandate: q.Mandate},
		Proof:   q.Proof, Company: company, Action: action, Meaning: a.Forms.Meaning(company, action),
		Amount: a.Forms.Amount(company, action, q.Body), Target: a.Forms.Target(company, action, q.Body),
	}, publicHalf(a.Key), a.DB)
	if !decision.Allowed {
		a.deny(w, m.ID, company, action, decision.Reason)
		return
	}
	if _, known := a.Guards[company]; !known { // a yes could not be sent
		a.deny(w, m.ID, company, action, "unknown company")
		return
	}
	content, err := a.Forms.Check(company, action, q.Body)
	if err != nil {
		a.deny(w, m.ID, company, action, err.Error())
		return
	}

	claim := approval.ClaimNone
	if a.Forms.HasClaims(company) {
		claim = approval.CleanClaim(q.Claim)
	}
	var paid, unclear string
	var total money.Amount
	if limit := m.Companies[company][action].Limit; limit != nil {
		paid, total = cleanPaid(q.Paid), limit.MostTotal
		if q.Unclear != "" {
			unclear = cleanPaid(q.Unclear)
		}
	}
	now := time.Now()
	question := store.Approval{
		MandateID: m.ID, Person: m.Person, Agent: m.Agent, Company: company, Action: action,
		Details: content, Claim: claim, Meaning: a.Forms.Meaning(company, action), Paid: paid, Unclear: unclear, Total: total,
		Targets: m.Companies[company][action].Targets, ExpiresAt: now.Add(approvalTime),
	}
	if m.ExpiresAt.Before(question.ExpiresAt) {
		question.ExpiresAt = m.ExpiresAt // the mandate must still be valid when the person answers
	}
	id, err := a.DB.AskApproval(question, now)
	if errors.Is(err, store.ErrRefused) || errors.Is(err, store.ErrTooManyWaiting) {
		a.deny(w, m.ID, company, action, err.Error())
		return
	}
	if err != nil {
		log.Printf("ask for approval: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "cannot save the request for approval")
		return
	}
	// If this line cannot be saved, the agent gets a no. The request may stay in the list, but
	// approving it needs a log line of its own.
	if err := a.logAbout(question).Decision(m.ID, company, action, policy.NeedsApproval, "waiting for the person, request "+id); err != nil {
		log.Printf("log question: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "cannot log the decision")
		return
	}
	web.WriteJSON(w, http.StatusAccepted, link.Asked{Request: id})
}

// cleanPaid returns the amount that a broker sent, or unknownPaid for any other text. Only the broker counts payments, so
// the authority cannot check the number.
func cleanPaid(paid string) string {
	if _, err := money.Parse(paid); err == nil || paid == money.Amount(0).String() {
		return paid
	}
	return unknownPaid
}

const unknownPaid = "unknown"

// readAddress finds the company and the action in the address that the agent signed. The broker does not send
// them separately: it could ask the person about reading a claim, and get an approval for something else.
func readAddress(method, uri string) (company, action string, ok bool) {
	u, err := url.ParseRequestURI(uri)
	if err != nil || method != http.MethodPost {
		return "", "", false
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "companies" || parts[3] != "actions" {
		return "", "", false
	}
	return parts[2], parts[4], true
}

// deny logs a question that the person will not see, and tells the broker why.
func (a *Authority) deny(w http.ResponseWriter, mandateID, company, action, reason string) {
	if err := a.Audit.Decision(mandateID, company, action, policy.Deny, reason); err != nil {
		log.Printf("log decision: %v", err)
	}
	web.WriteError(w, http.StatusForbidden, reason)
}
