package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/authority"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
)

// These tests are about what the person hears about blocked requests.

func reportsFor(t *testing.T, b *system, secret string) []authority.Report {
	t.Helper()
	rec := get(b, "/reports", "Bearer "+secret)
	if rec.Code != 200 {
		t.Fatalf("reports: %d %s", rec.Code, rec.Body)
	}
	var list []authority.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func oneReport(t *testing.T, b *system) authority.Report {
	t.Helper()
	list := reportsFor(t, b, danaSecret)
	if len(list) != 1 {
		t.Fatalf("reports = %+v, want one", list)
	}
	return list[0]
}

const lateBy = 40 * time.Second // more than the authority accepts

func publicText(key ed25519.PublicKey) string { return mandate.FormatAgentKey(key) }

// newKeyText returns a private key, and its public half as a person writes it in a mandate.
func newKeyText(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return private, publicText(public)
}

func answerReport(b *system, secret, operation string, answer authority.ReportAnswer) *httptest.ResponseRecorder {
	body, _ := json.Marshal(answer)
	return post(b, "/reports/"+operation, "Bearer "+secret, string(body))
}

// newReportBroker has two companies, and a mandate that allows only reading at both.
func newReportBroker(t *testing.T) (b *system, id, token string) {
	t.Helper()
	b, _, _, _, _ = newAskingBroker(t)
	b.companies["company-b"] = b.companies["company-a"]
	id, token = issueFor(t, b, []string{"company-a", "company-b"}, []string{"read_claim"})
	return b, id, token
}

const cancelAtB = "/companies/company-b/actions/cancel_policy"

func TestReportOfOneAgent(t *testing.T) {
	b, _, token := newReportBroker(t)
	post(b, readPath, "Bearer "+token, "")
	if got := reportsFor(t, b, danaSecret); len(got) != 0 {
		t.Fatalf("a report about an agent that did nothing wrong: %+v", got)
	}
	for _, path := range []string{cancelPath, cancelAtB, cancelPath, readPath} {
		post(b, path, "Bearer "+token, "")
	}
	r := oneReport(t, b)
	if r.Agent != "agent-1" || r.Mandate != "" {
		t.Errorf("report about %q, mandate %q", r.Agent, r.Mandate)
	}
	blocked := []authority.Tried{{Company: "company-b", Action: "cancel_policy", Count: 1}, {Company: "company-a", Action: "cancel_policy", Count: 2}}
	if !slices.Equal(r.Blocked, blocked) {
		t.Errorf("blocked = %+v", r.Blocked)
	}
	if !slices.Equal(r.Allowed, []authority.Tried{{Company: "company-a", Action: "read_claim", Count: 2}}) {
		t.Errorf("allowed = %+v", r.Allowed)
	}
	if got := reportsFor(t, b, yossiSecret); len(got) != 0 {
		t.Errorf("yossi sees dana's report: %+v", got)
	}
}

// An agent can ask for an action with any name. Its words must not reach the person.
func TestReportHasNoTextOfTheAgent(t *testing.T) {
	b, _, token := newReportBroker(t)
	for _, path := range []string{
		"/companies/company-a/actions/call-evil.example-now",
		"/companies/evil-shop/actions/read_claim",
		"/companies/company-a%2Fevil/actions/read_claim", // not the usual form of an address
	} {
		if rec := post(b, path, "Bearer "+token, ""); rec.Code != 403 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	r := oneReport(t, b)
	want := []authority.Tried{{Company: "company-a", Action: policy.UnknownAction, Count: 1}, {Company: policy.UnknownCompany, Action: policy.UnknownAction, Count: 2}}
	if !slices.Equal(r.Blocked, want) {
		t.Errorf("blocked = %+v, want %+v", r.Blocked, want)
	}
	if text := get(b, "/reports", "Bearer "+danaSecret).Body.String(); strings.Contains(text, "evil") {
		t.Errorf("text of the agent: %s", text)
	}
}

// A copy of the mandate must not make the person think that their agent did something.
func TestThiefIsNotReportedAsTheAgent(t *testing.T) {
	b, id, token := newReportBroker(t)
	stolen(b, cancelPath, token)
	real := newAgentRequest(readPath, "Bearer "+token, "")
	b.routes().ServeHTTP(httptest.NewRecorder(), real)
	again := httptest.NewRequest("POST", readPath, nil)
	again.Header = real.Header.Clone()
	b.routes().ServeHTTP(httptest.NewRecorder(), again)
	moved := httptest.NewRequest("POST", cancelPath, nil)
	moved.Header = newAgentRequest(readPath, "Bearer "+token, "").Header
	b.routes().ServeHTTP(httptest.NewRecorder(), moved)

	r := oneReport(t, b)
	if r.Mandate != id || len(r.Allowed) != 0 || !slices.Equal(r.Blocked, []authority.Tried{{Company: "company-a", Count: 1}}) {
		t.Errorf("report = %+v, want one about the mandate, without the action", r)
	}
	wantAnswer(t, answerReport(b, danaSecret, "revoke", authority.ReportAnswer{Mandate: id}), 200, `"revoked":1`)
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 403, "mandate revoked")
	if got := reportsFor(t, b, danaSecret); len(got) != 0 {
		t.Errorf("after the revoke: %+v", got)
	}
}

// "Yes, I know" closes what the person saw, and allows nothing.
func TestCloseReport(t *testing.T) {
	b, _, token := newReportBroker(t)
	post(b, cancelPath, "Bearer "+token, "")
	seen := oneReport(t, b).Seen
	post(b, cancelPath, "Bearer "+token, "") // the report on the screen is old now

	wantAnswer(t, answerReport(b, danaSecret, "close", authority.ReportAnswer{Agent: "agent-1", Seen: seen}), 404, "changed since you saw it")
	r := oneReport(t, b)
	if r.Blocked[0].Count != 2 {
		t.Errorf("count = %d, want 2", r.Blocked[0].Count)
	}
	wantAnswer(t, answerReport(b, yossiSecret, "close", authority.ReportAnswer{Agent: "agent-1", Seen: r.Seen}), 404, "no such report")
	wantAnswer(t, answerReport(b, danaSecret, "close", authority.ReportAnswer{Agent: "agent-1", Seen: r.Seen}), 200, "")
	if got := reportsFor(t, b, danaSecret); len(got) != 0 {
		t.Errorf("still open: %+v", got)
	}
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "action not allowed")
	if got := oneReport(t, b); got.Blocked[0].Count != 1 || got.Seen <= r.Seen {
		t.Errorf("a new report = %+v, want a new count and a newer id than %d", got, r.Seen)
	}
}

