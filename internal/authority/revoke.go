package authority

import (
	"log"
	"net/http"

	"agent-mandate/internal/web"
)

type revokeResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// handleRevoke answers POST /mandates/{id}/revoke: a person cancels a mandate they gave.
func (a *Authority) handleRevoke(w http.ResponseWriter, r *http.Request) {
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, "revoke", "", "a valid personal secret is required")
		return
	}

	id := r.PathValue("id")
	if err := a.DB.Revoke(name, id); err != nil {
		log.Printf("revoke mandate: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not revoke the mandate")
		return
	}
	// The revoke is already saved, so a problem with the log must not hide it from the person.
	if err := a.Audit.RevokeRequested(id, name); err != nil {
		log.Printf("log revoke: %v", err)
	}
	// Not "revoked": we do not know whether this person has a mandate with this id.
	web.WriteJSON(w, http.StatusOK, revokeResponse{ID: id, Status: "revoke recorded"})
}
