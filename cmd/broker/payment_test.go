package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/authority"
	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
)

const payPath = "/companies/company-c/actions/pay_bill"

// payForms has one company where an agent can pay up to most.
func payForms(most money.Amount) form.Forms {
	no := false
	return form.Forms{"company-c": {Company: "company-c", Version: 1, HasClaims: &no, Actions: map[string]form.Action{
		"pay_bill": {Says: "Pay your bill", Changes: "irreversible", Rule: "allow",
			Fields: map[string]form.Field{"amount": {Type: "money", Currency: "ILS", Max: most}}},
		"read_bill": {Says: "See your bill", Changes: "none", Rule: "allow", Fields: map[string]form.Field{}},
	}}}
}

func (s *system) useForms(forms form.Forms) {
	s.forms, s.home.Forms = forms, forms
	s.usePolicy(forms.Policy())
}

func newPayingBroker(t *testing.T) (b *system, company *fakeCompany, logged *logBuffer) {
	t.Helper()
	b, company, logged = newTestBroker(t), &fakeCompany{}, &logBuffer{}
	b.logTo(logged)
	b.useForms(payForms(50000))
	b.companies = map[string]string{"company-c": startCompany(t, company)}
	return b, company, logged
}

// givePay asks the authority for a mandate to pay.
func givePay(b *system, action string, rule mandate.Rule, limit *mandate.Limit) (status int, token, text string) {
	rec := post(b, "/mandates", "Bearer "+danaSecret, toJSON(map[string]any{
		"agent": "agent-1", "agent_key": mandate.FormatAgentKey(agentPublic), "expires_at": time.Now().Add(time.Hour),
		"companies": mandate.Companies{"company-c": {action: {Rule: rule, Meaning: b.home.Forms.Meaning("company-c", action), Limit: limit}}},
	}))
	var issued authority.Issued
	json.Unmarshal(rec.Body.Bytes(), &issued)
	return rec.Code, issued.Mandate, rec.Body.String()
}

func TestPayments(t *testing.T) {
	alone, asked := &mandate.Limit{Alone: 10000, Most: 40000}, &mandate.Limit{Most: 40000}
	for _, tt := range []struct {
		name   string
		rule   mandate.Rule
		limit  *mandate.Limit
		body   string
		status int
		reason string
	}{
		{"alone", mandate.Allow, alone, `{"amount":"100.00"}`, 200, ""},
		{"more, so dana is asked", mandate.Allow, alone, `{"amount":"100.01"}`, 202, "waiting for approval"},
		{"the most with a yes", mandate.Allow, alone, `{"amount":"400.00"}`, 202, "waiting for approval"},
		{"over what dana allows", mandate.Allow, alone, `{"amount":"400.01"}`, 403, mandate.OverLimit},
		{"over what the company accepts", mandate.Allow, alone, `{"amount":"500.01"}`, 403, mandate.OverLimit},
		{"always asked", mandate.Ask, asked, `{"amount":"0.01"}`, 202, "waiting for approval"},
		{"always asked, and over", mandate.Ask, asked, `{"amount":"400.01"}`, 403, mandate.OverLimit},
		{"negative", mandate.Allow, alone, `{"amount":"-5.00"}`, 403, mandate.NoAmount},
		{"zero", mandate.Allow, alone, `{"amount":"0.00"}`, 403, mandate.NoAmount},
		{"part of an agora", mandate.Allow, alone, `{"amount":"5.001"}`, 403, mandate.NoAmount},
		{"a number", mandate.Allow, alone, `{"amount":5}`, 403, mandate.NoAmount},
		{"no details", mandate.Allow, alone, ``, 403, mandate.NoAmount},
		{"another currency", mandate.Allow, alone, `{"amount":"5.00","currency":"USD"}`, 400, "not the fields"},
		{"small first and large after", mandate.Allow, alone, `{"amount":"1.00","amount":"399.00"}`, 202, "waiting for approval"},
		{"large in capitals", mandate.Allow, alone, `{"amount":"1.00","Amount":"399.00"}`, 400, "not the fields"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, company, _ := newPayingBroker(t)
			status, token, text := givePay(b, "pay_bill", tt.rule, tt.limit)
			if status != 201 {
				t.Fatalf("no mandate: %s", text)
			}
			wantAnswer(t, post(b, payPath, "Bearer "+token, tt.body), tt.status, tt.reason)
			if sent := len(company.paths) == 1; sent != (tt.status == 200) {
				t.Errorf("the company got %v", company.paths)
			}
			if asked := len(waitingFor(t, b, danaSecret)) == 1; asked != (tt.status == 202) {
				t.Errorf("dana was asked: %v", asked)
			}
		})
	}
}

