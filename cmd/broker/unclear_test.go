package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/link"
)

// A company does not answer, and the agent sends the same payment again. Nobody knows whether the first one happened, so
// dana is asked before a second one, also if it is small enough for the agent alone.
func TestPaymentAfterNoAnswer(t *testing.T) {
	const body = `{"amount":"77.00"}`
	for _, status := range []int{0, 302, 500, 503} {
		b, company, token := newTotalBroker(t)
		company.answer(status)
		post(b, payPath, "Bearer "+token, body)
		company.answer(200)

		id := ask(t, b, token, payPath, body)
		if company.count() != 1 {
			t.Errorf("%d: the company got %d payments before dana answered", status, company.count())
		}
		got := waitingFor(t, b, danaSecret)
		if len(got) != 1 || got[0].Unclear != "77.00" || got[0].Paid != "77.00" {
			t.Errorf("%d: dana sees %+v", status, got)
		}
		approve(b, id, 200, "", t)
		if company.count() != 2 {
			t.Errorf("%d: the company got %d payments after the yes", status, company.count())
		}
		// The first one is still not clear, so the next one is a question too.
		ask(t, b, token, payPath, `{"amount":"1.00"}`)

		// Another mandate starts clean.
		_, other, _ := givePay(b, "pay_bill", "allow", limits(10000, 30000, 40000, 100000))
		wantAnswer(t, post(b, payPath, "Bearer "+other, body), 200, "")
	}
}

// After a clear answer nothing changes for the agent.
func TestPaymentAfterAClearAnswer(t *testing.T) {
	for _, status := range []int{200, 201, 404, 409} {
		b, company, token := newTotalBroker(t)
		company.answer(status)
		post(b, payPath, "Bearer "+token, `{"amount":"77.00"}`)
		company.answer(200)
		wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"77.00"}`), 200, "")
		if got := waitingFor(t, b, danaSecret); len(got) != 0 {
			t.Errorf("%d: dana was asked: %+v", status, got)
		}
	}
}

// An approved payment that got no answer counts too.
func TestApprovedPaymentWithNoAnswer(t *testing.T) {
	b, company, token := newTotalBroker(t)
	id := ask(t, b, token, payPath, `{"amount":"400.00"}`)
	company.answer(0)
	approve(b, id, 502, "", t)
	company.answer(200)
	ask(t, b, token, payPath, `{"amount":"10.00"}`)
	if got := waitingFor(t, b, danaSecret); len(got) != 1 || got[0].Unclear != "400.00" {
		t.Errorf("dana sees %+v", got)
	}
}

// Every line about a payment has the amount, and also what the company answered when nobody was asked.
func TestLogHasTheAmount(t *testing.T) {
	b, company, logged := newPayingBroker(t)
	_, token, _ := givePay(b, "pay_bill", "allow", limits(10000, 30000, 40000, 100000))
	logged.Reset()
	post(b, payPath, "Bearer "+token, `{"amount":"77.00"}`)
	post(b, payPath, "Bearer "+token, `{"amount":"400.01"}`)
	id := ask(t, b, token, payPath, `{"amount":"250.00"}`)
	approve(b, id, 200, "", t)
	if len(company.paths) != 2 {
		t.Fatalf("the company got %v", company.paths)
	}
	// 77: allow and sent. 400.01: deny. 250: a question at both, the yes, the decision and sent at both.
	for amount, want := range map[string]int{"77.00": 2, "400.01": 1, "250.00": 6} {
		if got := strings.Count(logged.String(), `"amount":"`+amount+`"`); got != want {
			t.Errorf("%s: %d lines, want %d:\n%s", amount, got, want, logged)
		}
	}
}

// The authority is slow to take a report. The agent has its answer at once, and does not think that the payment failed.
func TestAgentDoesNotWaitForTheReport(t *testing.T) {
	b, _, token := newTotalBroker(t)
	real, release := b.home.BrokerHandler(), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == link.AttemptsPath {
			<-release
		}
		real.ServeHTTP(w, r)
	}))
	defer slow.Close()
	var err error
	if b.authority, err = link.NewClient(slow.URL); err != nil {
		t.Fatal(err)
	}
	answered := make(chan int)
	go func() {
		rec := httptest.NewRecorder()
		b.routes().ServeHTTP(rec, newAgentRequest(payPath, "Bearer "+token, `{"amount":"1.00"}`))
		answered <- rec.Code
	}()
	select {
	case code := <-answered:
		if code != 200 {
			t.Errorf("status %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("the agent waits for the report")
	}
	close(release)
	b.reports.Wait()
}
