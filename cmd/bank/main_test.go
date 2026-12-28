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

func open(t *testing.T) *bank {
	t.Helper()
	b, err := load("../../deploy/compose/company-d.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func do(b *bank, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	b.routes().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestActions(t *testing.T) {
	const start = `"balance":"9000.00"}`
	for _, tt := range []struct {
		name, path, body string
		status           int
		want, after      string // after is what read_balance says then
	}{
		{"read", "read_balance", ``, 200, start, start},
		{"transfer", "transfer", `{"amount":"4000.00","to":"1111"}`, 200, `"balance":"5000.00","sent":[{"amount":"4000.00","to":"1111"}]`, `"balance":"5000.00"`},
		{"too much", "transfer", `{"amount":"9000.01","to":"1111"}`, 409, "not enough", start},
		{"to nobody", "transfer", `{"amount":"1.00"}`, 400, "missing", start},
		{"nothing", "transfer", `{"to":"1111"}`, 400, "missing", start},
		{"negative", "transfer", `{"amount":"-1.00","to":"1111"}`, 400, "not valid", start},
		{"something more", "transfer", `{"amount":"1.00","to":"1111","text":"hello"}`, 400, "not valid", start},
		{"unknown action", "pay_bill", ``, 404, "", start},
	} {
		b := open(t)
		if status, body := do(b, "/customers/dana/actions/"+tt.path, tt.body); status != tt.status || !strings.Contains(body, tt.want) {
			t.Errorf("%s: got %d %s, want %d %s", tt.name, status, body, tt.status, tt.want)
		}
		if _, body := do(b, "/customers/dana/actions/read_balance", ""); !strings.Contains(body, tt.after) {
			t.Errorf("%s: after it %s, want %s", tt.name, body, tt.after)
		}
	}
	for _, action := range []string{"read_balance", "transfer"} {
		if status, _ := do(open(t), "/customers/nobody/actions/"+action, `{"amount":"1.00","to":"1111"}`); status != 404 {
			t.Errorf("unknown customer, %s: status = %d", action, status)
		}
	}
}

// Every action in the form exists here. Otherwise a person could agree to something that always fails.
func TestFormFitsTheBank(t *testing.T) {
	forms, err := form.Load("../../companies")
	if err != nil {
		t.Fatal(err)
	}
	if len(forms["company-d"].Actions) == 0 {
		t.Fatal("there is no form")
	}
	for action := range forms["company-d"].Actions {
		if status, _ := do(open(t), "/customers/dana/actions/"+action, "{}"); status == 404 {
			t.Errorf("%s is in the form and not in the bank", action)
		}
	}
}

// Run with: go test -race
func TestTransfersAtTheSameMoment(t *testing.T) {
	b := open(t)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { do(b, "/customers/dana/actions/transfer", `{"amount":"4000.00","to":"1111"}`) })
	}
	wg.Wait()
	if got := b.Customers["dana"]; got.Balance != 100000 || len(got.Sent) != 2 {
		t.Errorf("got %+v, want two transfers and 1000.00", got)
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON": `hello`, "no name": `{"customers":{"dana":{"balance":"1.00"}}}`, "no customers": `{"name":"company-d"}`,
		"unknown field": `{"name":"company-d","customers":{"dana":{"claim":"approved"}}}`,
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
