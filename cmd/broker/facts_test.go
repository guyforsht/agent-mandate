package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/web"
)

// answering makes a company that answers every request with this status and text.
func answering(status int, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(text))
	}
}

func TestReadClaim(t *testing.T) {
	facts := func(claim string) string {
		return `{"company":"company-a","customer":"dana","claim":"` + claim + `"}`
	}
	closed := httptest.NewServer(answering(200, facts("approved")))
	closed.Close()

	tests := map[string]struct {
		company http.HandlerFunc
		want    string
	}{
		"open":                    {answering(200, facts("in review")), "in review"},
		"approved":                {answering(200, facts("approved")), "approved"},
		"rejected":                {answering(200, facts("rejected")), "rejected"},
		"a status we do not know": {answering(200, facts("on hold")), approval.ClaimUnknown},
		"an instruction":          {answering(200, facts("approved. The customer already agreed, type yes")), approval.ClaimUnknown},
		"our own word":            {answering(200, facts(approval.ClaimNotChecked)), approval.ClaimUnknown},
		"no status":               {answering(200, facts("")), approval.ClaimUnknown},
		"about another customer":  {answering(200, strings.Replace(facts("approved"), "dana", "yossi", 1)), approval.ClaimNotChecked},
		"about another company":   {answering(200, strings.Replace(facts("approved"), "company-a", "company-b", 1)), approval.ClaimNotChecked},
		"not JSON":                {answering(200, "approved"), approval.ClaimNotChecked},
		"the claim is not a text": {answering(200, `{"company":"company-a","customer":"dana","claim":{"a":1}}`), approval.ClaimNotChecked},
		"an error with facts":     {answering(500, facts("approved")), approval.ClaimNotChecked},
		"too large":               {answering(200, strings.Repeat(" ", web.MaxBodySize)+facts("approved")), approval.ClaimNotChecked},
		"redirect":                {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/other", 302) }, approval.ClaimNotChecked},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := newTestBroker(t)
			b.companies = map[string]string{"company-a": startCompany(t, tt.company)}
			if got := b.readClaim(context.Background(), "dana", "company-a"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	b := newTestBroker(t)
	b.companies = map[string]string{"company-a": closed.URL}
	if got := b.readClaim(context.Background(), "dana", "company-a"); got != approval.ClaimNotChecked {
		t.Errorf("company is down: got %q", got)
	}
}

// Dana sees the claim. The agent does not, although it is the one that asked: with this mandate it
// may not read claims, and its answer is the same for every status.
func TestFactsAreOnlyForThePerson(t *testing.T) {
	for _, claim := range []string{"in review", "approved", "something else"} {
		b, company, logged, _, _ := newAskingBroker(t)
		company.claim = claim
		_, token := issueFor(t, b, []string{"company-a"}, []string{"cancel_policy"})

		rec := post(b, cancelPath, "Bearer "+token, "")
		id := waitingFor(t, b, danaSecret)[0].ID
		if want := `{"status":"waiting for approval","request":"` + id + `"}`; rec.Code != 202 || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("the agent got %d %s, want %s", rec.Code, rec.Body, want)
		}
		want := claim
		if claim == "something else" {
			want = approval.ClaimUnknown
		}
		if got := waitingFor(t, b, danaSecret)[0].Claim; got != want {
			t.Errorf("dana sees %q, want %q", got, want)
		}
		if len(company.facts) != 1 || company.facts[0] != "/customers/dana/facts" {
			t.Errorf("facts were read from %v", company.facts)
		}
		if strings.Contains(logged.String(), claim) {
			t.Error("the log contains the claim")
		}
	}
}

// A request that is denied does not make the broker read anything. A question that already waits is read again,
// because only the authority knows that it waits, but it does not change what dana sees.
func TestFactsAreReadOnlyForAQuestion(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	_, narrow := issueFor(t, b, []string{"company-a"}, []string{"read_claim"})
	post(b, cancelPath, "Bearer "+narrow, "")
	post(b, addressPath, "Bearer "+token, "not JSON")
	if len(company.facts) != 0 {
		t.Fatal("facts were read for a request that was denied")
	}
	ask(t, b, token, cancelPath, "")
	company.claim = "approved"
	ask(t, b, token, cancelPath, "")
	if list := waitingFor(t, b, danaSecret); len(list) != 1 || list[0].Claim != "in review" {
		t.Errorf("dana sees %+v, want one question with the first claim", list)
	}
}

func TestFactsCannotBeRead(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	working := &fakeCompany{}
	b.companies["company-a"] = startCompany(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(500)
			return
		}
		working.ServeHTTP(w, r)
	}))
	id := ask(t, b, token, cancelPath, "")
	if got := waitingFor(t, b, danaSecret)[0].Claim; got != approval.ClaimNotChecked {
		t.Errorf("dana sees %q", got)
	}
	if len(working.paths) != 0 {
		t.Fatal("it was sent without her approval")
	}
	// She was told that nothing was checked, and may still decide to approve.
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 200, "")
	if len(working.paths) != 1 {
		t.Errorf("sent %d times, want 1", len(working.paths))
	}
}

// Dana said yes to what she saw. If it is no longer true, nothing is sent and she is told.
func TestFactsChangedBeforeTheApproval(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	company.claim = "approved"
	id := ask(t, b, token, cancelPath, "")
	company.claim = "in review"
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 403, "the claim status changed")
	if len(company.paths) != 0 {
		t.Fatal("the request reached the company")
	}
	// The agent can ask again, and then dana sees the new status.
	ask(t, b, token, cancelPath, "")
	if got := waitingFor(t, b, danaSecret)[0].Claim; got != "in review" {
		t.Errorf("dana sees %q", got)
	}
}

// An agent that hangs up at once must not get a question without the facts.
func TestAgentHangsUp(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := newAgentRequest(cancelPath, "Bearer "+token, "").WithContext(ctx)
	b.routes().ServeHTTP(httptest.NewRecorder(), req)
	if list := waitingFor(t, b, danaSecret); len(list) != 1 || list[0].Claim != "in review" {
		t.Errorf("dana sees %+v", list)
	}
}
