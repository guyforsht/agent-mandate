package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
)

// handleForward answers POST /companies/{company}/actions/{action}: an agent asks for an
// action, and the broker passes it to the company only if the mandate and the policy allow it.
func (b *broker) handleForward(w http.ResponseWriter, r *http.Request) {
	company, action := r.PathValue("company"), r.PathValue("action")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// Before any check, because the agent decides how slowly the body arrives. Otherwise the
	// mandate could be revoked in the meantime, and the request would still be sent.
	body, bodyErr := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodySize))

	m, fromMandate := mandate.Check(token, b.publicKey, b.db, company, action)
	decision := b.policy.Decide(fromMandate, action)
	if _, known := b.companies[company]; decision.Outcome != policy.Deny && !known {
		decision = policy.Decision{Reason: "unknown company"}
	}
	status, details := http.StatusForbidden, ""
	if decision.Outcome != policy.Deny {
		var err error
		if details, err = checkDetails(action, body); bodyErr != nil {
			err = errors.New("cannot read the request body")
		}
		if err != nil {
			status, decision = http.StatusBadRequest, policy.Decision{Reason: err.Error()}
		}
	}
	if decision.Outcome == policy.NeedsApproval {
		b.askPerson(w, r, m, company, action, details)
		return
	}
	decision = b.logDecision(m.ID, company, action, decision)
	if decision.Outcome != policy.Allow {
		writeJSON(w, status, errorResponse{decision.Reason})
		return
	}
	b.send(r.Context(), w, m.Person, company, action, []byte(details))
}

// send asks the company to do the action and passes its answer on to w. It checks nothing: the
// caller must have decided and logged that the action is allowed. It returns the HTTP status
// of the company, or 0 if there was no usable answer.
func (b *broker) send(ctx context.Context, w http.ResponseWriter, person, company, action string, body []byte) int {
	// The customer is the person in the signed mandate. The company never sees the mandate.
	target := b.companies[company] + "/customers/" + url.PathEscape(person) + "/actions/" + url.PathEscape(action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not ask the company"})
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := companyClient.Do(req)
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		writeJSON(w, http.StatusBadGateway, errorResponse{"the company did not answer"})
		return 0
	}
	defer resp.Body.Close()
	// Go stops the handler if it passes on a number that is not a real status. Then the log would not
	// say what happened to a request that the person approved.
	if resp.StatusCode < 200 || resp.StatusCode > 599 {
		log.Printf("forward to %s: status %d", company, resp.StatusCode)
		writeJSON(w, http.StatusBadGateway, errorResponse{"the answer of the company is not valid, so it is not known what happened"})
		return 0
	}

	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(resp.Body, maxBodySize)); err != nil {
		log.Printf("answer from %s: %v", company, err)
	}
	return resp.StatusCode
}
