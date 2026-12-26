package main

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
)

// fakeCompany remembers the requests that reached it.
type fakeCompany struct {
	paths   []string
	headers []http.Header
	bodies  []string

	facts []string // paths of the requests for facts, which are not actions
	claim string   // the status in the facts, "in review" if empty
}

func (f *fakeCompany) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		f.facts = append(f.facts, r.URL.Path)
		fmt.Fprintf(w, `{"company":"company-a","customer":"dana","claim":%q}`, cmp.Or(f.claim, "in review"))
		return
	}
	f.paths = append(f.paths, r.URL.Path)
	f.headers = append(f.headers, r.Header)
	body, _ := io.ReadAll(r.Body)
	f.bodies = append(f.bodies, string(body))
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"claim":"in review"}`))
}

func startCompany(t *testing.T, h http.Handler) string {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return server.URL
}

// allowed is the most that a mandate can say: these actions at all these companies, without asking.
func allowed(companies, actions []string) mandate.Companies {
	all := mandate.Companies{}
	for _, company := range companies {
		all[company] = map[string]mandate.Rule{}
		for _, action := range actions {
			all[company][action] = mandate.Allow
		}
	}
	return all
}

// issueFor returns the id and token of a mandate from dana that never asks. So if a test expects a
// question, it comes from the policy.
func issueFor(t *testing.T, b *broker, companies, actions []string) (id, token string) {
	t.Helper()
	id, token, err := mandate.Issue(mandate.Mandate{
		Person: "dana", Agent: "agent-1", AgentKey: agentPublic, Companies: allowed(companies, actions),
		ExpiresAt: time.Now().Add(time.Hour),
	}, b.privateKey)
	if err != nil {
		t.Fatal(err)
	}
	return id, token
}

func TestForwardOnlyWhenAllowed(t *testing.T) {
	b := newTestBroker(t)
	companyA, companyB := &fakeCompany{}, &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, companyA), "company-b": startCompany(t, companyB)}

	_, token := issueFor(t, b, []string{"company-a", "company-x"}, []string{"read_claim"})
	revokedID, revoked := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})
	if err := b.db.Revoke("dana", revokedID); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, authorization, company, action string
		wantStatus                           int
		wantBody                             string
	}{
		{"allowed", "Bearer " + token, "company-a", "read_claim", 200, `{"claim":"in review"}`},
		{"action not allowed", "Bearer " + token, "company-a", "cancel_policy", 403, `{"error":"action not allowed"}`},
		{"company not allowed", "Bearer " + token, "company-b", "read_claim", 403, `{"error":"company not allowed"}`},
		{"company without an address", "Bearer " + token, "company-x", "read_claim", 403, `{"error":"unknown company"}`},
		{"revoked", "Bearer " + revoked, "company-a", "read_claim", 403, `{"error":"mandate revoked"}`},
		{"no mandate", "", "company-a", "read_claim", 403, `{"error":"mandate is not valid"}`},
		{"a person's secret is not a mandate", "Bearer " + danaSecret, "company-a", "read_claim", 403, `{"error":"mandate is not valid"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			companyA.paths, companyB.paths = nil, nil
			var logged bytes.Buffer
			b.audit = audit.New(&logged, b.db)

			rec := post(b, "/companies/"+tt.company+"/actions/"+tt.action, tt.authorization, "")

			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.wantStatus || got != tt.wantBody {
				t.Errorf("got %d %s, want %d %s", rec.Code, got, tt.wantStatus, tt.wantBody)
			}
			wantReached, wantResult := 0, `"result":"deny"`
			if tt.wantStatus == 200 {
				wantReached, wantResult = 1, `"result":"allow"`
			}
			if got := len(companyA.paths) + len(companyB.paths); got != wantReached {
				t.Errorf("%d requests reached a company, want %d", got, wantReached)
			}
			if strings.Count(logged.String(), "\n") != 1 || !strings.Contains(logged.String(), wantResult) {
				t.Errorf("want one log line with %s, got %q", wantResult, &logged)
			}
			if strings.Contains(logged.String(), token) {
				t.Error("the log contains the token")
			}
		})
	}
}

