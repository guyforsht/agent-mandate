package authority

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
	"agent-mandate/internal/web"
)

// issueRequest has no person field: the person comes only from the secret.
type issueRequest struct {
	Agent     string              `json:"agent"`
	AgentKey  string              `json:"agent_key"` // the public key of the agent
	Companies map[string][]string `json:"companies"` // the actions that the person chose at each company
	ExpiresAt time.Time           `json:"expires_at"`
}

// Issued is the answer to a person who gave a mandate.
type Issued struct {
	ID      string `json:"id"`
	Mandate string `json:"mandate"`
}

// handleIssue answers POST /mandates: a person gives a mandate to an agent.
func (a *Authority) handleIssue(w http.ResponseWriter, r *http.Request) {
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, "issue", "", "a valid personal secret is required")
		return
	}

	var req issueRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, web.MaxBodySize))
	decoder.DisallowUnknownFields() // a misspelled field must not be ignored in silence
	if err := decoder.Decode(&req); err != nil {
		a.refuse(w, http.StatusBadRequest, "issue", name, "request is not valid JSON or has an unknown field")
		return
	}

	agentKey, err := mandate.ParseAgentKey(req.AgentKey)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}

	companies, err := withRules(req.Companies, a.Policy)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}

	id, token, err := mandate.Issue(mandate.Mandate{
		Person:    name,
		Agent:     req.Agent,
		AgentKey:  agentKey,
		Companies: companies,
		ExpiresAt: req.ExpiresAt,
	}, a.Key)
	if errors.Is(err, mandate.ErrInvalid) {
		a.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}
	if err != nil {
		log.Printf("issue mandate: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not issue the mandate")
		return
	}
	// Without this, the mandate would stay when the person revokes everything of this agent.
	if err := a.DB.SaveMandate(id, name, req.Agent, agentKey); err != nil {
		log.Printf("%v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not issue the mandate")
		return
	}
	// A mandate that is not in the log is not handed out.
	if err := a.Audit.Issued(id, name, req.Agent); err != nil {
		log.Printf("log issue: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not issue the mandate")
		return
	}
	web.WriteJSON(w, http.StatusCreated, Issued{ID: id, Mandate: token})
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
func (a *Authority) refuse(w http.ResponseWriter, status int, operation, person, reason string) {
	if err := a.Audit.Refused(operation, person, reason); err != nil {
		log.Printf("log refusal: %v", err)
	}
	web.WriteError(w, status, reason)
}

// identify finds who sent the request, from the header "Authorization: Bearer <secret>".
func (a *Authority) identify(r *http.Request) (string, bool) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return "", false
	}
	return a.People.Identify(secret)
}