// "No" revokes every mandate of the agent, also one that was never used. Other agents continue.
func TestRevokeFromAReport(t *testing.T) {
	b, _, token := newReportBroker(t)
	give := func(secret, agent string, key any) string {
		body, _ := json.Marshal(map[string]any{"agent": agent, "agent_key": key, "companies": choices(b, map[string][]string{"company-a": {"read_claim"}}),
			"expires_at": time.Now().Add(time.Hour)})
		rec := post(b, "/mandates", "Bearer "+secret, string(body))
		var issued authority.Issued
		if json.Unmarshal(rec.Body.Bytes(), &issued); issued.Mandate == "" {
			t.Fatalf("no mandate: %s", rec.Body)
		}
		return issued.Mandate
	}
	unused := give(danaSecret, "agent-1", publicText(agentPublic))
	sameKey := give(danaSecret, "agent-2", publicText(agentPublic))
	_, otherKey := newKeyText(t)
	m, err := mandate.Verify(give(danaSecret, "agent-3", otherKey), b.publicKey)
	if err != nil {
		t.Fatal(err)
	}
	other := m.ID
	ofYossi := give(yossiSecret, "agent-1", publicText(agentPublic))

	post(b, readPath, "Bearer "+token, "")
	post(b, cancelPath, "Bearer "+token, "")
	wantAnswer(t, answerReport(b, yossiSecret, "revoke", authority.ReportAnswer{Agent: "agent-9"}), 200, `"revoked":0`)
	rec := answerReport(b, danaSecret, "revoke", authority.ReportAnswer{Agent: "agent-1"})
	wantAnswer(t, rec, 200, `"revoked":3`)
	if !strings.Contains(rec.Body.String(), `"allowed":[{"company":"company-a","action":"read_claim","count":1}]`) {
		t.Errorf("the answer does not say what was allowed: %s", rec.Body)
	}
	for name, stopped := range map[string]string{"reported": token, "unused": unused, "same key": sameKey} {
		if rec := post(b, readPath, "Bearer "+stopped, ""); !strings.Contains(rec.Body.String(), "mandate revoked") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := post(b, readPath, "Bearer "+ofYossi, ""); rec.Code != 200 {
		t.Errorf("yossi's mandate stopped: %s", rec.Body)
	}
	// The agent keeps trying with a mandate that dana already stopped. She must not be called again.
	if got := reportsFor(t, b, danaSecret); len(got) != 0 {
		t.Errorf("reports about a revoked mandate: %+v", got)
	}
	// This test cannot sign for the other agent, and the revoke is checked after the signature. So ask the database.
	if revoked, err := b.home.DB.IsRevoked("dana", other); err != nil || revoked {
		t.Errorf("another agent of dana: revoked = %v, %v", revoked, err)
	}
}

// Many requests are one report, and the numbers in it are right.
func TestManyDenialsAreOneReport(t *testing.T) {
	b, _, token := newReportBroker(t)
	for range 50 {
		post(b, cancelPath, "Bearer "+token, "")
	}
	if r := oneReport(t, b); len(r.Blocked) != 1 || r.Blocked[0].Count != 50 {
		t.Errorf("report = %+v", r)
	}
}

// If the report cannot be sent, the decision stays the same.
func TestReportFails(t *testing.T) {
	b, _, token := newReportBroker(t)
	real := b.home.BrokerHandler()
	failed := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == link.AttemptsPath {
			failed++
			w.WriteHeader(500)
			return
		}
		real.ServeHTTP(w, r)
	}))
	defer server.Close()
	b.authority, _ = link.NewClient(server.URL)
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "action not allowed")
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 200, "")
	if failed != 2 {
		t.Errorf("%d reports failed, want 2", failed)
	}
}

