package mandate

import (
	"crypto/ed25519"
	"encoding/json"
	"testing"
	"time"
)

func TestToClaims(t *testing.T) {
	m := Mandate{
		ID:        "m-1",
		Person:    "dana",
		Agent:     "agent-1",
		AgentKey:  make(ed25519.PublicKey, ed25519.PublicKeySize),
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}, "company-b": {"read_claim": {Allow, "m", nil, nil}}},
		ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	got, err := json.Marshal(m.toClaims())
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}

	want := `{"agent":"agent-1","companies":{"company-a":{"read_claim":{"rule":"allow","meaning":"m"}},"company-b":{"read_claim":{"rule":"allow","meaning":"m"}}},` +
		`"cnf":{"jwk":{"kty":"OKP","crv":"Ed25519","x":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}},` +
		`"iss":"agent-mandate-broker","sub":"dana",` +
		`"exp":1893456000,"jti":"m-1"}`
	if string(got) != want {
		t.Errorf("claims JSON:\n got %s\nwant %s", got, want)
	}
}
