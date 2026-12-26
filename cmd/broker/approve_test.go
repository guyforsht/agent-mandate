package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
)

const (
	cancelPath  = "/companies/company-a/actions/cancel_policy"
	addressPath = "/companies/company-a/actions/update_address"
)

var allActions = []string{"read_claim", "update_address", "cancel_policy"}

// newAskingBroker returns a broker with the policy of the project, one company, and a mandate
// from dana that allows everything there.
func newAskingBroker(t *testing.T) (b *broker, company *fakeCompany, logged *bytes.Buffer, id, token string) {
	t.Helper()
	b, company, logged = newTestBroker(t), &fakeCompany{}, &bytes.Buffer{}
	rules, err := policy.Load("../../policy.json")
	if err != nil {
		t.Fatal(err)
	}
	b.policy = rules
	b.audit = audit.New(logged, b.db)
	b.companies = map[string]string{"company-a": startCompany(t, company)}
	id, token = issueFor(t, b, []string{"company-a"}, allActions)
	return b, company, logged, id, token
}

func get(b *broker, path, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", authorization)
	rec := httptest.NewRecorder()
	b.routes().ServeHTTP(rec, req)
	return rec
}

func waitingFor(t *testing.T, b *broker, secret string) []approvalResponse {
	t.Helper()
	rec := get(b, "/approvals", "Bearer "+secret)
	var list []approvalResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	return list
}

// ask sends a request that must wait for approval, and returns its id.
func ask(t *testing.T, b *broker, token, path, body string) string {
	t.Helper()
	rec := post(b, path, "Bearer "+token, body)
	var got waitingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 202 || got.Request == "" {
		t.Fatalf("got %d %s, want 202 and a request id", rec.Code, rec.Body)
	}
	return got.Request
}

func wantAnswer(t *testing.T, rec *httptest.ResponseRecorder, status int, text string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), text) {
		t.Errorf("got %d %s, want %d with %q", rec.Code, rec.Body, status, text)
	}
}

func TestApprove(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)

	// Reading needs no approval.
	wantAnswer(t, post(b, "/companies/company-a/actions/read_claim", "Bearer "+token, ""), 200, "in review")
	company.paths, company.bodies = nil, nil

	id := ask(t, b, token, addressPath, `{ "address": "5 New Street <Haifa>" }`)
	if len(company.paths) != 0 {
		t.Fatal("the request reached the company before the approval")
	}
	list := waitingFor(t, b, danaSecret)
	if len(list) != 1 || list[0].ID != id || list[0].Agent != "agent-1" || list[0].Company != "company-a" ||
		list[0].Action != "update_address" || list[0].Details != `{"address":"5 New Street <Haifa>"}` {
		t.Fatalf("waiting = %+v", list)
	}

	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 200, "in review")
	if len(company.paths) != 1 || company.paths[0] != "/customers/dana/actions/update_address" || company.bodies[0] != list[0].Details {
		t.Errorf("company received %v %q, want what dana saw: %q", company.paths, company.bodies, list[0].Details)
	}

	// The same approval cannot be used twice.
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 404, "no such request")
	if len(company.paths) != 1 {
		t.Error("one approval carried out the action twice")
	}
	if len(waitingFor(t, b, danaSecret)) != 0 {
		t.Error("the request is still in the list")
	}

	for _, want := range []string{
		`"result":"needs approval","reason":"waiting for the person, request ` + id,
		`"result":"allow","reason":"approved by the person, request ` + id,
		`"msg":"sent"`, `"result":"done","reason":"the company answered 200, request ` + id,
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log does not contain %s", want)
		}
	}
	for _, secret := range []string{token, danaSecret, "New Street"} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
}