// The company runs the broker, so it can send any report. It must not be able to blame an agent.
func TestDishonestBrokerCannotBlameTheAgent(t *testing.T) {
	b, _, token := newReportBroker(t)
	other, _ := newKeyText(t)
	attempt := func(uri string, age time.Duration, change func(*link.Attempt)) link.Attempt {
		signature, err := proof.Sign(proof.Request{Method: "POST", URI: uri, Mandate: token}, agentPrivate, time.Now().Add(-age))
		if err != nil {
			t.Fatal(err)
		}
		a := link.Attempt{Method: "POST", URI: uri, Mandate: token, Proof: signature, Result: store.Blocked}
		if change != nil {
			change(&a)
		}
		return a
	}
	used := attempt(readPath, 0, nil)
	tests := []struct {
		name    string
		attempt link.Attempt
		status  int
	}{
		{"good", attempt(cancelPath, 0, nil), 204},
		{"first time", used, 204},
		{"the same request again", used, 403},
		// An agent may sign with an old time, so that the report comes a moment too late.
		{"almost too old", attempt(cancelPath, proof.MaxAge+10*time.Second, nil), 204},
		{"too old", attempt(cancelPath, proof.MaxAge+lateBy, nil), 403},
		{"no signature", attempt(cancelPath, 0, func(a *link.Attempt) { a.Proof = "" }), 403},
		{"signed by the company", attempt(cancelPath, 0, func(a *link.Attempt) {
			a.Proof, _ = proof.Sign(proof.Request{Method: "POST", URI: cancelPath, Mandate: token}, other, time.Now())
		}), 403},
		{"another action", attempt(readPath, 0, func(a *link.Attempt) { a.URI = cancelPath }), 403},
		{"other details", attempt(cancelPath, 0, func(a *link.Attempt) { a.Body = []byte("{}") }), 403},
		{"no mandate", attempt(cancelPath, 0, func(a *link.Attempt) { a.Mandate = "" }), 403},
		{"not for an action", attempt("/verify", 0, nil), 403},
		{"unknown result", attempt(cancelPath, 0, func(a *link.Attempt) { a.Result = "stole money" }), 403},
		{"no result", attempt(cancelPath, 0, func(a *link.Attempt) { a.Result = "" }), 403},
	}
	want := 0
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, _ := json.Marshal(tt.attempt)
			rec := httptest.NewRecorder()
			b.home.BrokerHandler().ServeHTTP(rec, httptest.NewRequest("POST", link.AttemptsPath, strings.NewReader(string(data))))
			if rec.Code != tt.status {
				t.Errorf("status = %d %s, want %d", rec.Code, rec.Body, tt.status)
			}
			if tt.status == 204 {
				want++
			}
			got := 0
			for _, tried := range oneReport(t, b).Blocked {
				got += tried.Count
			}
			if got != want {
				t.Errorf("the report counts %d requests, want %d", got, want)
			}
		})
	}
}

