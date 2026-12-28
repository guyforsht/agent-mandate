package authority

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/audit"
	"agent-mandate/internal/form"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// brokerClient sends approvals. The broker may wait for us and twice for the company before it answers.
var brokerClient = web.NewClient(15 * time.Second)

// Waiting is one request that waits, as the person sees it.
type Waiting struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Company string `json:"company"`
	Action  string `json:"action"`
	Details string `json:"details"`
	Claim   string `json:"claim"` // from the company, through the broker
	// What the action does, in the words of the company. It is empty if the form changed after the agent asked, and
	// then a yes is not accepted.
	Says    string `json:"says"`
	Changes string `json:"changes"`
	YouLose string `json:"you_lose"`
	Amount  string `json:"amount"`  // with the currency, from our copy of the form. Empty if there is no money
	Paid    string `json:"paid"`    // what was paid with this mandate before, according to the broker, or "unknown"
	Unclear string `json:"unclear"` // the part of it with no clear answer from the company, "unknown", or empty if there is none
	Total   string `json:"total"`   // the most that this mandate allows for all the payments together
	// Target is to whom or to where it goes, and TargetName is the word of the person for it. A target with no name is not in the
	// list that they signed, which is Targets. All of it comes from the signed mandate and request, and not from the broker.
	Target     string           `json:"target"`
	TargetName string           `json:"target_name"`
	Targets    []mandate.Target `json:"targets"`
	ExpiresAt  time.Time        `json:"expires_at"`
}

// handleWaiting answers GET /approvals: the requests that wait for this person.
func (a *Authority) handleWaiting(w http.ResponseWriter, r *http.Request) {
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, "list approvals", "", "a valid personal secret is required")
		return
	}
	found, err := a.DB.Waiting(name, time.Now())
	if err != nil {
		log.Printf("list approvals: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not read the requests")
		return
	}
	list := []Waiting{} // not nil, so that an empty list is [] in JSON
	for _, q := range found {
		var action form.Action
		amount, total, target, targetName := "", "", "", ""
		if a.sameMeaning(q) {
			action = a.Forms[q.Company].Actions[q.Action]
			if units := a.Forms.Amount(q.Company, q.Action, []byte(q.Details)); units != nil {
				_, field, _ := a.Forms.MoneyField(q.Company, q.Action)
				amount = units.String() + " " + field.Currency
				total = q.Total.String() + " " + field.Currency
			}
			target = a.Forms.Target(q.Company, q.Action, []byte(q.Details))
			targetName, _ = mandate.NameOf(q.Targets, target)
		}
		list = append(list, Waiting{q.ID, q.Agent, q.Company, q.Action, q.Details, q.Claim,
			action.Says, action.Changes, action.YouLose, amount, q.Paid, q.Unclear, total, target, targetName, q.Targets, q.ExpiresAt})
	}
	web.WriteJSON(w, http.StatusOK, list)
}

// handleRefuse answers POST /approvals/{id}/refuse. The broker is not told: it does nothing without a yes.
func (a *Authority) handleRefuse(w http.ResponseWriter, r *http.Request) {
	q, ok := a.answer(w, r, false)
	if !ok {
		return
	}
	if err := a.logAbout(q).Decision(q.MandateID, q.Company, q.Action, policy.Deny, "refused by the person, request "+q.ID); err != nil {
		log.Printf("log decision: %v", err)
	}
	web.WriteJSON(w, http.StatusOK, map[string]string{"status": "refused"})
}

// handleApprove answers POST /approvals/{id}/approve. It signs what the person saw, sends it to the broker, and
// passes on the answer. The agent never gets the approval, so it cannot choose when to use it.
func (a *Authority) handleApprove(w http.ResponseWriter, r *http.Request) {
	// From here on the request can never be approved again, also if something below fails.
	// Otherwise a mistake could carry out the same action twice.
	q, ok := a.answer(w, r, true)
	if !ok {
		return
	}
	now := time.Now()
	if reason := a.recheck(q, now); reason != "" {
		a.deny(w, q.MandateID, q.Company, q.Action, reason)
		return
	}
	// The broker still has the last word, so this says only what the person answered.
	if err := a.logAbout(q).Approved(q.MandateID, q.Person, q.Company, q.Action, "request "+q.ID); err != nil {
		log.Printf("log approval: %v", err)
		web.WriteError(w, http.StatusForbidden, "cannot log the decision")
		return
	}

	expires := now.Add(approval.MaxAge)
	if q.ExpiresAt.Before(expires) {
		expires = q.ExpiresAt
	}
	signed, err := approval.Sign(approval.Approval{
		ID: q.ID, MandateID: q.MandateID, Person: q.Person, Company: q.Company, Action: q.Action,
		Details: q.Details, Claim: q.Claim, Meaning: q.Meaning, Total: q.Total, ExpiresAt: expires,
	}, a.Key)
	if err != nil {
		log.Printf("%v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not sign the approval")
		return
	}
	// The person has decided, so finish even if they close the program that waits for the answer.
	status := a.send(context.WithoutCancel(r.Context()), w, a.Guards[q.Company], signed)

	reason := fmt.Sprintf("the broker answered %d, request %s", status, q.ID)
	if status == 0 || status == http.StatusBadGateway { // the broker, or the company behind it, did not say what happened
		reason = "no usable answer, request " + q.ID
	}
	if err := a.logAbout(q).Sent(q.MandateID, q.Company, q.Action, web.Result(status), reason); err != nil {
		log.Printf("log sent: %v", err)
	}
}

