package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
)

const (
	danaSecret  = "test-secret-of-dana"
	yossiSecret = "test-secret-of-yossi"
)

// newTestStore returns an empty database in a temporary folder.
func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Start(filepath.Join(t.TempDir(), "data", "broker.db"))
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// allowAll leaves the decision to the mandate, for tests that are not about the policy.
var allowAll = policy.Policy{"company-a": everything, "company-b": everything, "company-x": everything}

var everything = policy.Rules{"read_claim": policy.Allow, "update_address": policy.Allow, "cancel_policy": policy.Allow}

// newTestBroker returns a broker that knows dana and yossi.
func newTestBroker(t *testing.T) *broker {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "people.json")
	for name, secret := range map[string]string{"dana": danaSecret, "yossi": yossiSecret} {
		if err := person.Add(path, name, secret); err != nil {
			t.Fatalf("Add(%q): %v", name, err)
		}
	}
	people, err := person.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	db := newTestStore(t)
	return &broker{
		publicKey:  publicKey,
		privateKey: privateKey,
		people:     people,
		db:         db,
		audit:      audit.New(io.Discard, db),
		policy:     allowAll,
	}
}

// agentPublic and agentPrivate are the key pair of agent-1 in all the tests.
var agentPublic, agentPrivate, _ = ed25519.GenerateKey(nil)

// newAgentRequest is a request that agent-1 signed. The mandate is in the header, or for /verify in
// the body.
func newAgentRequest(path, authorization, body string) *http.Request {
	token := strings.TrimPrefix(authorization, "Bearer ")
	if path == "/verify" {
		var v verifyRequest
		json.Unmarshal([]byte(body), &v) // some tests send bad JSON, and then there is no mandate
		token = v.Mandate
	}
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	text, err := proof.Sign(proof.Request{Method: "POST", URI: path, Body: []byte(body), Mandate: token}, agentPrivate, time.Now())
	if err != nil {
		panic(err)
	}
	req.Header.Set(proof.Header, text)
	return req
}

// post sends a signed request. Where the broker expects a person, it ignores the signature.
func post(b *broker, path, authorization, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	b.routes().ServeHTTP(rec, newAgentRequest(path, authorization, body))
	return rec
}

// issueBody builds a request. extra is added inside the JSON object, for bad cases.
func issueBody(action string, lifetime time.Duration, extra string) string {
	return fmt.Sprintf(`{"agent":"agent-1","agent_key":%q,"companies":{"company-a":[%q]},"expires_at":%q%s}`,
		mandate.FormatAgentKey(agentPublic), action, time.Now().Add(lifetime).Format(time.RFC3339), extra)
}

func TestIssueThenVerify(t *testing.T) {
	b := newTestBroker(t)

	rec := post(b, "/mandates", "Bearer "+danaSecret, issueBody("read_claim", time.Hour, ""))
	if rec.Code != 201 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var issued issueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}

	m, err := mandate.Verify(issued.Mandate, b.publicKey)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if m.Person != "dana" {
		t.Errorf("person = %q, want dana", m.Person)
	}
	if issued.ID == "" || m.ID != issued.ID {
		t.Errorf("id in token = %q, returned id = %q", m.ID, issued.ID)
	}

	for action, want := range map[string]string{
		"read_claim":    `{"allowed":true,"reason":"allowed"}`,
		"cancel_policy": `{"allowed":false,"reason":"action not allowed"}`,
	} {
		body := fmt.Sprintf(`{"mandate":%q,"company":"company-a","action":%q}`, issued.Mandate, action)
		if got := strings.TrimSpace(post(b, "/verify", "", body).Body.String()); got != want {
			t.Errorf("%s: response = %s, want %s", action, got, want)
		}
	}
}

func TestIssueRejects(t *testing.T) {
	const day = 24 * time.Hour
	valid := issueBody("read_claim", time.Hour, "")
	dana := "Bearer " + danaSecret

	tests := []struct {
		name, authorization, body string
		wantStatus                int
	}{
		{"no secret", "", valid, 401},
		{"wrong secret", "Bearer wrong", valid, 401},
		{"empty secret", "Bearer ", valid, 401},
		{"secret without Bearer", danaSecret, valid, 401},
		{"tries to choose the person", dana, issueBody("read_claim", time.Hour, `,"person":"yossi"`), 400},
		{"unknown action", dana, issueBody("delete_all", time.Hour, ""), 400},
		{"too long", dana, issueBody("read_claim", 31*day, ""), 400},
		{"already expired", dana, issueBody("read_claim", -time.Hour, ""), 400},
		{"no agent key", dana, strings.Replace(valid, `"agent_key":"`+mandate.FormatAgentKey(agentPublic)+`",`, "", 1), 400},
		{"bad agent key", dana, strings.Replace(valid, mandate.FormatAgentKey(agentPublic), "AAAA", 1), 400},
		{"company that is not in the policy", dana, strings.Replace(valid, "company-a", "company-z", 1), 400},
		{"no actions at a company", dana, strings.Replace(valid, `["read_claim"]`, `[]`, 1), 400},
		{"chooses the rule", dana, strings.Replace(valid, `["read_claim"]`, `{"read_claim":"allow"}`, 1), 400},
		{"one list of actions, as before", dana, strings.Replace(valid, `{"company-a":["read_claim"]}`, `["company-a"],"actions":["read_claim"]`, 1), 400},
		{"empty object", dana, `{}`, 400},
		{"not JSON", dana, `hello`, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestBroker(t)
			var logged bytes.Buffer
			b.audit = audit.New(&logged, b.db)

			rec := post(b, "/mandates", tt.authorization, tt.body)
			if !strings.Contains(logged.String(), `"msg":"refused","operation":"issue"`) {
				t.Errorf("the refusal is not in the log: %q", &logged)
			}
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d; body = %s", rec.Code, tt.wantStatus, rec.Body)
			}
			if strings.Contains(rec.Body.String(), `"mandate":`) {
				t.Error("a rejected request still returned a mandate")
			}
		})
	}
}

