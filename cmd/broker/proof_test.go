package main

import (
	"net/http/httptest"
	"testing"
)

// Attempt 6 in docs/findings.md: a thief has a copy of the mandate, and nothing else.
func TestStolenMandateAloneIsDenied(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)

	req := httptest.NewRequest("POST", readPath, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	b.routes().ServeHTTP(rec, req)

	if rec.Code != 403 || len(company.paths) != 0 {
		t.Errorf("got %d %s and %d requests reached the company, want 403 and 0", rec.Code, rec.Body, len(company.paths))
	}
}
