package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-mandate/internal/form"
)

func open(t *testing.T) *company {
	t.Helper()
	c, err := load("../../deploy/compose/company-c.json")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func do(c *company, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	c.routes().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestActions(t *testing.T) {
	const start = `"bill":"420.00","plan":"basic","line":"open"}`
	for _, tt := range []struct {
		name, path, body string
		status           int
		want, after      string // after is what read_bill says then
	}{
		{"read", "read_bill", ``, 200, start, start},
		{"pay a part", "pay_bill", `{"amount":"100.10"}`, 200, `"bill":"319.90"`, `"bill":"319.90"`},
		{"pay all", "pay_bill", `{"amount":"420.00"}`, 200, `"bill":"0.00"`, `"bill":"0.00"`},
		{"pay too much", "pay_bill", `{"amount":"420.01"}`, 409, "more than the bill", start},
		{"pay nothing", "pay_bill", `{}`, 400, "missing", start},
		{"pay a negative amount", "pay_bill", `{"amount":"-1.00"}`, 400, "not valid", start},
		{"pay a number", "pay_bill", `{"amount":1}`, 400, "not valid", start},
		{"something more", "pay_bill", `{"amount":"1.00","plan":"plus"}`, 400, "not valid", start},
		{"change the plan", "change_plan", `{"plan":"plus","from":"2027-01-01"}`, 200, `"plan":"plus","plan_from":"2027-01-01"`, `"plan":"plus"`},
		{"change to nothing", "change_plan", `{"from":"2027-01-01"}`, 400, "missing", start},
		{"send the bill", "send_bill", `{"to":"office@accountant.example"}`, 200, `"bill_sent_to":"office@accountant.example"`, `"bill_sent_to":"office@accountant.example"`},
		{"send it to nobody", "send_bill", `{}`, 400, "missing", start},
		{"close the line", "cancel_line", ``, 200, `"line":"closed"`, `"line":"closed"`},
		{"unknown action", "read_claim", ``, 404, "", start},
	} {
		c := open(t)
		if status, body := do(c, "/customers/dana/actions/"+tt.path, tt.body); status != tt.status || !strings.Contains(body, tt.want) {
			t.Errorf("%s: got %d %s, want %d %s", tt.name, status, body, tt.status, tt.want)
		}
		if _, body := do(c, "/customers/dana/actions/read_bill", ""); !strings.Contains(body, tt.after) {
			t.Errorf("%s: after it %s, want %s", tt.name, body, tt.after)
		}
	}
	if status, _ := do(open(t), "/customers/nobody/actions/read_bill", ""); status != 404 {
		t.Errorf("unknown customer: status = %d", status)
	}
}

// Every action in the form exists here. Otherwise a person could agree to something that always fails.
func TestFormFitsTheCompany(t *testing.T) {
	forms, err := form.Load("../../companies")
	if err != nil {
		t.Fatal(err)
	}
	for action := range forms["company-c"].Actions {
		if status, _ := do(open(t), "/customers/dana/actions/"+action, "{}"); status == 404 {
			t.Errorf("%s is in the form and not in the company", action)
		}
	}
}

// Run with: go test -race
func TestPaymentsAtTheSameMoment(t *testing.T) {
	c := open(t)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { do(c, "/customers/dana/actions/pay_bill", `{"amount":"100.00"}`) })
	}
	wg.Wait()
	if got := c.Customers["dana"].Bill; got != 2000 {
		t.Errorf("the bill is %s, want 20.00: only four payments fit", got)
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON": `hello`, "no name": `{"customers":{"dana":{"plan":"basic"}}}`, "no customers": `{"name":"company-c"}`,
		"unknown field": `{"name":"company-c","customers":{"dana":{"claim":"approved"}}}`,
		"bad bill":      `{"name":"company-c","customers":{"dana":{"bill":420}}}`,
	} {
		path := filepath.Join(t.TempDir(), "company.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := load(path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
