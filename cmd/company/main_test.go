package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestActions(t *testing.T) {
	a, err := load("../../deploy/compose/company-a.json")
	if err != nil {
		t.Fatal(err)
	}
	b, err := load("../../deploy/compose/company-b.json")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		company    *company
		method     string
		path       string
		wantStatus int
		wantBody   string // empty means the body is not checked
	}{
		{"dana at company-a", a, "POST", "/customers/dana/actions/read_claim", 200,
			`{"company":"company-a","customer":"dana","claim":"in review"}`},
		{"dana at company-b", b, "POST", "/customers/dana/actions/read_claim", 200,
			`{"company":"company-b","customer":"dana","claim":"approved"}`},
		{"facts for the broker", a, "GET", "/customers/dana/facts", 200,
			`{"company":"company-a","customer":"dana","claim":"in review"}`},
		{"facts about nobody", a, "GET", "/customers/nobody/facts", 404, ""},
		{"customer of the other company", b, "POST", "/customers/yossi/actions/read_claim", 404,
			`{"error":"no such customer"}`},
		{"unknown action", a, "POST", "/customers/dana/actions/delete_everything", 404, ""},
		{"wrong method", a, "GET", "/customers/dana/actions/read_claim", 405, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.company.routes().ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); tt.wantBody != "" && got != tt.wantBody {
				t.Errorf("body = %s, want %s", got, tt.wantBody)
			}
		})
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	tests := map[string]string{
		"not JSON":      `hello`,
		"no name":       `{"customers":{"dana":{"claim":"approved"}}}`,
		"no customers":  `{"name":"company-a"}`,
		"unknown field": `{"name":"company-a","customers":{"dana":{"clame":"approved"}}}`,
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "company.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := load(path); err == nil {
				t.Error("load accepted a bad file")
			}
		})
	}
	if _, err := load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("load accepted a missing file")
	}
}

func do(c *company, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	c.routes().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// Each action changes only what it should, for only one customer.
func TestActionsThatChange(t *testing.T) {
	c, err := load("../../deploy/compose/company-a.json")
	if err != nil {
		t.Fatal(err)
	}
	dana, yossi := c.Customers["dana"], c.Customers["yossi"]

	status, body := do(c, "/customers/dana/actions/update_address", `{"address":"5 New Street"}`)
	if want := `{"company":"company-a","customer":"dana","address":"5 New Street"}`; status != 200 || body != want {
		t.Errorf("update_address: got %d %s, want 200 %s", status, body, want)
	}
	dana.Address = "5 New Street"
	if c.Customers["dana"] != dana {
		t.Errorf("after update_address: %+v, want %+v", c.Customers["dana"], dana)
	}

	for range 2 { // cancelling twice must be safe
		status, body = do(c, "/customers/dana/actions/cancel_policy", "")
		if want := `{"company":"company-a","customer":"dana","policy":"cancelled"}`; status != 200 || body != want {
			t.Errorf("cancel_policy: got %d %s, want 200 %s", status, body, want)
		}
	}
	dana.Policy = "cancelled"
	if c.Customers["dana"] != dana {
		t.Errorf("after cancel_policy: %+v, want %+v", c.Customers["dana"], dana)
	}

	for _, action := range []string{"update_address", "cancel_policy"} {
		if status, _ := do(c, "/customers/nobody/actions/"+action, `{"address":"x"}`); status != 404 {
			t.Errorf("%s for an unknown customer: status = %d, want 404", action, status)
		}
	}
	if c.Customers["yossi"] != yossi || len(c.Customers) != 2 {
		t.Errorf("other customers changed: %+v", c.Customers)
	}
}

func TestBadAddressChangesNothing(t *testing.T) {
	c, err := load("../../deploy/compose/company-a.json")
	if err != nil {
		t.Fatal(err)
	}
	before := c.Customers["dana"]
	for _, body := range []string{"", "hello", `{}`, `{"address":"  "}`, `{"address":"x","customer":"yossi"}`} {
		if status, _ := do(c, "/customers/dana/actions/update_address", body); status != 400 {
			t.Errorf("body %q: status = %d, want 400", body, status)
		}
	}
	if c.Customers["dana"] != before {
		t.Errorf("customer changed: %+v", c.Customers["dana"])
	}
}

// Run with: go test -race
func TestConcurrentActions(t *testing.T) {
	c, err := load("../../deploy/compose/company-a.json")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { do(c, "/customers/dana/actions/update_address", `{"address":"5 New Street"}`) })
		wg.Go(func() { do(c, "/customers/dana/actions/cancel_policy", "") })
		wg.Go(func() { do(c, "/customers/dana/actions/read_claim", "") })
	}
	wg.Wait()
	if got := c.Customers["dana"]; got.Address != "5 New Street" || got.Policy != "cancelled" {
		t.Errorf("a change was lost: %+v", got)
	}
}
