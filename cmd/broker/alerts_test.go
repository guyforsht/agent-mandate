package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agent-mandate/internal/detect"
	"agent-mandate/internal/form"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/web"
)

const (
	companyASecret = "secret-of-company-a"
	companyBSecret = "secret-of-company-b"
)

// newAlertBroker is newAskingBroker with a secret for each company.
func newAlertBroker(t *testing.T) (b *system, id, token string) {
	t.Helper()
	b, _, _, id, token = newAskingBroker(t)
	path := filepath.Join(t.TempDir(), "companies.json")
	for name, secret := range map[string]string{"company-a": companyASecret, "company-b": companyBSecret} {
		if err := person.Add(path, name, secret); err != nil {
			t.Fatal(err)
		}
	}
	readers, err := loadReaders(path)
	if err != nil {
		t.Fatal(err)
	}
	b.readers = readers
	return b, id, token
}

func alertsOf(t *testing.T, b *system, secret string) []detect.Alert {
	t.Helper()
	rec := get(b, "/alerts", "Bearer "+secret)
	if rec.Code != 200 {
		t.Fatalf("alerts: %d %s", rec.Code, rec.Body)
	}
	var list []detect.Alert
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// stolen sends a request with a real mandate and no signature, as a thief would.
func stolen(b *system, path, token string) {
	req := httptest.NewRequest("POST", path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	b.routes().ServeHTTP(httptest.NewRecorder(), req)
}

func wantOneAlert(t *testing.T, got []detect.Alert, kind detect.Kind, count int) {
	t.Helper()
	if len(got) != 1 || got[0].Kind != kind || got[0].Count != count {
		t.Errorf("alerts = %+v, want one %q with %d requests", got, kind, count)
	}
}

func TestAlertProofUsedAgain(t *testing.T) {
	b, _, token := newAlertBroker(t)
	real := newAgentRequest(readPath, "Bearer "+token, "")
	b.routes().ServeHTTP(httptest.NewRecorder(), real)
	if got := alertsOf(t, b, companyASecret); len(got) != 0 {
		t.Fatalf("alerts after a good request: %+v", got)
	}
	again := httptest.NewRequest("POST", readPath, nil)
	again.Header = real.Header.Clone()
	b.routes().ServeHTTP(httptest.NewRecorder(), again)
	wantOneAlert(t, alertsOf(t, b, companyASecret), detect.ProofUsedAgain, 1)
}

// The proof of a real request, moved to another one.
func TestAlertProofMoved(t *testing.T) {
	b, _, token := newAlertBroker(t)
	moved := httptest.NewRequest("POST", cancelPath, nil)
	moved.Header = newAgentRequest(readPath, "Bearer "+token, "").Header
	b.routes().ServeHTTP(httptest.NewRecorder(), moved)
	wantOneAlert(t, alertsOf(t, b, companyASecret), detect.NoAgentKey, 1)
}

// A thief with only a copy of the mandate sends many bad requests. The mandate is in danger, but the
// honest agent must not look like an attacker.
func TestThiefCannotFrameTheAgent(t *testing.T) {
	b, _, token := newAlertBroker(t)
	for range 20 {
		stolen(b, "/companies/company-a/actions/delete_everything", token)
	}
	wantOneAlert(t, alertsOf(t, b, companyASecret), detect.NoAgentKey, 20)
}

// Every denial that the agent itself can cause must be counted. This goes through the real handlers, so
// it fails if someone changes the text of a reason and forgets the package detect.
func TestAlertManyDenials(t *testing.T) {
	tests := []struct {
		name, path, body, reason string
		prepare                  func(b *system, id, token string)
	}{
		{name: "action not in the mandate", path: "/companies/company-a/actions/delete_everything", reason: "action not allowed"},
		{name: "revoked", path: readPath, reason: "mandate revoked",
			prepare: func(b *system, id, _ string) { b.home.DB.Revoke("dana", id) }},
		{name: "denied by the policy", path: readPath, reason: "denied by the policy",
			prepare: func(b *system, _, _ string) {
				b.policy = policy.Policy{"company-a": {"read_claim": policy.Deny}}
			}},
		{name: "not in the policy", path: readPath, reason: "action is not in the policy",
			prepare: func(b *system, _, _ string) {
				b.policy = policy.Policy{"company-a": {"cancel_policy": policy.Allow}}
			}},
		{name: "extra details", path: readPath, body: `{"policy":"cancelled"}`, reason: "this action has no details"},
		{name: "wrong address", path: addressPath, body: `{"ADDRESS":"x"}`, reason: "the details are not the fields of this action"},
		{name: "no object", path: addressPath, body: `[]`, reason: "the details must be a JSON object"},
		{name: "no JSON", path: addressPath, body: `{`, reason: "the details are not valid JSON"},
		{name: "too long", path: addressPath, body: `{"address":"` + strings.Repeat("x", form.MaxDetails) + `"}`, reason: "too long"},
		{name: "asks again after a no", path: cancelPath, reason: "the person refused",
			prepare: func(b *system, _, token string) {
				var asked waitingResponse
				json.Unmarshal(post(b, cancelPath, "Bearer "+token, "").Body.Bytes(), &asked)
				post(b, "/approvals/"+asked.Request+"/refuse", "Bearer "+danaSecret, "")
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, id, token := newAlertBroker(t)
			if tt.prepare != nil {
				tt.prepare(b, id, token)
			}
			for i := range 5 {
				if got := alertsOf(t, b, companyASecret); len(got) != 0 {
					t.Fatalf("alerts after %d denials: %+v", i, got)
				}
				rec := post(b, tt.path, "Bearer "+token, tt.body)
				var answer web.Error
				json.Unmarshal(rec.Body.Bytes(), &answer)
				if !strings.Contains(answer.Error, tt.reason) {
					t.Fatalf("answer = %s, want %q", rec.Body, tt.reason)
				}
			}
			wantOneAlert(t, alertsOf(t, b, companyASecret), detect.ManyDenials, 5)
		})
	}
}

// Too many open questions, with a different address each time.
func TestAlertTooManyQuestions(t *testing.T) {
	b, _, token := newAlertBroker(t)
	for i := range 10 { // the first 5 wait for dana
		post(b, addressPath, "Bearer "+token, `{"address":"`+strings.Repeat("5", i+1)+` New Street"}`)
	}
	wantOneAlert(t, alertsOf(t, b, companyASecret), detect.ManyDenials, 5)
}

// Each company sees only what happened at its own door, and nothing that tells who the person is.
func TestCompanySeesOnlyItsOwnAlerts(t *testing.T) {
	b, id, token := newAlertBroker(t)
	stolen(b, readPath, token)
	if got := alertsOf(t, b, companyBSecret); len(got) != 0 {
		t.Errorf("company-b sees alerts of company-a: %+v", got)
	}

	stolen(b, "/companies/company-b/actions/read_claim", token)
	a, other := alertsOf(t, b, companyASecret), alertsOf(t, b, companyBSecret)
	wantOneAlert(t, a, detect.NoAgentKey, 1)
	wantOneAlert(t, other, detect.NoAgentKey, 1)
	if a[0].Mandate == other[0].Mandate {
		t.Error("the companies can see that it is the same mandate")
	}
	text := get(b, "/alerts", "Bearer "+companyASecret).Body.String()
	for _, private := range []string{id, token, "dana", "agent-1", "company-b"} {
		if strings.Contains(text, private) {
			t.Errorf("the alert contains %q: %s", private, text)
		}
	}
}

// The company sees which actions were tried. A name that is not in the policy was invented by the sender.
func TestAlertNamesTheActions(t *testing.T) {
	b, _, token := newAlertBroker(t)
	_, narrow := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})
	for _, action := range []string{"cancel_policy", "update_address", "cancel_policy", "call-me-at-evil.example", "update_address"} {
		post(b, "/companies/company-a/actions/"+action, "Bearer "+narrow, "")
	}
	got := alertsOf(t, b, companyASecret)
	wantOneAlert(t, got, detect.ManyDenials, 5)
	if want := []string{"cancel_policy", "unknown action", "update_address"}; !slices.Equal(got[0].Actions, want) {
		t.Errorf("actions = %q, want %q", got[0].Actions, want)
	}

	stolen(b, "/companies/company-a/actions/pay-the-thief", token)
	if got := get(b, "/alerts", "Bearer "+companyASecret).Body.String(); strings.Contains(got, "evil") || strings.Contains(got, "thief") {
		t.Errorf("the alert has text of the sender: %s", got)
	}
}