// issueOverHTTP gives a mandate as a person does, so the broker adds the rules of the companies.
func issueOverHTTP(t *testing.T, b *broker, companies string) (rec *httptest.ResponseRecorder, token string) {
	t.Helper()
	rec = post(b, "/mandates", "Bearer "+danaSecret, fmt.Sprintf(`{"agent":"agent-1","agent_key":%q,"companies":%s,"expires_at":%q}`,
		mandate.FormatAgentKey(agentPublic), companies, time.Now().Add(time.Hour).Format(time.RFC3339)))
	var issued issueResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	return rec, issued.Mandate
}

// One mandate may allow an action at one company and not at the other.
func TestActionsOfEachCompany(t *testing.T) {
	b := newTestBroker(t)
	companyA, companyB := &fakeCompany{}, &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, companyA), "company-b": startCompany(t, companyB)}
	_, token := issueOverHTTP(t, b, `{"company-a":["read_claim","cancel_policy"],"company-b":["read_claim"]}`)

	for path, want := range map[string]int{
		"/companies/company-a/actions/cancel_policy": 200,
		"/companies/company-b/actions/cancel_policy": 403,
		"/companies/company-b/actions/read_claim":    200,
	} {
		wantAnswer(t, post(b, path, "Bearer "+token, ""), want, "")
	}
	if len(companyA.paths) != 1 || len(companyB.paths) != 1 {
		t.Errorf("company-a got %v, company-b got %v", companyA.paths, companyB.paths)
	}
}

// After the person signed, the company changes its rules. It can always become stricter, but it cannot
// give the agent more than the person agreed to.
func TestRulesChangeAfterSigning(t *testing.T) {
	const allow, ask, deny = policy.Allow, policy.NeedsApproval, policy.Deny
	tests := []struct {
		name          string
		before, after policy.Outcome
		wantStatus    int
	}{
		{"still allows", allow, allow, 200},
		{"still asks", ask, ask, 202},
		{"becomes less strict", ask, allow, 202},
		{"becomes stricter", allow, ask, 202},
		{"stops offering it, was allowed", allow, deny, 403},
		{"stops offering it, was asked", ask, deny, 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, company, _, _, _ := newAskingBroker(t)
			b.policy = policy.Policy{"company-a": {"cancel_policy": tt.before}}
			_, token := issueOverHTTP(t, b, `{"company-a":["cancel_policy"]}`)
			b.policy = policy.Policy{"company-a": {"cancel_policy": tt.after}}

			wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), tt.wantStatus, "")

			if reached := len(company.paths) != 0; reached != (tt.wantStatus == 200) {
				t.Errorf("the company got %v", company.paths)
			}
		})
	}

	// A new mandate gets the new rule.
	b, _, _, _, _ := newAskingBroker(t)
	b.policy = policy.Policy{"company-a": {"cancel_policy": allow}}
	_, token := issueOverHTTP(t, b, `{"company-a":["cancel_policy"]}`)
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 200, "")
}

// The person must hear that the company does not offer an action, and not get a mandate without it.
func TestIssueOnlyWhatTheCompanyOffers(t *testing.T) {
	b := newTestBroker(t)
	b.policy = policy.Policy{"company-a": {"read_claim": policy.Allow, "cancel_policy": policy.Deny}}
	for _, companies := range []string{
		`{"company-a":["read_claim","cancel_policy"]}`,
		`{"company-a":["read_claim","update_address"]}`,
		`{"company-a":["read_claim"],"company-b":["read_claim"]}`,
	} {
		rec, token := issueOverHTTP(t, b, companies)
		wantAnswer(t, rec, 400, "does not offer")
		if token != "" {
			t.Errorf("%s: got a mandate", companies)
		}
	}
}
