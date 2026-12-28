package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/authority"
	"agent-mandate/internal/form"
	"agent-mandate/internal/link"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
)

const (
	danaSecret  = "test-secret-of-dana"
	yossiSecret = "test-secret-of-yossi"
)

// allowAll leaves the decision to the mandate, for tests that are not about the policy.
var allowAll = policy.Policy{"company-a": everything, "company-b": everything, "company-x": everything}

var everything = policy.Rules{"read_claim": policy.Allow, "update_address": policy.Allow, "cancel_policy": policy.Allow}

// agentPublic and agentPrivate are the key pair of agent-1 in all the tests.
var agentPublic, agentPrivate, _ = ed25519.GenerateKey(nil)

// system is a broker and a real authority that talk over HTTP, as in the project.
type system struct {
	*broker
	home *authority.Authority // the person's side

	brokerServer, homeServer *httptest.Server
}

// newTestStore returns an empty database in a temporary folder.
func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Start(filepath.Join(t.TempDir(), "data", "test.db"))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newTestBroker returns a broker and an authority that knows dana and yossi.
func newTestBroker(t *testing.T) *system {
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

	forms, err := form.Load("../../companies")
	if err != nil {
		t.Fatal(err)
	}
	for _, company := range []string{"company-c", "company-x"} { // more companies that offer the same
		forms[company] = forms["company-a"]
	}

	db, homeDB := newTestStore(t), newTestStore(t)
	s := &system{
		broker: &broker{publicKey: publicKey, db: db, audit: audit.New(io.Discard, db), forms: forms, policy: allowAll},
		home:   &authority.Authority{Key: privateKey, People: people, DB: homeDB, Audit: audit.New(io.Discard, homeDB), Forms: forms, Policy: allowAll},
	}
	s.brokerServer = httptest.NewServer(s.routes())
	t.Cleanup(s.brokerServer.Close)
	s.homeServer = httptest.NewServer(s.home.BrokerHandler())
	t.Cleanup(s.homeServer.Close)
	if s.authority, err = link.NewClient(s.homeServer.URL); err != nil {
		t.Fatal(err)
	}
	s.home.Guards = map[string]string{}
	for _, company := range []string{"company-a", "company-b", "company-c", "company-d"} {
		s.home.Guards[company] = s.brokerServer.URL
	}
	return s
}

// usePolicy gives both programs the same file, as in the project.
func (s *system) usePolicy(rules policy.Policy) { s.policy, s.home.Policy = rules, rules }

// logBuffer collects what both programs write in their logs, also at the same moment.
type logBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func (l *logBuffer) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.text.Reset()
}

// logTo sends the log of both programs to l.
func (s *system) logTo(l *logBuffer) {
	s.audit, s.home.Audit = audit.New(l, s.db), audit.New(l, s.home.DB)
}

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

// handler returns the program that has this address: the authority for what a person does, and the broker for the
// rest. The path /approvals alone is at both, so a POST to it goes to the broker.
func (s *system) handler(req *http.Request) http.Handler {
	if req.URL.Path == "/forms" || strings.HasPrefix(req.URL.Path, "/mandates") || strings.HasPrefix(req.URL.Path, "/reports") || strings.HasPrefix(req.URL.Path, "/approvals") && req.URL.Path+req.Method != "/approvalsPOST" {
		return s.home.PeopleHandler()
	}
	return s.routes()
}

// post sends a signed request. The authority expects a person, and ignores the signature of the agent.
func post(s *system, path, authorization, body string) *httptest.ResponseRecorder {
	rec := send(s, path, authorization, body)
	s.reports.Wait() // so the test sees them
	return rec
}

// send is post without waiting for the reports. Many can run together.
func send(s *system, path, authorization, body string) *httptest.ResponseRecorder {
	req, rec := newAgentRequest(path, authorization, body), httptest.NewRecorder()
	s.handler(req).ServeHTTP(rec, req)
	return rec
}

func get(s *system, path, authorization string) *httptest.ResponseRecorder {
	req, rec := httptest.NewRequest("GET", path, nil), httptest.NewRecorder()
	req.Header.Set("Authorization", authorization)
	s.handler(req).ServeHTTP(rec, req)
	return rec
}
