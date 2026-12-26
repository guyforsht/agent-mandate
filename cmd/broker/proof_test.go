package main

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"agent-mandate/internal/proof"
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

// Someone who can read the traffic has a whole request: the mandate and the proof.
func TestRecordedRequest(t *testing.T) {
	const good, bad = `{"address":"5 New Street"}`, `{"address":"9 Thief Road"}`
	tests := []struct {
		name, path, body, want string
	}{
		{"sent again", addressPath, good, "the proof was already used"},
		{"with another address", addressPath, bad, "the proof belongs to another request"},
		{"for another action", readPath, good, "the proof belongs to another request"},
		{"with something after the address", addressPath + "?x=1", good, "the proof belongs to another request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, company, logged, id, token := newAskingBroker(t)
			b.policy = allowAll
			real := newAgentRequest(addressPath, "Bearer "+token, good)
			rec := httptest.NewRecorder()
			b.routes().ServeHTTP(rec, real)
			if rec.Code != 200 {
				t.Fatalf("the real request: %d %s", rec.Code, rec.Body)
			}
			logged.Reset()

			copied := httptest.NewRequest("POST", tt.path, strings.NewReader(tt.body))
			copied.Header = real.Header.Clone()
			rec = httptest.NewRecorder()
			b.routes().ServeHTTP(rec, copied)
			wantAnswer(t, rec, 403, tt.want)
			if len(company.paths) != 1 {
				t.Errorf("%d requests reached the company, want only the real one", len(company.paths))
			}
			// So dana can see that someone else tried to use this mandate.
			if !strings.Contains(logged.String(), id) || !strings.Contains(logged.String(), tt.want) {
				t.Errorf("the log does not show it: %s", logged)
			}
			if strings.Contains(logged.String(), real.Header.Get(proof.Header)) {
				t.Error("the log contains the proof")
			}
		})
	}
}

// 30 copies of one request at the same moment.
func TestOneProofTogether(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	header := newAgentRequest(readPath, "Bearer "+token, "").Header
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			req := httptest.NewRequest("POST", readPath, nil)
			req.Header = header.Clone()
			b.routes().ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	wg.Wait()
	if len(company.paths) != 1 {
		t.Errorf("%d requests reached the company, want 1", len(company.paths))
	}
}

// A thief must not learn from /verify what the mandate allows.
func TestVerifyNeedsAProof(t *testing.T) {
	b, _, _, _, token := newAskingBroker(t)
	body := `{"mandate":"` + token + `","company":"company-a","action":"read_claim"}`
	rec := httptest.NewRecorder()
	b.routes().ServeHTTP(rec, httptest.NewRequest("POST", "/verify", strings.NewReader(body)))
	wantAnswer(t, rec, 200, `{"allowed":false,"reason":"the request is not signed by the agent's key"}`)
}
