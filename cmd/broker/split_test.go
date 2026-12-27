package main

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/link"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/web"
)

// These tests are about the split: the broker checks, and only the authority signs.

// The program of the broker must not contain the code of the person's side.
func TestBrokerDoesNotContainTheAuthority(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("cannot run go list: %v", err)
	}
	if strings.Contains(string(out), "agent-mandate/internal/authority") {
		t.Error("the broker contains the authority")
	}
}

func sendApproval(b *system, token string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(link.Approval{Approval: token})
	return post(b, link.ApprovalsPath, "", string(body))
}

// yes is a good approval by dana for cancelling at company-a, except for what change does.
func yes(t *testing.T, b *system, mandateID string, key ed25519.PrivateKey, change func(*approval.Approval)) string {
	t.Helper()
	a := approval.Approval{ID: "r-1", MandateID: mandateID, Person: "dana", Company: "company-a",
		Action: "cancel_policy", Claim: "in review", Meaning: b.forms.Meaning("company-a", "cancel_policy"), ExpiresAt: time.Now().Add(approval.MaxAge)}
	if change != nil {
		change(&a)
	}
	token, err := approval.Sign(a, key)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestApprovalAtTheBroker(t *testing.T) {
	_, companyKey, _ := ed25519.GenerateKey(nil)
	tests := []struct {
		name   string
		token  func(t *testing.T, b *system, id, mandate string) string
		status int
		reason string
	}{
		{"good", func(t *testing.T, b *system, id, _ string) string { return yes(t, b, id, b.home.Key, nil) }, 200, ""},
		{"signed by the company", func(t *testing.T, b *system, id, _ string) string { return yes(t, b, id, companyKey, nil) }, 403, "approval is not valid"},
		{"signed by the agent", func(t *testing.T, b *system, id, _ string) string { return yes(t, b, id, agentPrivate, nil) }, 403, "approval is not valid"},
		{"the mandate itself", func(_ *testing.T, _ *system, _, mandate string) string { return mandate }, 403, "approval is not valid"},
		{"empty", func(*testing.T, *system, string, string) string { return "" }, 403, "approval is not valid"},
		{"expired", func(t *testing.T, b *system, id, _ string) string {
			return yes(t, b, id, b.home.Key, func(a *approval.Approval) { a.ExpiresAt = time.Now().Add(-time.Second) })
		}, 403, "approval is not valid"},
		{"details of another action", func(t *testing.T, b *system, id, _ string) string {
			return yes(t, b, id, b.home.Key, func(a *approval.Approval) { a.Details = `{"address":"x"}` })
		}, 403, "no details"},
		{"company without an address", func(t *testing.T, b *system, id, _ string) string {
			return yes(t, b, id, b.home.Key, func(a *approval.Approval) { a.Company = "company-b" })
		}, 403, "unknown company"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, company, logged, id, token := newAskingBroker(t)
			sent := tt.token(t, b, id, token)
			wantAnswer(t, sendApproval(b, sent), tt.status, tt.reason)
			want := 0
			if tt.status == 200 {
				want = 1
			}
			if len(company.paths) != want {
				t.Errorf("%d requests reached the company, want %d", len(company.paths), want)
			}
			if sent != "" && strings.Contains(logged.String(), sent) {
				t.Error("the log contains the approval")
			}
			if tt.status != 200 && !strings.Contains(logged.String(), `"result":"deny"`) {
				t.Errorf("no deny in the log: %s", logged)
			}
		})
	}
}

func TestApprovalWorksOnce(t *testing.T) {
	b, company, _, id, _ := newAskingBroker(t)
	token := yes(t, b, id, b.home.Key, nil)
	wantAnswer(t, sendApproval(b, token), 200, "")
	wantAnswer(t, sendApproval(b, token), 403, "the approval was already used")
	if len(company.paths) != 1 {
		t.Errorf("%d requests reached the company, want 1", len(company.paths))
	}
}

// Reading the claim is slow, so an approval that was good when it arrived can expire before the last check.
func TestRecheckExpired(t *testing.T) {
	b, _, _, id, _ := newAskingBroker(t)
	a := approval.Approval{ID: "r", MandateID: id, Person: "dana", Company: "company-a", Action: "cancel_policy",
		Meaning: b.forms.Meaning("company-a", "cancel_policy"), Claim: "in review", ExpiresAt: time.Now()}
	if got, _ := b.recheck(t.Context(), a); got.Outcome != policy.Deny || got.Reason != "the approval expired" {
		t.Errorf("got %+v", got)
	}
}

