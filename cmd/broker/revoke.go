package main

import (
	"log"
	"net/http"
)

type revokeResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// handleRevoke answers POST /mandates/{id}/revoke: a person cancels a mandate they gave.
func (b *broker) handleRevoke(w http.ResponseWriter, r *http.Request) {
	name, ok := b.identify(r)
	if !ok {
		b.refuse(w, http.StatusUnauthorized, "revoke", "", "a valid personal secret is required")
		return
	}

	id := r.PathValue("id")
	if err := b.revocations.Revoke(name, id); err != nil {
		log.Printf("revoke mandate: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not revoke the mandate"})
		return
	}
	b.audit.RevokeRequested(id, name)
	// Not "revoked": we do not know whether this person has a mandate with this id.
	writeJSON(w, http.StatusOK, revokeResponse{ID: id, Status: "revoke recorded"})
}
