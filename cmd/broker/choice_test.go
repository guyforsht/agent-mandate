package main

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/authority"
	"agent-mandate/internal/detect"
	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
)

// These tests are about what a person chooses from the forms, and what happens when a form changes later.

// changedForms returns the same forms, after company-a changed the text of one action.
func changedForms(forms form.Forms, action string) form.Forms {
	changed := maps.Clone(forms)
	f := changed["company-a"]
	f.Actions = maps.Clone(f.Actions)
	a := f.Actions[action]
	a.YouLose = "Everything"
	f.Actions[action] = a
	changed["company-a"] = f
	return changed
}

func TestForms(t *testing.T) {
	b, _, logged, _, token := newAskingBroker(t)
	wantAnswer(t, get(b, "/forms", ""), 401, "personal secret")
	wantAnswer(t, get(b, "/forms", "Bearer "+token), 401, "personal secret") // an agent
	if !strings.Contains(logged.String(), `"operation":"read forms"`) {
		t.Error("the refusal is not in the log")
	}

	rules := b.forms.Policy()
	delete(rules["company-b"], "cancel_policy") // company-b stops offering it
	b.usePolicy(rules)
	rec := get(b, "/forms", "Bearer "+danaSecret)
	var got map[string]map[string]authority.Offer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	cancel, address := got["company-a"]["cancel_policy"], got["company-a"]["update_address"]
	if cancel.Says != "Cancel your insurance policy" || cancel.Changes != "irreversible" || cancel.YouLose == "" ||
		cancel.Rule != mandate.Ask || cancel.Meaning != b.forms.Meaning("company-a", "cancel_policy") {
		t.Errorf("cancel_policy = %+v", cancel)
	}
	if len(address.Fields) != 1 || address.Fields["address"].Type != "text" || got["company-a"]["read_claim"].Rule != mandate.Allow {
		t.Errorf("company-a = %+v", got["company-a"])
	}
	if _, found := got["company-b"]["cancel_policy"]; found || len(got["company-b"]) != 2 {
		t.Errorf("company-b = %+v, want no cancel_policy", got["company-b"])
	}
}

// A person can be stricter than the company, and never less strict.
func TestPersonChoosesTheRule(t *testing.T) {
	b, company, _, _, _ := newAskingBroker(t)
	give := func(action string, rule mandate.Rule) (int, string) {
		body := issueBody(b, action, time.Hour, "")
		var req map[string]any
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		req["companies"] = mandate.Companies{"company-a": {action: {Rule: rule, Meaning: b.forms.Meaning("company-a", action)}}}
		rec := post(b, "/mandates", "Bearer "+danaSecret, toJSON(req))
		var issued authority.Issued
		json.Unmarshal(rec.Body.Bytes(), &issued)
		return rec.Code, issued.Mandate
	}

	status, token := give("read_claim", mandate.Ask) // the company allows it
	if status != 201 {
		t.Fatalf("status = %d", status)
	}
	id := ask(t, b, token, "/companies/company-a/actions/read_claim", "")
	if len(company.paths) != 0 {
		t.Error("the request was sent before dana approved it")
	}
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 200, "")

	if status, token := give("cancel_policy", mandate.Allow); status != 400 || token != "" { // the company asks
		t.Errorf("status = %d, want 400 and no mandate", status)
	}
}

// The text changes between the moment that dana reads it and the moment that she signs.
func TestSignsOnlyWhatWasRead(t *testing.T) {
	b, _, _, _, _ := newAskingBroker(t)
	body := issueBody(b, "cancel_policy", time.Hour, "")
	b.home.Forms = changedForms(b.forms, "cancel_policy")
	wantAnswer(t, post(b, "/mandates", "Bearer "+danaSecret, body), 400, "is not what the person read")
}

// The same name means something else now. Dana did not agree to this, so her agent cannot do it.
func TestFormChangesAfterSigning(t *testing.T) {
	const readPath = "/companies/company-a/actions/read_claim"
	b, company, _, _, token := newAskingBroker(t)
	changed := changedForms(b.forms, "read_claim")
	b.forms, b.home.Forms = changed, changed
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 403, mandate.Changed)
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
	// Other actions in the same mandate did not change.
	ask(t, b, token, cancelPath, "")
	// It is not the fault of the agent, so nobody is told that it tried something.
	if _, found := detect.KindOf(mandate.Changed); found || len(reportsFor(t, b, danaSecret)) != 0 {
		t.Error("the agent is blamed for a change of the company")
	}
	// A new mandate has the new meaning.
	_, token = issueOverHTTP(t, b, map[string][]string{"company-a": {"read_claim"}})
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 200, "")
}

// Only the broker still has the old form, or only the authority. Dana must not be asked about a text that is not hers.
func TestFormIsDifferentAtTheAuthority(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	b.home.Forms = changedForms(b.forms, "cancel_policy")
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, mandate.Changed)
	if len(waitingFor(t, b, danaSecret)) != 0 {
		t.Error("dana was asked")
	}
}

func TestQuestionShowsWhatTheActionDoes(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")
	if got := waitingFor(t, b, danaSecret)[0]; got.Says != "Cancel your insurance policy" || got.Changes != "irreversible" || got.YouLose == "" {
		t.Errorf("dana sees %+v", got)
	}

	// Then the form changes. She must not see the new text, because the agent did not ask for that.
	b.home.Forms = changedForms(b.forms, "cancel_policy")
	if got := waitingFor(t, b, danaSecret)[0]; got.Says != "" || got.Changes != "" || got.YouLose != "" {
		t.Errorf("dana sees a text that is not from her question: %+v", got)
	}
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 403, mandate.Changed)
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
}