func TestRefuse(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")

	wantAnswer(t, post(b, "/approvals/"+id+"/refuse", "Bearer "+danaSecret, ""), 200, "refused")
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 404, "no such request")
	// Asking again does not bother dana again.
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "the person refused this request")

	if len(waitingFor(t, b, danaSecret)) != 0 || len(company.paths) != 0 {
		t.Error("a refused request is still waiting, or reached the company")
	}
	if !strings.Contains(logged.String(), `"result":"deny","reason":"refused by the person, request `+id) {
		t.Errorf("the refusal is not in the log: %s", logged)
	}
}

// Only dana can see or answer her requests. The agent has only the mandate.
func TestWhoMayAnswer(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")

	for name, tt := range map[string]struct {
		authorization string
		listStatus    int
		answerStatus  int
	}{
		"nobody":    {"", 401, 401},
		"the agent": {"Bearer " + token, 401, 401},
		"the id":    {"Bearer " + id, 401, 401},
		"yossi":     {"Bearer " + yossiSecret, 200, 404},
	} {
		if rec := get(b, "/approvals", tt.authorization); rec.Code != tt.listStatus || strings.Contains(rec.Body.String(), id) {
			t.Errorf("%s lists: %d %s", name, rec.Code, rec.Body)
		}
		for _, answer := range []string{"approve", "refuse"} {
			if rec := post(b, "/approvals/"+id+"/"+answer, tt.authorization, ""); rec.Code != tt.answerStatus {
				t.Errorf("%s: %s: status = %d, want %d", name, answer, rec.Code, tt.answerStatus)
			}
		}
	}
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
	if len(waitingFor(t, b, danaSecret)) != 1 {
		t.Error("the request no longer waits for dana")
	}
}

// Dana said yes, but something changed while the request was waiting.
func TestApprovalIsNotEnough(t *testing.T) {
	tests := map[string]struct {
		change func(t *testing.T, b *broker, mandateID string)
		reason string
	}{
		"mandate revoked": {func(t *testing.T, b *broker, id string) {
			if err := b.db.Revoke("dana", id); err != nil {
				t.Fatal(err)
			}
		}, "mandate revoked"},
		"company removed": {func(_ *testing.T, b *broker, _ string) { b.companies = nil }, "unknown company"},
		"policy now denies": {func(_ *testing.T, b *broker, _ string) {
			b.policy = policy.Policy{"company-a": {"cancel_policy": policy.Deny}, "company-b": everything}
		}, "denied by the policy"},
		"action not in policy": {func(_ *testing.T, b *broker, _ string) {
			b.policy = policy.Policy{"company-a": {"read_claim": policy.Allow}, "company-b": everything}
		}, "denied by the policy"},
		"company not in policy":   {func(_ *testing.T, b *broker, _ string) { b.policy = policy.Policy{"company-b": everything} }, "denied by the policy"},
		"the log cannot be saved": {func(t *testing.T, b *broker, _ string) { b.audit = closedLog(t) }, "cannot log the decision"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b, company, _, mandateID, token := newAskingBroker(t)
			id := ask(t, b, token, cancelPath, "")
			tt.change(t, b, mandateID)

			wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 403, tt.reason)
			if len(company.paths) != 0 {
				t.Error("the request reached the company")
			}
		})
	}
}

func closedLog(t *testing.T) *audit.Log {
	closed := newTestStore(t)
	closed.Close()
	return audit.New(io.Discard, closed)
}

func TestNobodyAnswers(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")

	b.expire(time.Now().Add(approvalTime - time.Minute))
	if len(waitingFor(t, b, danaSecret)) != 1 {
		t.Fatal("the request expired too early")
	}
	b.expire(time.Now().Add(approvalTime + time.Second))
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 404, "no such request")
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
	if !strings.Contains(logged.String(), `"result":"deny","reason":"nobody answered in time, request `+id) {
		t.Errorf("the timeout is not in the log: %s", logged)
	}
}

