package authority

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// lateReport is how long after the broker a proof is still accepted here. The company may be slow, and an agent
// could otherwise hide a request by signing it with a time that is almost too old.
const lateReport = 30 * time.Second

// handleAttempt answers POST /attempts: a broker tells what happened to a request. "Your agent tried" is a serious
// thing to say, so it needs the signature of the agent, which is checked here again. What cannot be checked is the
// result: a dishonest company can say that it blocked a request that it carried out, or say nothing.
func (a *Authority) handleAttempt(w http.ResponseWriter, r *http.Request) {
	var sent link.Attempt
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, link.MaxQuestionSize)).Decode(&sent); err != nil {
		web.WriteError(w, http.StatusBadRequest, "request is not valid JSON")
		return
	}
	company, action, ok := a.names(sent.Method, sent.URI)
	if !ok {
		web.WriteError(w, http.StatusForbidden, "this is not a request for an action")
		return
	}
	m, err := mandate.Verify(sent.Mandate, publicHalf(a.Key))
	if err != nil {
		web.WriteError(w, http.StatusForbidden, "mandate is not valid")
		return
	}

	attempt := store.Attempt{Person: m.Person, Agent: m.Agent, MandateID: m.ID, Company: company, Action: action, Result: sent.Result}
	switch sent.Result {
	case store.Allowed, store.Blocked:
		if reason := a.checkSender(m, sent); reason != "" {
			web.WriteError(w, http.StatusForbidden, reason)
			return
		}
	case store.Stranger:
		attempt.Action = "" // the thief chose it, so it says nothing about the agent
	default:
		web.WriteError(w, http.StatusForbidden, "unknown result")
		return
	}

	revoked, err := a.DB.IsRevoked(m.Person, m.ID)
	if err == nil && revoked && sent.Result != store.Allowed {
		// The person already stopped this mandate. An agent that keeps trying must not keep calling them.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err == nil {
		// Issuing saved it too, but not for a mandate from before there were reports.
		err = a.DB.SaveMandate(m.ID, m.Person, m.Agent, m.AgentKey)
	}
	if err == nil {
		err = a.DB.AddAttempt(attempt, time.Now())
	}
	if err != nil {
		log.Printf("save report: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not save the report")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// names reads the company and the action from the address, in words that the person may see. An address with a strange
// form is still a request for something, so the agent cannot hide it that way.
func (a *Authority) names(method, uri string) (company, action string, ok bool) {
	company, action, ok = readAddress(method, uri)
	if !ok {
		u, err := url.ParseRequestURI(uri)
		if err != nil || method != http.MethodPost || !strings.HasPrefix(u.Path, "/companies/") {
			return "", "", false
		}
		return policy.UnknownCompany, policy.UnknownAction, true
	}
	company, action = a.Policy.Names(company, action)
	return company, action, true
}

// checkSender makes sure that the agent signed this request and that it was not reported before. It returns the
// reason to ignore the report, or "".
func (a *Authority) checkSender(m mandate.Mandate, sent link.Attempt) string {
	request := proof.Request{Method: sent.Method, URI: sent.URI, Body: sent.Body, Mandate: sent.Mandate}
	now := time.Now()
	_, until, err := proof.Verify(sent.Proof, request, m.AgentKey, now)
	if errors.Is(err, proof.ErrTime) {
		_, until, err = proof.Verify(sent.Proof, request, m.AgentKey, now.Add(-lateReport))
	}
	if err != nil {
		return err.Error()
	}
	// The whole proof, and not its id. The agent chooses the id, and the broker forgets it before we do. So an agent could
	// use an id again, and a new request would look like one that was already reported.
	sum := sha256.Sum256([]byte(sent.Proof))
	// The word "report" keeps these apart from the ids of questions: the same request can be both.
	first, err := a.DB.UseProof("report "+m.ID, base64.RawURLEncoding.EncodeToString(sum[:]), until.Add(lateReport+time.Second))
	if err != nil {
		log.Printf("check report: %v", err)
		return "cannot check whether this was already reported"
	}
	if !first {
		return "already reported"
	}
	return ""
}

// Tried is one action that was tried at one company.
type Tried struct {
	Company string `json:"company"`
	Action  string `json:"action"`
	Count   int    `json:"count"`
}

// Report tells the person what was blocked. There is one for each agent, and one for each mandate that a stranger
// used. Nothing in it is text of an agent or a company.
type Report struct {
	Agent string `json:"agent"`
	// Mandate is empty if the agent itself signed the requests. Otherwise someone without its key used this mandate.
	Mandate string    `json:"mandate,omitempty"`
	Blocked []Tried   `json:"blocked"`
	Allowed []Tried   `json:"allowed"` // without asking the person. This is where harm can be
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Seen    int64     `json:"seen"` // goes back in the answer, see store.CloseAgent
}

// reports puts together what belongs together. An agent that was only allowed needs no report.
func reports(attempts []store.Attempt) []Report {
	type key struct{ agent, mandate string }
	var order []key
	found := map[key]*Report{}
	for _, t := range attempts {
		k := key{agent: t.Agent}
		if t.Result == store.Stranger {
			k.mandate = t.MandateID
		}
		r := found[k]
		if r == nil {
			r = &Report{Agent: k.agent, Mandate: k.mandate, Blocked: []Tried{}, Allowed: []Tried{}, First: t.First}
			found[k] = r
			order = append(order, k)
		}
		if t.First.Before(r.First) {
			r.First = t.First
		}
		if t.Last.After(r.Last) {
			r.Last = t.Last
		}
		r.Seen = max(r.Seen, t.ID)
		if t.Result == store.Allowed {
			r.Allowed = add(r.Allowed, t)
		} else {
			r.Blocked = add(r.Blocked, t)
		}
	}
	list := []Report{} // not nil, so that an empty list is [] in JSON
	for _, k := range order {
		if len(found[k].Blocked) > 0 {
			list = append(list, *found[k])
		}
	}
	return list
}

// add counts the same action at the same company once, also if it was tried with two mandates.
func add(list []Tried, t store.Attempt) []Tried {
	for i := range list {
		if list[i].Company == t.Company && list[i].Action == t.Action {
			list[i].Count += t.Count
			return list
		}
	}
	return append(list, Tried{t.Company, t.Action, t.Count})
}

// handleReports answers GET /reports: what was blocked, and this person did not answer yet.
func (a *Authority) handleReports(w http.ResponseWriter, r *http.Request) {
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, "read reports", "", "a valid personal secret is required")
		return
	}
	attempts, err := a.DB.Attempts(name)
	if err != nil {
		log.Printf("read reports: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not read the reports")
		return
	}
	web.WriteJSON(w, http.StatusOK, reports(attempts))
}

