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
	s, err := openStore(filepath.Join(t.TempDir(), "data", "broker.db"))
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
	return fmt.Sprintf(`{"agent":"agent-1","agent_key":%q,"companies":["company-a"],"actions":[%q],"expires_at":%q%s}`,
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
