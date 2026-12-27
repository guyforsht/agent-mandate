package main

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/web"
)

func TestVerifyEndpoint(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	list := newTestStore(t)
	if err := list.Revoke("dana", "m-revoked"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	routes := (&broker{publicKey: publicKey, db: list, audit: audit.New(io.Discard, list), policy: allowAll}).routes()

	// body builds a request with a correctly signed mandate that allows only read_claim.
	body := func(id, company, action string) string {
		token, err := mandate.Sign(mandate.Mandate{
			ID:        id,
			Person:    "dana",
			Agent:     "agent-1",
			AgentKey:  agentPublic,
			Companies: allowed([]string{"company-a"}, []string{"read_claim"}),
			ExpiresAt: time.Now().Add(time.Hour),
		}, privateKey)
		if err != nil {
			t.Fatalf("Sign: %v", err)
		}
		data, err := json.Marshal(verifyRequest{Mandate: token, Company: company, Action: action})
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		return string(data)
	}

	tests := []struct {
		name       string
		body       string
		wantStatus int
		want       verifyResponse
	}{
		{"allowed", body("m-1", "company-a", "read_claim"), 200, verifyResponse{true, "allowed"}},
		{"action not allowed", body("m-1", "company-a", "cancel_policy"), 200, verifyResponse{false, "action not allowed"}},
		{"revoked", body("m-revoked", "company-a", "read_claim"), 200, verifyResponse{false, "mandate revoked"}},
		{"empty object", `{}`, 200, verifyResponse{false, "mandate is not valid"}},
		{"not JSON", `hello`, 400, verifyResponse{false, "request is not valid JSON"}},
		{"too large", `{"mandate":"` + strings.Repeat("a", web.MaxBodySize) + `"}`, 400, verifyResponse{false, "request is not valid JSON"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, newAgentRequest("/verify", "", tt.body))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			var got verifyResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("response is not JSON: %v", err)
			}
			if got != tt.want {
				t.Errorf("response = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestVerifyAcceptsOnlyPost(t *testing.T) {
	rec := httptest.NewRecorder()
	(&broker{}).routes().ServeHTTP(rec, httptest.NewRequest("GET", "/verify", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}
