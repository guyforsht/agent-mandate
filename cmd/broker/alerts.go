package main

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"agent-mandate/internal/detect"
	"agent-mandate/internal/person"
	"agent-mandate/internal/web"
)

// alertsTime is how far back a company can see.
const alertsTime = 24 * time.Hour

// loadReaders reads which companies may read alerts. The list is like the list of people: a name and the
// hash of a secret. It is a separate file, so that the secret of a company is never the secret of a person.
//
// Without the file nobody can read alerts, and the broker still checks requests. A damaged file is an error.
func loadReaders(path string) (*person.List, error) {
	readers, err := person.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("no file %s: no company can read its alerts", path)
		return &person.List{}, nil
	}
	return readers, err
}

// handleAlerts answers GET /alerts: signs of an attack on the company that asks, in the last day.
// The company is known only from its secret. It cannot write a name, so it cannot ask about another one.
func (b *broker) handleAlerts(w http.ResponseWriter, r *http.Request) {
	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	company, ok := b.readers.Identify(secret)
	if !ok {
		b.refuse(w, http.StatusUnauthorized, "read alerts", "a valid company secret is required")
		return
	}
	denials, err := b.db.Denials(company, time.Now().Add(-alertsTime))
	if err != nil {
		// Not an empty list: the company would think that everything is fine.
		log.Printf("read alerts: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not read the log")
		return
	}
	for i := range denials {
		_, denials[i].Action = b.policy.Names(company, denials[i].Action)
	}
	web.WriteJSON(w, http.StatusOK, detect.Alerts(company, denials))
}

// refuse logs and answers a request that is not from an agent and is not accepted.
func (b *broker) refuse(w http.ResponseWriter, status int, operation, reason string) {
	if err := b.audit.Refused(operation, "", reason); err != nil {
		log.Printf("log refusal: %v", err)
	}
	web.WriteError(w, status, reason)
}
