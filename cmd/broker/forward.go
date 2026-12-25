package main

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"

	"agent-mandate/internal/mandate"
)

// handleForward answers POST /companies/{company}/actions/{action}: an agent asks for an
// action, and the broker passes it to the company only if the mandate allows it.
func (b *broker) handleForward(w http.ResponseWriter, r *http.Request) {
	company, action := r.PathValue("company"), r.PathValue("action")
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")

	m, decision := mandate.Check(token, b.publicKey, b.revocations, company, action)
	address, known := b.companies[company]
	if decision.Allowed && !known {
		decision = mandate.Decision{Reason: "unknown company"}
	}
	b.audit.Decision(m.ID, company, action, decision.Allowed, decision.Reason)
	if !decision.Allowed {
		writeJSON(w, http.StatusForbidden, errorResponse{decision.Reason})
		return
	}

	// The customer is the person in the signed mandate. The company never sees the mandate.
	target := address + "/customers/" + url.PathEscape(m.Person) + "/actions/" + url.PathEscape(action)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, nil)
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not ask the company"})
		return
	}
	resp, err := companyClient.Do(req)
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		writeJSON(w, http.StatusBadGateway, errorResponse{"the company did not answer"})
		return
	}
	defer resp.Body.Close()

	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(resp.Body, maxBodySize)); err != nil {
		log.Printf("answer from %s: %v", company, err)
	}
}
