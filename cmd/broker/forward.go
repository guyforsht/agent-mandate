package main

import (
	"bytes"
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

	m, decision := mandate.Check(token, b.publicKey, b.db, company, action)
	address, known := b.companies[company]
	if decision.Allowed && !known {
		decision = mandate.Decision{Reason: "unknown company"}
	}
	decision = b.logDecision(m.ID, company, action, decision)
	if !decision.Allowed {
		writeJSON(w, http.StatusForbidden, errorResponse{decision.Reason})
		return
	}

	// Details of the action, such as a new address. The broker does not read them.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodySize))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{"cannot read the request body"})
		return
	}

	// The customer is the person in the signed mandate. The company never sees the mandate.
	target := address + "/customers/" + url.PathEscape(m.Person) + "/actions/" + url.PathEscape(action)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		log.Printf("forward to %s: %v", company, err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not ask the company"})
		return
	}
	req.Header.Set("Content-Type", "application/json")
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
