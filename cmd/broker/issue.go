package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
)

// issueRequest has no person field: the person comes only from the secret.
type issueRequest struct {
	Agent     string              `json:"agent"`
	AgentKey  string              `json:"agent_key"` // the public key of the agent
	Companies map[string][]string `json:"companies"` // the actions that the person chose at each company
	ExpiresAt time.Time           `json:"expires_at"`
}

type issueResponse struct {
	ID      string `json:"id"`
	Mandate string `json:"mandate"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// handleIssue answers POST /mandates: a person gives a mandate to an agent.
func (b *broker) handleIssue(w http.ResponseWriter, r *http.Request) {
	name, ok := b.identify(r)
	if !ok {
		b.refuse(w, http.StatusUnauthorized, "issue", "", "a valid personal secret is required")
		return
	}

	var req issueRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	decoder.DisallowUnknownFields() // a misspelled field must not be ignored in silence
	if err := decoder.Decode(&req); err != nil {
		b.refuse(w, http.StatusBadRequest, "issue", name, "request is not valid JSON or has an unknown field")
		return
	}

	agentKey, err := mandate.ParseAgentKey(req.AgentKey)
	if err != nil {
		b.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}

	companies, err := withRules(req.Companies, b.policy)
	if err != nil {
		b.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}

	id, token, err := mandate.Issue(mandate.Mandate{
		Person:    name,
		Agent:     req.Agent,
		AgentKey:  agentKey,
		Companies: companies,
		ExpiresAt: req.ExpiresAt,
	}, b.privateKey)
	if errors.Is(err, mandate.ErrInvalid) {
		b.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}
	if err != nil {
		log.Printf("issue mandate: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not issue the mandate"})
		return
	}
	// A mandate that is not in the log is not handed out.
	if err := b.audit.Issued(id, name, req.Agent); err != nil {
		log.Printf("log issue: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"could not issue the mandate"})
		return
	}
	writeJSON(w, http.StatusCreated, issueResponse{ID: id, Mandate: token})
}

// withRules adds to each action that the person chose the rule that the company has for it now. An
// action that the company does not offer is an error: otherwise the person would think that they gave it.
func withRules(chosen map[string][]string, rules policy.Policy) (mandate.Companies, error) {
	companies := mandate.Companies{}
	for company, actions := range chosen {
		companies[company] = map[string]mandate.Rule{}
		for _, action := range actions {
			switch rules.Rule(company, action) {
			case policy.Allow:
				companies[company][action] = mandate.Allow
			case policy.NeedsApproval:
				companies[company][action] = mandate.Ask
			default:
				return nil, fmt.Errorf("%q does not offer the action %q", company, action)
			}
		}
	}
	return companies, nil
}

// refuse logs and answers a request to issue or revoke that is not accepted.
func (b *broker) refuse(w http.ResponseWriter, status int, operation, person, reason string) {
	if err := b.audit.Refused(operation, person, reason); err != nil {
		log.Printf("log refusal: %v", err)
	}
	writeJSON(w, status, errorResponse{reason})
}

// identify finds who sent the request, from the header "Authorization: Bearer <secret>".
func (b *broker) identify(r *http.Request) (string, bool) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return "", false
	}
	return b.people.Identify(secret)
}
