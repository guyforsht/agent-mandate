package mandate

import (
	"encoding/json"
	"testing"
	"time"
)

func TestToClaims(t *testing.T) {
	m := Mandate{
		ID:        "m-1",
		Person:    "dana",
		Agent:     "agent-1",
		Companies: []string{"company-a", "company-b"},
		Actions:   []string{"read_claim"},
		ExpiresAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	got, err := json.Marshal(m.toClaims())
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}

	want := `{"agent":"agent-1","actions":["read_claim"],` +
		`"iss":"agent-mandate-broker","sub":"dana",` +
		`"aud":["company-a","company-b"],"exp":1893456000,"jti":"m-1"}`
	if string(got) != want {
		t.Errorf("claims JSON:\n got %s\nwant %s", got, want)
	}
}
