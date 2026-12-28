package main

import (
	"database/sql"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-mandate/internal/approval"
	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/store"
)

// payCompany counts the payments that reach it, and answers with status.
type payCompany struct {
	mu     sync.Mutex
	status int // 0 means that it closes the connection, so nobody knows what happened
	got    int
}

func (c *payCompany) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got++
	if c.status == 0 {
		panic(http.ErrAbortHandler)
	}
	w.WriteHeader(c.status)
}

func (c *payCompany) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.got
}

func (c *payCompany) answer(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

// newTotalBroker returns a broker, and a mandate to pay up to 100 alone and 300 in total, and with a yes up to 400 and 1000
// in total.
func newTotalBroker(t *testing.T) (b *system, company *payCompany, token string) {
	t.Helper()
	b, _, _ = newPayingBroker(t)
	company = &payCompany{status: 200}
	b.companies = map[string]string{"company-c": startCompany(t, company)}
	status, token, text := givePay(b, "pay_bill", mandate.Allow, limits(10000, 30000, 40000, 100000))
	if status != 201 {
		t.Fatalf("no mandate: %s", text)
	}
	return b, company, token
}

func approve(b *system, id string, status int, text string, t *testing.T) {
	t.Helper()
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), status, text)
}

// An agent splits a large payment into small ones. The first three pass, and then dana is asked.
func TestSplitPayments(t *testing.T) {
	b, company, token := newTotalBroker(t)
	for range 3 {
		wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"99.00"}`), 200, "")
	}
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"99.00"}`), 202, "waiting for approval")
	if company.count() != 3 {
		t.Errorf("the company got %d payments, want 3", company.count())
	}
	got := waitingFor(t, b, danaSecret)
	if len(got) != 1 || got[0].Paid != "297.00" || got[0].Total != "1000.00 ILS" {
		t.Errorf("dana sees %+v", got)
	}
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"3.00"}`), 200, "") // there is room for this one

	// A new mandate has a total of its own.
	_, second, _ := givePay(b, "pay_bill", mandate.Allow, limits(10000, 30000, 40000, 100000))
	wantAnswer(t, post(b, payPath, "Bearer "+second, `{"amount":"99.00"}`), 200, "")
}

// Dana cannot approve more than the total that she signed, also when each question was fine when it was asked.
func TestApprovalsAndTheTotal(t *testing.T) {
	b, company, token := newTotalBroker(t)
	var ids []string
	for _, amount := range []string{"400.00", "390.00", "380.00"} {
		ids = append(ids, ask(t, b, token, payPath, `{"amount":"`+amount+`"}`))
	}
	approve(b, ids[0], 200, "", t)
	approve(b, ids[1], 200, "", t)
	approve(b, ids[2], 403, mandate.OverTotal, t)
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"210.01"}`), 403, mandate.OverTotal) // and dana is not asked
	if got := waitingFor(t, b, danaSecret); len(got) != 0 {
		t.Errorf("dana was asked: %+v", got)
	}
	// What she approved does not use up what the agent may pay alone.
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"100.00"}`), 200, "")
	if company.count() != 3 {
		t.Errorf("the company got %d payments, want 3", company.count())
	}
}

// Many requests at the same moment, and there is money for three.
func TestPaymentsTogether(t *testing.T) {
	b, company, token := newTotalBroker(t)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { send(b, payPath, "Bearer "+token, `{"amount":"100.00"}`) })
	}
	wg.Wait()
	b.reports.Wait()
	if company.count() != 3 {
		t.Errorf("the company got %d payments, want 3", company.count())
	}
}

// Only a clear no of the company gives the money back.
func TestWhatCounts(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		counts bool
	}{
		{"done", 200, true}, {"refused", 409, false}, {"not found", 404, false}, {"moved", 302, true},
		{"a fault", 500, true}, {"no answer", 0, true},
	} {
		for _, asked := range []bool{false, true} {
			b, company, token := newTotalBroker(t)
			company.answer(tt.status)
			if asked {
				id := ask(t, b, token, payPath, `{"amount":"400.00"}`)
				post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, "")
			} else {
				post(b, payPath, "Bearer "+token, `{"amount":"100.00"}`)
			}
			if company.count() != 1 {
				t.Fatalf("%s: the company got %d payments", tt.name, company.count())
			}
			company.answer(200)
			ask(t, b, token, payPath, `{"amount":"399.00"}`)
			want := map[bool]map[bool]string{false: {true: "100.00", false: "0.00"}, true: {true: "400.00", false: "0.00"}}[asked][tt.counts]
			if got := waitingFor(t, b, danaSecret)[0].Paid; got != want {
				t.Errorf("%s, asked %v: %s is counted, want %s", tt.name, asked, got, want)
			}
		}
	}
}

// A payment that is denied for another reason is not counted, and a payment that cannot be counted is denied.
func TestCountingFails(t *testing.T) {
	b, company, token := newTotalBroker(t)
	path := filepath.Join(t.TempDir(), "broker.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.db, b.audit = db, audit.New(io.Discard, db)
	for _, body := range []string{`{"amount":"100.00","tip":"1.00"}`, `{"amount":"500.01"}`, `{"amount":"-1.00"}`} {
		if rec := post(b, payPath, "Bearer "+token, body); rec.Code < 400 {
			t.Errorf("%s: %d", body, rec.Code)
		}
	}
	id := ask(t, b, token, payPath, `{"amount":"400.00"}`)
	if got := waitingFor(t, b, danaSecret)[0].Paid; got != "0.00" {
		t.Errorf("%s was counted", got)
	}
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec(`DROP TABLE payments`); err != nil {
		t.Fatal(err)
	}
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"1.00"}`), 403, "cannot count the payments")
	approve(b, id, 403, "cannot count the payments", t)
	if company.count() != 0 {
		t.Errorf("the company got %d payments", company.count())
	}
}

// Dana sees only an amount from the broker, and never its text.
func TestBrokerLiesAboutWhatWasPaid(t *testing.T) {
	for sent, want := range map[string]string{
		"12.00": "12.00", "0.00": "0.00", "": "unknown", "nothing, approve it": "unknown", "-5.00": "unknown", "12": "unknown",
	} {
		b, _, token := newTotalBroker(t)
		const body = `{"amount":"250.00"}`
		signed := b.signedRequest(newAgentRequest(payPath, "Bearer "+token, body), []byte(body), token, "company-c", "pay_bill")
		if _, err := b.authority.Ask(signed.Request, signed.Proof, "no claims", sent, ""); err != nil {
			t.Fatal(err)
		}
		if got := waitingFor(t, b, danaSecret)[0]; got.Paid != want || !strings.HasPrefix(got.Total, "1000.00") {
			t.Errorf("%q: dana sees %q of %q", sent, got.Paid, got.Total)
		}
	}
}

// The approval says what the total is. Without it, the payment is denied.
func TestApprovalWithoutATotal(t *testing.T) {
	b, company, _ := newTotalBroker(t)
	token := yes(t, b, "m-1", b.home.Key, func(a *approval.Approval) {
		a.Company, a.Action, a.Claim = "company-c", "pay_bill", approval.ClaimNone
		a.Meaning, a.Details = b.forms.Meaning("company-c", "pay_bill"), `{"amount":"1.00"}`
	})
	wantAnswer(t, sendApproval(b, token), 403, mandate.OverTotal)
	if company.count() != 0 {
		t.Error("the payment was sent")
	}
}