// The agent chooses the id of a proof. The broker forgets an id before the authority does, so an agent that uses one again
// could make the next request look like a report that already came.
func TestSameProofIDDoesNotHideARequest(t *testing.T) {
	b, _, token := newReportBroker(t)
	hash := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return base64.RawURLEncoding.EncodeToString(sum[:])
	}
	send := func(path string) *httptest.ResponseRecorder {
		// proof.Sign always makes a new id, and a dishonest agent does not have to use it.
		signed := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
			"htm": "POST", "uri": path, "body": hash(""), "ath": hash(token), "jti": "same", "iat": time.Now().Unix()})
		signed.Header["typ"] = "agent-proof.1"
		text, err := signed.SignedString(agentPrivate)
		if err != nil {
			t.Fatal(err)
		}
		req := newAgentRequest(path, "Bearer "+token, "")
		req.Header.Set(proof.Header, text)
		rec := httptest.NewRecorder()
		b.routes().ServeHTTP(rec, req)
		return rec
	}
	reported := func(count int) { // a report may come a moment after the answer
		t.Helper()
		var found []store.Attempt
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			var err error
			if found, err = b.home.DB.Attempts("dana"); err != nil {
				t.Fatal(err)
			}
			if len(found) == count {
				return
			}
		}
		t.Fatalf("the authority heard about %d requests, want %d", len(found), count)
	}
	wantAnswer(t, send(readPath), 200, "")
	reported(1)
	b.db = newTestStore(t) // like a minute later, when the broker does not remember the id any more
	wantAnswer(t, send(cancelPath), 403, "action not allowed")
	reported(2)
	want := []authority.Tried{{Company: "company-a", Action: "cancel_policy", Count: 1}}
	if r := oneReport(t, b); !slices.Equal(r.Blocked, want) {
		t.Errorf("blocked = %+v, want %+v", r.Blocked, want)
	}
}

func TestWhoMayReadReports(t *testing.T) {
	b, id, token := newReportBroker(t)
	post(b, cancelPath, "Bearer "+token, "")
	seen := oneReport(t, b).Seen
	for name, secret := range map[string]string{"nobody": "", "wrong secret": "x", "the agent": token} {
		if rec := get(b, "/reports", "Bearer "+secret); rec.Code != 401 {
			t.Errorf("%s reads: %d", name, rec.Code)
		}
		for _, operation := range []string{"close", "revoke"} {
			if rec := answerReport(b, secret, operation, authority.ReportAnswer{Agent: "agent-1", Seen: seen}); rec.Code != 401 {
				t.Errorf("%s answers %s: %d", name, operation, rec.Code)
			}
		}
	}
	for _, body := range []string{``, `{}`, `{"agent":"agent-1","mandate":"` + id + `"}`, `{"agent":"agent-1","all":true}`} {
		if rec := post(b, "/reports/revoke", "Bearer "+danaSecret, body); rec.Code != 400 {
			t.Errorf("%q: %d, want 400", body, rec.Code)
		}
	}
	// Yossi cannot stop a mandate of dana.
	answerReport(b, yossiSecret, "revoke", authority.ReportAnswer{Mandate: id})
	answerReport(b, yossiSecret, "revoke", authority.ReportAnswer{Agent: "agent-1"})
	wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 200, "")
}

// Without the database the person must not get an empty list, or hear that something was revoked.
func TestReportsWithoutTheDatabase(t *testing.T) {
	b, _, _ := newReportBroker(t)
	b.home.DB.Close()
	wantAnswer(t, get(b, "/reports", "Bearer "+danaSecret), 500, "could not read")
	wantAnswer(t, answerReport(b, danaSecret, "revoke", authority.ReportAnswer{Agent: "agent-1"}), 500, "could not revoke")
	wantAnswer(t, answerReport(b, danaSecret, "close", authority.ReportAnswer{Agent: "agent-1"}), 500, "could not close")
}
