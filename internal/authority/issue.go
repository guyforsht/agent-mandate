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
	Agent     string            `json:"agent"`
	AgentKey  string            `json:"agent_key"` // the public key of the agent
	Companies mandate.Companies `json:"companies"` // what the person chose, with the meaning from GET /forms
	ExpiresAt time.Time         `json:"expires_at"`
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

	if err := a.check(req.Companies); err != nil {
		a.refuse(w, http.StatusBadRequest, "issue", name, err.Error())
		return
	}

	id, token, err := mandate.Issue(mandate.Mandate{
		Person:    name,
		Agent:     req.Agent,
		AgentKey:  agentKey,
		Companies: req.Companies,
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

// check compares what the person chose with the forms. A mandate that gives less than the person thinks, or more than
// the company offers, is an error and not a smaller mandate.
func (a *Authority) check(chosen mandate.Companies) error {
	for company, actions := range chosen {
		for action, grant := range actions {
			offered := a.offered(company, action)
			if offered == "" {
				return fmt.Errorf("%q does not offer the action %q", company, action)
			}
			if grant.Rule == mandate.Allow && offered != mandate.Allow {
				return fmt.Errorf("%q asks the person every time for %q, so the rule cannot be allow", company, action)
			}
			if grant.Meaning != a.Forms.Meaning(company, action) {
				return fmt.Errorf("%q at %q is not what the person read. Read the forms again", action, company)
			}
			_, field, paying := a.Forms.MoneyField(company, action)
			if paying != (grant.Limit != nil) {
				return fmt.Errorf("%q at %q needs a limit only if it has an amount, and then always", action, company)
			}
			if paying && grant.Limit.Most > field.Max {
				return fmt.Errorf("%q at %q can be at most %s %s", action, company, field.Max, field.Currency)
			}
			_, target, sending := a.Forms.TargetField(company, action)
			if sending != (grant.Targets != nil) {
				return fmt.Errorf("%q at %q needs a list of targets only if it has a target, and then always", action, company)
			}
			for _, t := range grant.Targets {
				if !target.IsTarget(t.Value) { // it would never be equal to what an agent may send
					return fmt.Errorf("a target of %q at %q is not written as %s", action, company, target.Format)
				}
			}
		}
	}
	return nil
}

// offered returns the rule of a company for an action, in the words of a mandate. It is empty if the company does not
// offer it.
func (a *Authority) offered(company, action string) mandate.Rule {
	switch a.Policy.Rule(company, action) {
	case policy.Allow:
		return mandate.Allow
	case policy.NeedsApproval:
		return mandate.Ask
	default:
		return ""
	}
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
