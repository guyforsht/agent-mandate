package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
)

// TestWholeProcess follows one mandate from the moment it is issued until it is revoked.
func TestWholeProcess(t *testing.T) {
	b := newTestBroker(t)
	var logged bytes.Buffer
	b.audit = audit.New(&logged)

	rec := post(b, "/mandates", "Bearer "+danaSecret, fmt.Sprintf(
		`{"agent":"agent-1","companies":["company-a","company-b"],"actions":["read_claim"],"expires_at":%q}`,
		time.Now().Add(time.Hour).Format(time.RFC3339)))
	var issued issueResponse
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

func TestRevokeAnswer(t *testing.T) {
	rec := post(newTestBroker(t), "/mandates/no-such-id/revoke", "Bearer "+danaSecret, "")
	want := `{"id":"no-such-id","status":"revoke recorded"}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("response = %s, want %s", got, want)
	}
}

func TestUnreadableRequestIsLogged(t *testing.T) {
	b := newTestBroker(t)
	var logged bytes.Buffer
	b.audit = audit.New(&logged)

	post(b, "/verify", "", "hello")
	if !strings.Contains(logged.String(), `"result":"deny"`) {
		t.Errorf("no deny in the log: %q", &logged)
	}
}