func TestWhoMayReadAlerts(t *testing.T) {
	b, _, token := newAlertBroker(t)
	var logged logBuffer
	b.logTo(&logged)
	for name, authorization := range map[string]string{
		"nobody": "", "empty secret": "Bearer ", "wrong secret": "Bearer x",
		"a person": "Bearer " + danaSecret, "an agent": "Bearer " + token,
	} {
		if rec := get(b, "/alerts", authorization); rec.Code != 401 {
			t.Errorf("%s: %d %s, want 401", name, rec.Code, rec.Body)
		}
	}
	if strings.Contains(logged.String(), danaSecret) || strings.Contains(logged.String(), token) {
		t.Error("the log contains a secret")
	}
	// And a company is not a person.
	if rec := get(b, "/approvals", "Bearer "+companyASecret); rec.Code != 401 {
		t.Errorf("a company reads approvals: %d", rec.Code)
	}
	if rec := post(b, "/mandates/x/revoke", "Bearer "+companyASecret, ""); rec.Code != 401 {
		t.Errorf("a company revokes: %d", rec.Code)
	}
}

// If the log cannot be read, the company must not get an empty list.
func TestAlertsWithoutTheLog(t *testing.T) {
	b, _, _ := newAlertBroker(t)
	b.db.Close()
	wantAnswer(t, get(b, "/alerts", "Bearer "+companyASecret), 500, "could not read the log")
}

func TestLoadReaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "companies.json")
	readers, err := loadReaders(path)
	if err != nil {
		t.Fatalf("no file: %v, want an empty list", err)
	}
	b := newTestBroker(t)
	b.readers = readers
	for _, authorization := range []string{"", "Bearer ", "Bearer x"} {
		if rec := get(b, "/alerts", authorization); rec.Code != 401 {
			t.Errorf("no file, %q: %d, want 401", authorization, rec.Code)
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReaders(path); err == nil {
		t.Error("accepted a damaged file")
	}
}