// recheck looks at what may have changed since the agent asked. It returns the reason to stop, or "". The
// broker checks the revoke again, and also its own rules and the claim.
func (a *Authority) recheck(q store.Approval, now time.Time) string {
	if !now.Before(q.ExpiresAt) {
		return "the request expired"
	}
	revoked, err := a.DB.IsRevoked(q.Person, q.MandateID)
	if err != nil {
		return "cannot check revocation"
	}
	if revoked {
		return "mandate revoked"
	}
	if _, known := a.Guards[q.Company]; !known {
		return "unknown company"
	}
	if !a.sameMeaning(q) {
		return mandate.Changed
	}
	return ""
}

// sameMeaning tells whether the action is still what it was when the agent asked.
func (a *Authority) sameMeaning(q store.Approval) bool {
	return q.Meaning != "" && q.Meaning == a.Forms.Meaning(q.Company, q.Action)
}

// send gives the approval to the broker and passes its answer on to w. It sends once: after a failure
// nobody knows whether the action was carried out. It returns the status, or 0 if there was no answer.
func (a *Authority) send(ctx context.Context, w http.ResponseWriter, broker, signed string) int {
	const unknown = "the broker did not answer, so it is not known what happened"
	data, err := json.Marshal(link.Approval{Approval: signed})
	if err != nil {
		log.Printf("send approval: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not send the approval")
		return http.StatusInternalServerError
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, broker+link.ApprovalsPath, bytes.NewReader(data))
	if err != nil {
		log.Printf("send approval: %v", err)
		web.WriteError(w, http.StatusInternalServerError, "could not send the approval")
		return http.StatusInternalServerError
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := brokerClient.Do(req)
	if err != nil {
		log.Printf("send approval: %v", err)
		web.WriteError(w, http.StatusBadGateway, unknown)
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 599 { // Go would stop here in the middle
		web.WriteError(w, http.StatusBadGateway, unknown)
		return 0
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(resp.Body, web.MaxBodySize)); err != nil {
		log.Printf("answer from the broker: %v", err)
	}
	return resp.StatusCode
}

// answer checks who is answering, and closes the request. If it returns false, it has already
// written the response.
func (a *Authority) answer(w http.ResponseWriter, r *http.Request, yes bool) (store.Approval, bool) {
	operation := "refuse"
	if yes {
		operation = "approve"
	}
	name, ok := a.identify(r)
	if !ok {
		a.refuse(w, http.StatusUnauthorized, operation, "", "a valid personal secret is required")
		return store.Approval{}, false
	}
	q, err := a.DB.Answer(name, r.PathValue("id"), yes, time.Now())
	if errors.Is(err, store.ErrNotWaiting) {
		a.refuse(w, http.StatusNotFound, operation, name, err.Error())
		return store.Approval{}, false
	}
	if err != nil {
		log.Printf("%s: %v", operation, err)
		web.WriteError(w, http.StatusInternalServerError, "could not save the answer")
		return store.Approval{}, false
	}
	return q, true
}

// ExpireEveryMinute writes a deny in the log for each request that nobody answered. A late
// answer is refused even without it.
func (a *Authority) ExpireEveryMinute() {
	for {
		a.Expire(time.Now())
		time.Sleep(time.Minute)
	}
}

// Expire closes the requests that nobody answered until now.
func (a *Authority) Expire(now time.Time) {
	list, err := a.DB.ExpireWaiting(now)
	if err != nil {
		log.Printf("expire approvals: %v", err)
		return
	}
	for _, q := range list {
		if err := a.logAbout(q).Decision(q.MandateID, q.Company, q.Action, policy.Deny, "nobody answered in time, request "+q.ID); err != nil {
			log.Printf("log decision: %v", err)
		}
	}
}

// logAbout returns the log for lines about this request, with the amount if it is a payment.
func (a *Authority) logAbout(q store.Approval) *audit.Log {
	if amount := a.Forms.Amount(q.Company, q.Action, []byte(q.Details)); amount != nil {
		return a.Audit.About(*amount)
	}
	return a.Audit
}

func publicHalf(key ed25519.PrivateKey) ed25519.PublicKey { return key.Public().(ed25519.PublicKey) }
