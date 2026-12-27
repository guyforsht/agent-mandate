package mandate

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

func validRequest(now time.Time) Mandate {
	return Mandate{
		Person:    "dana",
		Agent:     "agent-1",
		AgentKey:  make(ed25519.PublicKey, ed25519.PublicKeySize),
		Companies: Companies{"company-a": {"read_claim": {Allow, "m"}}, "company-b": {"read_claim": {Allow, "m"}}},
		ExpiresAt: now.Add(time.Hour),
	}
}

func TestIssue(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	request := validRequest(time.Now())

	id, token, err := Issue(request, privateKey)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	got, err := Verify(token, publicKey)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if id == "" || got.ID != id {
		t.Errorf("id in token = %q, returned id = %q", got.ID, id)
	}
	if got.Person != "dana" || got.Agent != "agent-1" {
		t.Errorf("person, agent = %q, %q", got.Person, got.Agent)
	}

	secondID, _, err := Issue(request, privateKey)
	if err != nil {
		t.Fatalf("second Issue: %v", err)
	}
	if secondID == id {
		t.Error("two mandates got the same id")
	}
}

func TestIssueRejectsInvalidRequest(t *testing.T) {
	_, privateKey := newKeys(t)
	id, token, err := Issue(Mandate{}, privateKey)
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("error = %v, want %v", err, ErrInvalid)
	}
	if id != "" || token != "" {
		t.Error("an invalid request still returned a mandate")
	}
}

func TestValidate(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name   string
		change func(*Mandate)
		wantOK bool
	}{
		{"valid", func(m *Mandate) {}, true},
		{"exactly 30 days", func(m *Mandate) { m.ExpiresAt = now.Add(MaxLifetime) }, true},
		{"more than 30 days", func(m *Mandate) { m.ExpiresAt = now.Add(MaxLifetime + time.Second) }, false},
		{"expires now", func(m *Mandate) { m.ExpiresAt = now }, false},
		{"no expiry", func(m *Mandate) { m.ExpiresAt = time.Time{} }, false},
		{"no person", func(m *Mandate) { m.Person = "" }, false},
		{"no agent", func(m *Mandate) { m.Agent = "" }, false},
		{"no agent key", func(m *Mandate) { m.AgentKey = nil }, false},
		{"short agent key", func(m *Mandate) { m.AgentKey = m.AgentKey[:31] }, false},
		{"no companies", func(m *Mandate) { m.Companies = nil }, false},
		{"empty company name", func(m *Mandate) { m.Companies[""] = map[string]Grant{"read_claim": {Allow, "m"}} }, false},
		{"no actions", func(m *Mandate) { m.Companies["company-b"] = nil }, false},
		{"empty action name", func(m *Mandate) { m.Companies["company-b"][""] = Grant{Allow, "m"} }, false},
		{"different actions", func(m *Mandate) { m.Companies["company-b"]["cancel_policy"] = Grant{Ask, "m"} }, true},
		{"unknown rule", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{"yes", "m"} }, false},
		{"empty rule", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{"", "m"} }, false},
		{"no meaning", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{Allow, ""} }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validRequest(now)
			tt.change(&m)
			err := m.validate(now)
			if tt.wantOK && err != nil {
				t.Errorf("validate: %v", err)
			}
			if !tt.wantOK && !errors.Is(err, ErrInvalid) {
				t.Errorf("error = %v, want %v", err, ErrInvalid)
			}
		})
	}
}