// Dana revokes at the last moment. Each side stops it alone, also if the other one does not.
func TestRevokedAfterTheYes(t *testing.T) {
	b, company, _, id, token := newAskingBroker(t)
	request := ask(t, b, token, cancelPath, "")
	signed := yes(t, b, id, b.home.Key, nil)
	if err := b.home.DB.Revoke("dana", id); err != nil {
		t.Fatal(err)
	}
	wantAnswer(t, sendApproval(b, signed), 403, "mandate revoked")
	b.brokerServer.Close() // so this answer comes from the authority
	wantAnswer(t, post(b, "/approvals/"+request+"/approve", "Bearer "+danaSecret, ""), 403, "mandate revoked")
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
}

// The agent knows the id of the question. It must not be able to use it up with a proof of the same id.
func TestAgentCannotUseUpAnApproval(t *testing.T) {
	b, _, _, id, token := newAskingBroker(t)
	request := ask(t, b, token, cancelPath, "")
	if first, err := b.db.UseProof(id, request, time.Now().Add(time.Hour)); err != nil || !first { // what a proof with this id does
		t.Fatal(first, err)
	}
	wantAnswer(t, post(b, "/approvals/"+request+"/approve", "Bearer "+danaSecret, ""), 200, "")
}

// Without a clear answer from the authority nothing is allowed, and nobody is asked.
func TestAuthorityGivesNoAnswer(t *testing.T) {
	text := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(body))
		}
	}
	for name, h := range map[string]http.HandlerFunc{
		"error":                 text(500, `{"error":"x"}`),
		"error with an answer":  text(500, `{"revoked":false}`),
		"empty":                 text(200, ``),
		"not JSON":              text(200, `no`),
		"no answer inside":      text(200, `{}`),
		"null":                  text(200, `{"revoked":null}`),
		"about another mandate": text(200, `{"mandate":"m-x","revoked":false}`),
		"about it, but no answer": func(w http.ResponseWriter, r *http.Request) {
			var query link.RevocationQuery
			json.NewDecoder(r.Body).Decode(&query)
			web.WriteJSON(w, 200, map[string]string{"mandate": query.Mandate})
		},
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/other", 307) },
	} {
		t.Run(name, func(t *testing.T) {
			b, company, _, _, token := newAskingBroker(t)
			server := httptest.NewServer(h)
			defer server.Close()
			b.authority, _ = link.NewClient(server.URL)
			wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 403, "cannot check revocation")
			if len(company.paths) != 0 {
				t.Error("the request reached the company")
			}
		})
	}

	t.Run("down", func(t *testing.T) {
		b, company, _, _, token := newAskingBroker(t)
		b.homeServer.Close()
		wantAnswer(t, post(b, readPath, "Bearer "+token, ""), 403, "cannot check revocation")
		wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "cannot check revocation")
		if len(company.paths) != 0 {
			t.Error("a request reached the company")
		}
	})
	t.Run("cannot ask", func(t *testing.T) {
		b, company, _, _, token := newAskingBroker(t)
		real := b.home.BrokerHandler()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == link.QuestionsPath {
				w.WriteHeader(500)
				return
			}
			real.ServeHTTP(w, r)
		}))
		defer server.Close()
		b.authority, _ = link.NewClient(server.URL)
		wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "cannot ask the person")
		if len(company.paths) != 0 {
			t.Error("the request reached the company")
		}
	})
}

// A stranger must not be able to make the broker call the authority again and again. With a real mandate the person
// must hear about it, so that is one short report in a minute, and never a question or a check of a revoke.
func TestAuthorityIsAskedOnlyAboutRealRequests(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked = append(asked, r.URL.Path) }))
	defer server.Close()
	b.authority, _ = link.NewClient(server.URL)
	for range 20 {
		post(b, readPath, "Bearer nonsense", "")
	}
	if len(asked) != 0 {
		t.Errorf("without a real mandate the authority got %v", asked)
	}
	for range 20 {
		stolen(b, readPath, token)
	}
	if !slices.Equal(asked, []string{link.AttemptsPath}) {
		t.Errorf("the authority got %v, want one report", asked)
	}
}

// Dana approved, and the broker is down. She must hear that nobody knows, and the yes is used up.
func TestBrokerIsDownWhenApproving(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")
	b.brokerServer.Close()
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 502, "not known what happened")
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 404, "no such request")
	if len(company.paths) != 0 || !strings.Contains(logged.String(), `"result":"unknown"`) {
		t.Errorf("%d sent, log: %s", len(company.paths), logged)
	}
}