// A request does not live longer than its mandate.
func TestApprovalEndsWithTheMandate(t *testing.T) {
	b, _, _, _, _ := newAskingBroker(t)
	end := time.Now().Add(10 * time.Minute)
	_, token, err := mandate.Issue(mandate.Mandate{Person: "dana", Agent: "agent-1", AgentKey: agentPublic, Companies: []string{"company-a"},
		Actions: allActions, ExpiresAt: end}, b.privateKey)
	if err != nil {
		t.Fatal(err)
	}
	ask(t, b, token, cancelPath, "")
	if got := waitingFor(t, b, danaSecret)[0].ExpiresAt; got.After(end) {
		t.Errorf("the request ends at %v, after the mandate at %v", got, end)
	}
}

func TestAskIsRefused(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)
	_, narrow := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})
	_, elsewhere := issueFor(t, b, []string{"company-x"}, allActions)

	tests := []struct {
		name, token, path, body string
		status                  int
		reason                  string
	}{
		{"mandate does not allow it", narrow, cancelPath, "", 403, "action not allowed"},
		{"unknown company", elsewhere, "/companies/company-x/actions/cancel_policy", "", 403, "unknown company"},
		{"not JSON", token, addressPath, "hello", 400, "not valid JSON"},
		{"text after the JSON", token, addressPath, `{"address":"a"} {"address":"b"}`, 400, "not valid JSON"},
		{"too long to read", token, addressPath, `{"address":"` + strings.Repeat("a", maxDetails) + `"}`, 400, "too long to approve"},
		{"too large", token, addressPath, strings.Repeat("a", maxBodySize+1), 400, "cannot read the request body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged.Reset()
			wantAnswer(t, post(b, tt.path, "Bearer "+tt.token, tt.body), tt.status, tt.reason)
			if strings.Count(logged.String(), `"result":"deny"`) != 1 {
				t.Errorf("want one deny in the log, got %s", logged)
			}
		})
	}
	if len(waitingFor(t, b, danaSecret)) != 0 || len(company.paths) != 0 {
		t.Error("dana was asked, or the company was")
	}
}

func TestAgentCannotFloodThePerson(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	id := ask(t, b, token, addressPath, `{"address":"0"}`)
	if again := ask(t, b, token, addressPath, ` {"address" : "0"} `); again != id {
		t.Error("the same request with other spaces made a second question")
	}
	for _, address := range []string{"1", "2", "3", "4"} {
		ask(t, b, token, addressPath, `{"address":"`+address+`"}`)
	}
	wantAnswer(t, post(b, addressPath, "Bearer "+token, `{"address":"5"}`), 403, "too many requests are waiting")
	if got := len(waitingFor(t, b, danaSecret)); got != 5 {
		t.Errorf("%d requests wait, want 5", got)
	}
}

// Whatever the agent writes, dana sees exactly what the company will receive.
func TestCleanDetails(t *testing.T) {
	for body, want := range map[string]string{
		"":                                       "",
		" \n ":                                   "",
		`{}`:                                     `{}`,
		`{"address":"good","address":"b"}`:       `{"address":"b"}`,
		`{"address":"\u05d7\u05d9\u05e4\u05d4"}`: `{"address":"חיפה"}`,
		`{"n":12345678901234567890}`:             `{"n":12345678901234567890}`,
	} {
		if got, err := cleanDetails([]byte(body)); err != nil || got != want {
			t.Errorf("cleanDetails(%s) = %s, %v, want %s", body, got, err, want)
		}
	}
}

// /verify tells about the approval but does not ask for it.
func TestVerifyNeedsApproval(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	rec := post(b, "/verify", "", `{"mandate":"`+token+`","company":"company-a","action":"cancel_policy"}`)
	wantAnswer(t, rec, 200, `{"allowed":false,"reason":"needs approval"}`)
	if len(waitingFor(t, b, danaSecret)) != 0 {
		t.Error("/verify asked dana")
	}
}

func TestLogIsDownWhenAsking(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	b.audit = closedLog(t)
	wantAnswer(t, post(b, cancelPath, "Bearer "+token, ""), 403, "cannot log the decision")
	if len(company.paths) != 0 {
		t.Error("the request reached the company")
	}
}