// ReportAnswer says which report the person answers: the one of an agent, or the one of a mandate.
type ReportAnswer struct {
	Agent   string `json:"agent,omitempty"`
	Mandate string `json:"mandate,omitempty"`
	Seen    int64  `json:"seen,omitempty"` // only to close
}

// ReportClosed is what the person gets back.
type ReportClosed struct {
	Revoked int     `json:"revoked"` // how many mandates stopped working now
	Allowed []Tried `json:"allowed"` // everything that was allowed until this moment, to check it
}

// handleCloseReport answers POST /reports/close: the person knows about it. This only closes the report. It never
// allows something that was denied.
func (a *Authority) handleCloseReport(w http.ResponseWriter, r *http.Request) {
	name, answer, ok := a.readAnswer(w, r, "close report")
	if !ok {
		return
	}
	var err error
	if answer.Mandate != "" {
		_, err = a.DB.CloseStranger(name, answer.Mandate, answer.Seen)
	} else {
		_, err = a.DB.CloseAgent(name, answer.Agent, answer.Seen)
	}
	if errors.Is(err, store.ErrNoReport) {
		web.WriteError(w, http.StatusNotFound, "no such report, or it changed since you saw it")
		return
	}
	if err != nil {
		log.Printf("close report: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not close the report")
		return
	}
	if err := a.Audit.ReportClosed(answer.Mandate, name, answer.Agent); err != nil {
		log.Printf("log report: %v", err)
	}
	web.WriteJSON(w, http.StatusOK, ReportClosed{Allowed: []Tried{}})
}

// handleRevokeReport answers POST /reports/revoke: the person did not ask for this. For an agent it revokes every
// mandate that this agent has, and not only the ones in the report: if its key is stolen, all of them are in danger.
func (a *Authority) handleRevokeReport(w http.ResponseWriter, r *http.Request) {
	name, answer, ok := a.readAnswer(w, r, "revoke report")
	if !ok {
		return
	}
	ids := []string{answer.Mandate}
	var err error
	if answer.Mandate != "" {
		err = a.DB.Revoke(name, answer.Mandate)
	} else {
		ids, err = a.DB.RevokeAgent(name, answer.Agent)
	}
	if err != nil {
		log.Printf("revoke after a report: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not revoke, so nothing changed")
		return
	}
	// The revokes are already saved, so a problem with the log must not hide them from the person.
	for _, id := range ids {
		if err := a.Audit.RevokeRequested(id, name); err != nil {
			log.Printf("log revoke: %v", err)
		}
	}

	closed := ReportClosed{Revoked: len(ids), Allowed: []Tried{}}
	if answer.Mandate == "" { // a report about a stranger disappears with its mandate
		// All of it, also what the person did not see yet. So the answer has everything that was allowed.
		attempts, err := a.DB.CloseAgent(name, answer.Agent, maxID)
		if err != nil && !errors.Is(err, store.ErrNoReport) {
			log.Printf("close report: %v", err)
			web.WriteError(w, http.StatusInternalServerError, "the mandates were revoked, but the report could not be closed")
			return
		}
		for _, t := range attempts {
			if t.Result == store.Allowed {
				closed.Allowed = add(closed.Allowed, t)
			}
		}
	}
	web.WriteJSON(w, http.StatusOK, closed)
}

const maxID = 1<<63 - 1

// readAnswer checks who answers, and about what. If it returns false, it has already written the response.
func (a *Authority) readAnswer(w http.ResponseWriter, r *http.Request, operation string) (string, ReportAnswer, bool) {
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, operation, "", "a valid personal secret is required")
		return "", ReportAnswer{}, false
	}
	var answer ReportAnswer
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, web.MaxBodySize))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil || (answer.Agent == "") == (answer.Mandate == "") {
		a.refuse(w, http.StatusBadRequest, operation, name, "the answer needs an agent or a mandate")
		return "", ReportAnswer{}, false
	}
	return name, answer, true
}
