package main

import (
	"os"
	"path/filepath"
	"testing"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
)

// phoneForm is a company of another kind. Nothing in the code knows its actions.
const phoneForm = `{"company":"company-c","version":1,"has_claims":false,"actions":{
	"read_usage":{"says":"See how much you used","changes":"none","rule":"allow","fields":{}},
	"change_plan":{"says":"Move to another plan","changes":"reversible","rule":"ask","fields":{"plan":{"type":"text"}}}}}`

// newPhoneBroker returns a system where company-c is a phone company, and a mandate for all its actions.
func newPhoneBroker(t *testing.T) (b *system, company *fakeCompany, token string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "company-c.json"), []byte(phoneForm), 0o600); err != nil {
		t.Fatal(err)
	}
	forms, err := form.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, company = newTestBroker(t), &fakeCompany{claim: "in review"}
	b.forms, b.home.Forms = forms, forms
	b.usePolicy(forms.Policy())
	b.companies = map[string]string{"company-c": startCompany(t, company)}
	_, token = issueFor(t, b, []string{"company-c"}, []string{"read_usage", "change_plan"})
	return b, company, token
}

// The point of the forms: a new kind of company needs a file, and no change in the code.
func TestNewKindOfCompany(t *testing.T) {
	b, company, token := newPhoneBroker(t)
	const plan = "/companies/company-c/actions/change_plan"
	wantAnswer(t, post(b, "/companies/company-c/actions/read_usage", "Bearer "+token, ""), 200, "")
	wantAnswer(t, post(b, "/companies/company-c/actions/read_usage", "Bearer "+token, `{"plan":"plus"}`), 400, "no details")
	wantAnswer(t, post(b, plan, "Bearer "+token, `{"address":"5 New Street"}`), 400, "the details are not the fields of this action")
	wantAnswer(t, post(b, "/companies/company-c/actions/cancel_policy", "Bearer "+token, ""), 403, "action not allowed")

	id := ask(t, b, token, plan, `{"plan":"plus"}`)
	if got := waitingFor(t, b, danaSecret)[0]; got.Details != `{"plan":"plus"}` || got.Claim != approval.ClaimNone {
		t.Errorf("dana sees %+v", got)
	}
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 200, "")
	if len(company.paths) != 2 || len(company.facts) != 0 {
		t.Errorf("the company got %d actions and %d questions about a claim, want 2 and 0", len(company.paths), len(company.facts))
	}
}

// The company runs the broker. It must not be able to hide an open claim by saying that it has no claims: only the
// form that the authority holds can say it.
func TestBrokerCannotHideAClaim(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	no := false
	f := b.forms["company-a"]
	f.HasClaims = &no
	b.forms = form.Forms{"company-a": f} // only at the broker
	ask(t, b, token, cancelPath, "")
	if got := waitingFor(t, b, danaSecret)[0].Claim; got != approval.ClaimUnknown {
		t.Errorf("dana sees %q, want a warning", got)
	}
}

// If the rules allow an action that the form does not describe, nobody can say what it means or check its details.
func TestActionWithoutAForm(t *testing.T) {
	b, company, _, _, _ := newAskingBroker(t)
	b.usePolicy(policy.Policy{"company-a": {"new_action": policy.Allow}})
	_, token := issueFor(t, b, []string{"company-a"}, []string{"new_action"})
	wantAnswer(t, post(b, "/companies/company-a/actions/new_action", "Bearer "+token, ""), 403, mandate.Changed)
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
}
