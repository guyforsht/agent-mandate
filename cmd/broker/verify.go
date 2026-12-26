package main

import (
	"crypto/ed25519"
	"encoding/json"
	"log"
	"net/http"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
)

// maxBodySize is far more than a real request needs.
const maxBodySize = 64 * 1024

// broker holds what the handlers need to answer requests.
type broker struct {
	publicKey  ed25519.PublicKey  // checks mandates
	privateKey ed25519.PrivateKey // signs mandates, and never leaves the broker
	people     *person.List
	db         *store.Store // revokes and the audit log
	audit      *audit.Log
	policy     policy.Policy
	companies  map[string]string // name to address
}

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
// It only answers. For an action that needs approval it says so, and the person is not asked.
func (b *broker) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req verifyRequest
	body := http.MaxBytesReader(w, r.Body, maxBodySize)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		const reason = "request is not valid JSON"
		b.logDecision("", "", "", policy.Decision{Reason: reason})
		writeJSON(w, http.StatusBadRequest, verifyResponse{Reason: reason})
		return
	}

	m, fromMandate := mandate.Check(req.Mandate, b.publicKey, b.db, req.Company, req.Action)
	decision := b.logDecision(m.ID, req.Company, req.Action, b.policy.Decide(fromMandate, req.Action))
	writeJSON(w, http.StatusOK, verifyResponse{Allowed: decision.Outcome == policy.Allow, Reason: decision.Reason})
}

// logDecision records a decision and returns the one to act on. Every decision must be in the
// log, so if anything but a no cannot be saved, the answer becomes no.
func (b *broker) logDecision(mandateID, company, action string, d policy.Decision) policy.Decision {
	err := b.audit.Decision(mandateID, company, action, d.Outcome, d.Reason)
	if err == nil {
		return d
	}
	log.Printf("log decision: %v", err)
	if d.Outcome != policy.Deny {
		return policy.Decision{Reason: "cannot log the decision"}
	}
	return d
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}
