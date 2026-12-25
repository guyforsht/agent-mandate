package main

import (
	"crypto/ed25519"
	"encoding/json"
	"log"
	"net/http"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/person"
	"agent-mandate/internal/store"
)

// maxBodySize is far more than a real request needs.
const maxBodySize = 64 * 1024

// broker holds what the handlers need to answer requests.
type broker struct {
	publicKey   ed25519.PublicKey  // checks mandates
	privateKey  ed25519.PrivateKey // signs mandates, and never leaves the broker
	people      *person.List
	revocations *store.Store
	audit       *audit.Log
	companies   map[string]string // name to address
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
func (b *broker) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req verifyRequest
	body := http.MaxBytesReader(w, r.Body, maxBodySize)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		const reason = "request is not valid JSON"
		b.audit.Decision("", "", "", false, reason)
		writeJSON(w, http.StatusBadRequest, verifyResponse{Reason: reason})
		return
	}

	m, decision := mandate.Check(req.Mandate, b.publicKey, b.revocations, req.Company, req.Action)
	b.audit.Decision(m.ID, req.Company, req.Action, decision.Allowed, decision.Reason)
	writeJSON(w, http.StatusOK, verifyResponse{Allowed: decision.Allowed, Reason: decision.Reason})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}
