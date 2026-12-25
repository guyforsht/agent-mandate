package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
