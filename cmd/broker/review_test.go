package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/person"
)

// An agent asks for a large payment, and then pays alone. If it asks again, dana sees what was paid until now.
func TestAskingAgainUpdatesWhatWasPaid(t *testing.T) {
	b, _, token := newTotalBroker(t)
	const large = `{"amount":"400.00"}`
	id := ask(t, b, token, payPath, large)
	for range 3 {
		wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"100.00"}`), 200, "")
	}
	if again := ask(t, b, token, payPath, large); again != id {
		t.Errorf("a second question %q, want the same one", again)
	}
	got := waitingFor(t, b, danaSecret)
	if len(got) != 1 || got[0].Paid != "300.00" {
		t.Errorf("dana sees %+v, want one question with 300.00 paid", got)
	}
}

// The log must agree with what is counted: only a clear no is "failed", and after a fault nobody knows.
func TestLogAfterAnApprovedPayment(t *testing.T) {
	for status, want := range map[int]string{
		200: "done", 201: "done", 204: "done", 302: "unknown", 409: "failed", 500: "unknown", 503: "unknown",
	} {
		b, _, logged := newPayingBroker(t)
		b.companies = map[string]string{"company-c": startCompany(t, &payCompany{status: status})}
		_, token, _ := givePay(b, "pay_bill", mandate.Allow, limits(10000, 30000, 40000, 100000))
		id := ask(t, b, token, payPath, `{"amount":"400.00"}`)
		post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, "")
		// One line from the broker, and one from the authority.
		if got := strings.Count(logged.String(), `"msg":"sent"`); got != 2 {
			t.Fatalf("%d: %d lines, want 2", status, got)
		}
		if got := strings.Count(logged.String(), `"result":"`+want+`"`); got != 2 {
			t.Errorf("%d: %d lines say %q, want 2:\n%s", status, got, want, logged)
		}
	}
}

// /verify has no place for an amount, so an honest agent that asks about a payment must not look like an attack.
func TestVerifyOfAPaymentIsNoAlert(t *testing.T) {
	b, _, token := newTotalBroker(t)
	path := filepath.Join(t.TempDir(), "companies.json")
	if err := person.Add(path, "company-c", "secret-of-company-c"); err != nil {
		t.Fatal(err)
	}
	var err error
	if b.readers, err = loadReaders(path); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		wantAnswer(t, post(b, "/verify", "", `{"mandate":"`+token+`","company":"company-c","action":"pay_bill"}`), 200, `"allowed":false`)
	}
	if got := alertsOf(t, b, "secret-of-company-c"); len(got) != 0 {
		t.Errorf("alerts about an honest agent: %+v", got)
	}
	// A real request with no amount still counts.
	for range 5 {
		post(b, payPath, "Bearer "+token, `{}`)
	}
	wantOneAlert(t, alertsOf(t, b, "secret-of-company-c"), "many denials", 5)
}

// A company can answer with the same status as the broker. The agent must know whose answer it is: with a 202 of the
// company the payment was sent, and with ours nothing was.
func TestAgentKnowsWhoAnswered(t *testing.T) {
	for _, status := range []int{200, 202, 403} {
		b, company, token := newTotalBroker(t)
		company.answer(status)
		rec := post(b, payPath, "Bearer "+token, `{"amount":"100.00"}`)
		if rec.Code != status || rec.Header().Get("Answered-By") != "company" {
			t.Errorf("%d of the company: %d, %v", status, rec.Code, rec.Header())
		}
	}
	b, _, token := newTotalBroker(t)
	b.companies["company-c"] = startCompany(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { panic(http.ErrAbortHandler) }))
	for body, status := range map[string]int{`{"amount":"100.00"}`: 502, `{"amount":"400.00"}`: 202, `{"amount":"400.01"}`: 403, `{}`: 403} {
		rec := post(b, payPath, "Bearer "+token, body)
		if rec.Code != status || rec.Header().Get("Answered-By") != "" {
			t.Errorf("%s: %d, %v, want %d from the broker", body, rec.Code, rec.Header(), status)
		}
	}
}