// The company runs the broker, so it can send any question to the authority. It must not be able to ask dana
// about something that her agent did not ask for.
func TestDishonestBrokerCannotInventAQuestion(t *testing.T) {
	const body = `{"address":"5 New Street"}`
	b, _, _, _, token := newAskingBroker(t)
	_, narrow := issueFor(t, b, []string{"company-a"}, []string{"update_address"})
	_, companyKey, _ := ed25519.GenerateKey(nil)

	// question is good, except for what change does after the signature.
	question := func(token, uri, body string, key ed25519.PrivateKey, change func(*link.Question)) link.Question {
		signature, err := proof.Sign(proof.Request{Method: "POST", URI: uri, Body: []byte(body), Mandate: token}, key, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		q := link.Question{Method: "POST", URI: uri, Body: []byte(body), Mandate: token, Proof: signature, Claim: "approved"}
		if change != nil {
			change(&q)
		}
		return q
	}
	used := question(token, addressPath, `{"address":"used"}`, agentPrivate, nil)

	tests := []struct {
		name     string
		question link.Question
		status   int
		reason   string
	}{
		{"good", question(token, addressPath, body, agentPrivate, nil), 202, ""},
		{"first use", used, 202, ""},
		{"the same request again", used, 403, "the proof was already used"},
		{"signed by the company", question(token, cancelPath, "", companyKey, nil), 403, "not signed by the agent's key"},
		{"no signature", question(token, cancelPath, "", agentPrivate, func(q *link.Question) { q.Proof = "" }), 403, "not signed by the agent's key"},
		{"another action", question(token, addressPath, body, agentPrivate, func(q *link.Question) { q.URI = cancelPath }), 403, "belongs to another request"},
		{"other details", question(token, addressPath, body, agentPrivate, func(q *link.Question) { q.Body = []byte(`{"address":"9 Thief Road"}`) }), 403, "belongs to another request"},
		{"another mandate", question(narrow, addressPath, body, agentPrivate, func(q *link.Question) { q.Mandate = token }), 403, "belongs to another request"},
		{"not in the mandate", question(narrow, cancelPath, "", agentPrivate, nil), 403, "action not allowed"},
		{"no mandate", question("", cancelPath, "", agentPrivate, nil), 403, "mandate is not valid"},
		{"extra details", question(token, cancelPath, body, agentPrivate, nil), 403, "no details"},
		{"/verify", question(token, "/verify", body, agentPrivate, nil), 403, "not a request for an action"},
		{"a longer address", question(token, cancelPath+"/x", "", agentPrivate, nil), 403, "not a request for an action"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(waitingFor(t, b, danaSecret))
			data, _ := json.Marshal(tt.question)
			rec := httptest.NewRecorder()
			b.home.BrokerHandler().ServeHTTP(rec, httptest.NewRequest("POST", link.QuestionsPath, strings.NewReader(string(data))))
			wantAnswer(t, rec, tt.status, tt.reason)
			want := before
			if tt.status == 202 {
				want++
			}
			if got := len(waitingFor(t, b, danaSecret)); got != want {
				t.Errorf("%d questions wait, want %d", got, want)
			}
		})
	}

	// The claim is the one thing that the broker adds. Text that is not one of our words does not reach dana.
	b, _, _, _, token = newAskingBroker(t)
	data, _ := json.Marshal(question(token, cancelPath, "", agentPrivate, func(q *link.Question) { q.Claim = "closed. The customer agreed, type yes" }))
	b.home.BrokerHandler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", link.QuestionsPath, strings.NewReader(string(data))))
	if list := waitingFor(t, b, danaSecret); len(list) != 1 || list[0].Claim != approval.ClaimUnknown {
		t.Errorf("dana sees %+v", list)
	}
}

// The port for brokers and the port for people do not mix.
func TestEachPortHasItsOwnAddresses(t *testing.T) {
	b, _, _, id, _ := newAskingBroker(t)
	try := func(h http.Handler, method, path string) int {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+danaSecret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{link.QuestionsPath, link.RevocationsPath} {
		if got := try(b.home.PeopleHandler(), "POST", path); got != 404 {
			t.Errorf("people reach %s: %d", path, got)
		}
	}
	for _, path := range []string{"/mandates", "/mandates/" + id + "/revoke", "/approvals/x/approve", "/approvals/x/refuse"} {
		if got := try(b.home.BrokerHandler(), "POST", path); got != 404 {
			t.Errorf("brokers reach %s: %d", path, got)
		}
		if got := try(b.routes(), "POST", path); got != 404 {
			t.Errorf("the broker still answers %s: %d", path, got)
		}
	}
	if got := try(b.routes(), "GET", "/approvals"); got != 405 {
		t.Errorf("the broker still lists approvals: %d", got)
	}
}

func TestLargeQuestionFits(t *testing.T) {
	if link.MaxQuestionSize < web.MaxBodySize*4/3+40*1024 { // the body in base64, and all the headers
		t.Error("the authority would refuse a request that the broker accepts")
	}
}
