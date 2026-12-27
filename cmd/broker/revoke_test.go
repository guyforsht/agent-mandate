package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/authority"
	"agent-mandate/internal/mandate"
)

// TestWholeProcess follows one mandate from the moment it is issued until it is revoked.
func TestWholeProcess(t *testing.T) {
	b := newTestBroker(t)
	var logged logBuffer
	b.logTo(&logged)

	rec := post(b, "/mandates", "Bearer "+danaSecret, fmt.Sprintf(
		`{"agent":"agent-1","agent_key":%q,"companies":%s,"expires_at":%q}`,
		mandate.FormatAgentKey(agentPublic),
		toJSON(choices(b, map[string][]string{"company-a": {"read_claim"}, "company-b": {"read_claim"}})),
		time.Now().Add(time.Hour).Format(time.RFC3339)))
	var issued authority.Issued
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil || rec.Code != 201 {
		t.Fatalf("issue: status = %d, body = %s, error = %v", rec.Code, rec.Body, err)
	}

	wantAtBoth := func(when string, want verifyResponse) {
		t.Helper()
		for _, company := range []string{"company-a", "company-b"} {
			body := fmt.Sprintf(`{"mandate":%q,"company":%q,"action":"read_claim"}`, issued.Mandate, company)
			var got verifyResponse
			if err := json.Unmarshal(post(b, "/verify", "", body).Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s, at %s: %+v, want %+v", when, company, got, want)
			}
		}
	}
	revoke := func(authorization string, wantStatus int) {
		t.Helper()
		if rec := post(b, "/mandates/"+issued.ID+"/revoke", authorization, ""); rec.Code != wantStatus {
			t.Errorf("revoke: status = %d, want %d", rec.Code, wantStatus)
		}
	}
	allowed := verifyResponse{true, "allowed"}

	wantAtBoth("after issuing", allowed)

	// The agent has the mandate itself, but that does not let it revoke.
	revoke("", 401)
	revoke("Bearer "+issued.Mandate, 401)
	wantAtBoth("after a revoke without a secret", allowed)

	revoke("Bearer "+yossiSecret, 200)
	wantAtBoth("after yossi tried to revoke", allowed)

	revoke("Bearer "+danaSecret, 200)
	wantAtBoth("after dana revoked", verifyResponse{false, "mandate revoked"})

	// 1 issued + 8 decisions + 2 refused revokes + 2 accepted revokes.
	if got := strings.Count(logged.String(), "\n"); got != 13 {
		t.Errorf("log has %d lines, want 13:\n%s", got, &logged)
	}
	for name, secret := range map[string]string{"token": issued.Mandate, "dana's secret": danaSecret} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log contains the %s", name)
		}
	}
}

// If the database cannot be used, nothing is allowed and a revoke is not confirmed.
func TestDatabaseIsDown(t *testing.T) {
	b := newTestBroker(t)
	company := &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, company)}
	id, token := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})

	b.home.DB.Close()
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 403, "cannot check revocation")
	b.db.Close()

	rec := post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, "")
	if want := `{"error":"cannot check whether the proof was used"}`; rec.Code != 403 || strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("got %d %s, want 403 %s", rec.Code, rec.Body, want)
	}
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
	if rec := post(b, "/mandates/"+id+"/revoke", "Bearer "+danaSecret, ""); rec.Code != 500 {
		t.Errorf("revoke: status = %d, want 500", rec.Code)
	}
}

// Revokes can be checked but the log cannot be written: nothing is allowed without a log line,
// and dana can still revoke.
func TestLogIsDown(t *testing.T) {
	b := newTestBroker(t)
	company := &fakeCompany{}
	b.companies = map[string]string{"company-a": startCompany(t, company)}
	id, token := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})
	closed := newTestStore(t)
	closed.Close()
	b.audit, b.home.Audit = audit.New(io.Discard, closed), audit.New(io.Discard, closed)

	rec := post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, "")
	if want := `{"error":"cannot log the decision"}`; rec.Code != 403 || strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("got %d %s, want 403 %s", rec.Code, rec.Body, want)
	}
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
	rec = post(b, "/mandates", "Bearer "+danaSecret, issueBody(b, "read_claim", time.Hour, ""))
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "mandate\":") {
		t.Errorf("issue: got %d %s, want 500 without a mandate", rec.Code, rec.Body)
	}
	if rec := post(b, "/mandates/"+id+"/revoke", "Bearer "+danaSecret, ""); rec.Code != 200 {
		t.Errorf("revoke: status = %d, want 200", rec.Code)
	}
	if revoked, err := b.home.DB.IsRevoked("dana", id); err != nil || !revoked {
		t.Errorf("IsRevoked = %v, %v, want true", revoked, err)
	}
}

func TestRevokeAnswer(t *testing.T) {
	rec := post(newTestBroker(t), "/mandates/no-such-id/revoke", "Bearer "+danaSecret, "")
	want := `{"id":"no-such-id","status":"revoke recorded"}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("response = %s, want %s", got, want)
	}
}

func TestUnreadableRequestIsLogged(t *testing.T) {
	b := newTestBroker(t)
	var logged logBuffer
	b.logTo(&logged)

	post(b, "/verify", "", "hello")
	if !strings.Contains(logged.String(), `"result":"deny"`) {
		t.Errorf("no deny in the log: %q", &logged)
	}
}