func TestApprovePayment(t *testing.T) {
	b, company, _ := newPayingBroker(t)
	_, token, _ := givePay(b, "pay_bill", mandate.Allow, &mandate.Limit{Alone: 10000, Most: 40000})
	id := ask(t, b, token, payPath, `{"amount":"250.00"}`)
	if got := waitingFor(t, b, danaSecret)[0]; got.Amount != "250.00 ILS" {
		t.Errorf("dana sees %q", got.Amount)
	}
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 200, "")
	if len(company.paths) != 1 {
		t.Errorf("the company got %v", company.paths)
	}
}

// The company lowers its limit. This stops a payment that dana already approved, and needs no new mandate for smaller ones.
func TestCompanyLowersItsLimit(t *testing.T) {
	b, company, _ := newPayingBroker(t)
	_, token, _ := givePay(b, "pay_bill", mandate.Allow, &mandate.Limit{Alone: 10000, Most: 40000})
	id := ask(t, b, token, payPath, `{"amount":"250.00"}`)
	b.useForms(payForms(5000))
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 403, "outside the limits")
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"50.01"}`), 400, "outside the limits")
	if len(company.paths) != 0 {
		t.Errorf("the company got %v", company.paths)
	}
	wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"50.00"}`), 200, "")
}

func TestIssueLimits(t *testing.T) {
	b, _, _ := newPayingBroker(t)
	for _, tt := range []struct {
		name, action string
		rule         mandate.Rule
		limit        *mandate.Limit
		why          string
	}{
		{"a payment without a limit", "pay_bill", mandate.Allow, nil, "needs a limit"},
		{"a limit without a payment", "read_bill", mandate.Allow, &mandate.Limit{Alone: 1, Most: 1}, "needs a limit"},
		{"more than the company accepts", "pay_bill", mandate.Ask, &mandate.Limit{Most: 50001}, "at most 500.00 ILS"},
		{"alone more than with a yes", "pay_bill", mandate.Allow, &mandate.Limit{Alone: 200, Most: 100}, "do not make sense"},
	} {
		status, token, text := givePay(b, tt.action, tt.rule, tt.limit)
		if status != 400 || token != "" || !strings.Contains(text, tt.why) {
			t.Errorf("%s: got %d %s", tt.name, status, text)
		}
	}
}

// A dishonest broker says that a payment needs approval, although dana does not allow so much at all.
func TestAuthorityChecksTheAmountAgain(t *testing.T) {
	b, _, _ := newPayingBroker(t)
	_, token, _ := givePay(b, "pay_bill", mandate.Allow, &mandate.Limit{Alone: 10000, Most: 40000})
	req := newAgentRequest(payPath, "Bearer "+token, `{"amount":"450.00"}`)
	signed := b.signedRequest(req, []byte(`{"amount":"450.00"}`), token, "company-c", "pay_bill")
	if _, err := b.authority.Ask(signed.Request, signed.Proof, "no claims"); err == nil || err.Error() != mandate.OverLimit {
		t.Errorf("got %v, want %q", err, mandate.OverLimit)
	}
	if len(waitingFor(t, b, danaSecret)) != 0 {
		t.Error("dana was asked")
	}
}

// Known gap: nothing counts the payments together, so many small ones pass. The next step is a total.
func TestManySmallPaymentsPass(t *testing.T) {
	b, company, _ := newPayingBroker(t)
	_, token, _ := givePay(b, "pay_bill", mandate.Allow, &mandate.Limit{Alone: 10000, Most: 40000})
	for range 10 {
		wantAnswer(t, post(b, payPath, "Bearer "+token, `{"amount":"99.00"}`), 200, "")
	}
	if len(company.paths) != 10 {
		t.Errorf("the company got %d payments", len(company.paths))
	}
}
