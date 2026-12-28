package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// handleForward answers POST /companies/{company}/actions/{action}: an agent asks for an
// action, and the broker passes it to the company only if the mandate and the policy allow it.
func (b *broker) handleForward(w http.ResponseWriter, r *http.Request) {
	company, action := r.PathValue("company"), r.PathValue("action")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// Before any check, because the agent decides how slowly the body arrives. Otherwise the
	// mandate could be revoked in the meantime, and the request would still be sent.
	body, bodyErr := io.ReadAll(http.MaxBytesReader(w, r.Body, web.MaxBodySize))
	if bodyErr != nil { // the agent signed all of it, so part of it cannot be checked
		decision := b.logDecision("", company, action, policy.Decision{Reason: "cannot read the request body"}, 0)
		web.WriteError(w, http.StatusBadRequest, decision.Reason)
		return
	}

	signed := b.signedRequest(r, body, token, company, action)
	signed.Amount = b.forms.Amount(company, action, body)
	signed.Target = b.forms.Target(company, action, body)
	m, fromMandate := mandate.Check(signed, b.publicKey, b.memory())
	decision := b.policy.Decide(fromMandate, company, action)
	if _, known := b.companies[company]; fromMandate.Allowed && !known {
		decision = policy.Decision{Reason: "unknown company"}
	}
	status, content := http.StatusForbidden, ""
	if decision.Outcome != policy.Deny {
		var err error
		if content, err = b.forms.Check(company, action, body); err != nil {
			status, decision = http.StatusBadRequest, policy.Decision{Reason: err.Error()}
		}
	}
	payment := store.Payment{MandateID: m.ID, Company: company, Action: action, Alone: decision.Outcome == policy.Allow}
	var limit mandate.Limit // zero denies every payment
	if signed.Amount != nil {
		payment.Amount = *signed.Amount
	}
	if grant := m.Companies[company][action]; grant.Limit != nil {
		limit = *grant.Limit
	}
	decision, c := b.count(payment, limit, decision)
	if decision.Outcome == policy.NeedsApproval {
		b.askPerson(w, r, m, signed, c)
		return
	}
	decision = b.logDecision(m.ID, company, action, decision, payment.Amount)
	if decision.Outcome != policy.Allow {
		web.WriteError(w, status, decision.Reason)
		b.reportLater(m, signed, decision)
		return
	}
	answer := b.send(r.Context(), w, m.Person, company, action, []byte(content), c.id)
	if c.id != 0 {
		b.logSent(m.ID, company, action, answer, "", payment.Amount)
	}
	b.reportLater(m, signed, decision)
}

// signedRequest collects what Check needs.
func (b *broker) signedRequest(r *http.Request, body []byte, token, company, action string) mandate.Request {
	return mandate.Request{
		// RequestURI is the address exactly as it was sent, before Go cleans it.
		Request: proof.Request{Method: r.Method, URI: r.RequestURI, Body: body, Mandate: token},
		Proof:   r.Header.Get(proof.Header),
		Company: company,
		Action:  action,
		Meaning: b.forms.Meaning(company, action),
	}
}

// send asks the company to do the action and passes its answer on to w. It checks nothing: the
// caller must have decided and logged that the action is allowed. It returns the HTTP status
// of the company, or 0 if there was no usable answer.
// payment is what count returned: if the company refuses, it does not count.
func (b *broker) send(ctx context.Context, w http.ResponseWriter, person, company, action string, body []byte, payment int64) int {
	// The customer is the person in the signed mandate. The company never sees the mandate.
	target := b.companies[company] + "/customers/" + url.PathEscape(person) + "/actions/" + url.PathEscape(action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		b.settle(payment, 0)
		web.WriteError(w, http.StatusInternalServerError, "could not ask the company")
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := companyClient.Do(req)
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		b.settle(payment, 0)
		web.WriteError(w, http.StatusBadGateway, "the company did not answer")
		return 0
	}
	defer resp.Body.Close()
	// Go stops the handler if it passes on a number that is not a real status. Then the log would not
	// say what happened to a request that the person approved.
	if resp.StatusCode < 200 || resp.StatusCode > 599 {
		log.Printf("forward to %s: status %d", company, resp.StatusCode)
		b.settle(payment, 0)
		web.WriteError(w, http.StatusBadGateway, "the answer of the company is not valid, so it is not known what happened")
		return 0
	}

	b.settle(payment, resp.StatusCode) // before the answer, so that the agent can try again at once
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	// The status alone does not say whose answer it is: a 202 of the company means that it took the request, and a 202 of
	// the broker means that nothing was sent. Only this line writes the header, so a company cannot use it to look like us.
	w.Header().Set(answeredBy, "company")
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(resp.Body, web.MaxBodySize)); err != nil {
		log.Printf("answer from %s: %v", company, err)
	}
	return resp.StatusCode
}

// answeredBy is a header that is there only if the answer is from the company.
const answeredBy = "Answered-By"

// logSent writes what the company answered. approved is the id of the request if a person approved it.
func (b *broker) logSent(mandateID, company, action string, status int, approved string, amount money.Amount) {
	reason := fmt.Sprintf("the company answered %d", status)
	if status == 0 {
		reason = "no usable answer from the company"
	}
	if approved != "" {
		reason += ", request " + approved
	}
	if err := b.audit.About(amount).Sent(mandateID, company, action, web.Result(status), reason); err != nil {
		log.Printf("log sent: %v", err)
	}
}

// companyClient sends requests to companies.
var companyClient = web.NewClient(5 * time.Second)