// The agent asks for yossi in every place it can. The company is still asked about dana,
// and does not receive the mandate.
func TestCustomerComesFromTheMandate(t *testing.T) {
	b := newTestBroker(t)
	company := &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, company)}
	_, token := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})

	req := newAgentRequest("/companies/company-a/actions/read_claim?customer=yossi&person=yossi", "Bearer "+token, "")
	req.Header.Set("X-Customer", "yossi")
	b.routes().ServeHTTP(httptest.NewRecorder(), req)
	// In the body it is an unknown field, and nothing is sent.
	wantAnswer(t, post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, `{"customer":"yossi"}`), 400, "no details")

	if len(company.paths) != 1 || company.paths[0] != "/customers/dana/actions/read_claim" {
		t.Fatalf("company was asked for %v", company.paths)
	}
	if got := company.headers[0].Get("Authorization"); got != "" {
		t.Error("the company received the Authorization header")
	}
}

func TestForwardPassesTheBody(t *testing.T) {
	b := newTestBroker(t)
	company := &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, company)}
	_, token := issueFor(t, b, []string{"company-a"}, []string{"update_address"})

	const body = `{"address":"5 New Street"}`
	post(b, "/companies/company-a/actions/update_address", "Bearer "+token, body)
	if len(company.bodies) != 1 || company.bodies[0] != body {
		t.Errorf("company received %q, want %q", company.bodies, body)
	}

	rec := post(b, "/companies/company-a/actions/update_address", "Bearer "+token, strings.Repeat("a", maxBodySize+1))
	if rec.Code != 400 || len(company.bodies) != 1 {
		t.Errorf("too large: status = %d, %d requests reached the company, want 400 and 1", rec.Code, len(company.bodies))
	}
}

func TestForwardDoesNotFollowRedirects(t *testing.T) {
	b := newTestBroker(t)
	other := &fakeCompany{}
	otherURL := startCompany(t, other)
	b.companies = map[string]string{"company-a": startCompany(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherURL+"/customers/yossi/actions/read_claim", http.StatusTemporaryRedirect)
	}))}
	_, token := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})

	post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, "")

	if len(other.paths) != 0 {
		t.Errorf("the broker followed a redirect to %v", other.paths)
	}
}

func TestCompanyIsDown(t *testing.T) {
	b := newTestBroker(t)
	server := httptest.NewServer(&fakeCompany{})
	server.Close()
	b.companies = map[string]string{"company-a": server.URL}
	_, token := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})

	rec := post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, "")
	if want := `{"error":"the company did not answer"}`; rec.Code != 502 || strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("got %d %s, want 502 %s", rec.Code, rec.Body, want)
	}
}

func TestParseCompanies(t *testing.T) {
	got, err := parseCompanies(`{"company-a":"http://company-a:8080"}`)
	if err != nil || got["company-a"] != "http://company-a:8080" {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := parseCompanies(""); err != nil || len(got) != 0 {
		t.Errorf("empty text: got %v, %v", got, err)
	}
	for _, bad := range []string{`hello`, `{"company-a":""}`, `{"company-a":"company-a:8080"}`, `{"company-a":"file:///etc"}`} {
		if _, err := parseCompanies(bad); err == nil {
			t.Errorf("parseCompanies(%s) accepted a bad value", bad)
		}
	}
}

// Each company decides about its own actions: the same mandate and the same action, two answers.
func TestEachCompanyHasItsOwnRules(t *testing.T) {
	b := newTestBroker(t)
	companyA, companyB := &fakeCompany{}, &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, companyA), "company-b": startCompany(t, companyB), "company-c": startCompany(t, companyB)}
	b.policy = policy.Policy{
		"company-a": {"cancel_policy": policy.NeedsApproval, "read_claim": policy.Deny},
		"company-b": {"cancel_policy": policy.Allow},
	}
	_, token := issueFor(t, b, []string{"company-a", "company-b", "company-c"}, allActions)

	tests := []struct {
		company, action string
		wantStatus      int
		wantBody        string
	}{
		{"company-a", "cancel_policy", 202, "waiting for approval"},
		{"company-b", "cancel_policy", 200, ""},
		{"company-a", "read_claim", 403, "denied by the policy"},
		{"company-b", "read_claim", 403, "action is not in the policy"},
		{"company-c", "cancel_policy", 403, "company is not in the policy"},
	}
	for _, tt := range tests {
		t.Run(tt.company+" "+tt.action, func(t *testing.T) {
			companyA.paths, companyB.paths = nil, nil

			wantAnswer(t, post(b, "/companies/"+tt.company+"/actions/"+tt.action, "Bearer "+token, ""), tt.wantStatus, tt.wantBody)

			wantReached := 0
			if tt.wantStatus == 200 {
				wantReached = 1
			}
			if got := len(companyA.paths) + len(companyB.paths); got != wantReached {
				t.Errorf("%d actions reached a company, want %d", got, wantReached)
			}
		})
	}
}
