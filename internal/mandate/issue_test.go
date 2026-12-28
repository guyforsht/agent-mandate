package mandate

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/money"
)

func validRequest(now time.Time) Mandate {
	return Mandate{
		Person:    "dana",
		Agent:     "agent-1",
		AgentKey:  make(ed25519.PublicKey, ed25519.PublicKeySize),
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}, "company-b": {"read_claim": {Allow, "m", nil, nil}}},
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
		{"empty company name", func(m *Mandate) { m.Companies[""] = map[string]Grant{"read_claim": {Allow, "m", nil, nil}} }, false},
		{"no actions", func(m *Mandate) { m.Companies["company-b"] = nil }, false},
		{"empty action name", func(m *Mandate) { m.Companies["company-b"][""] = Grant{Allow, "m", nil, nil} }, false},
		{"different actions", func(m *Mandate) { m.Companies["company-b"]["cancel_policy"] = Grant{Ask, "m", nil, nil} }, true},
		{"unknown rule", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{"yes", "m", nil, nil} }, false},
		{"empty rule", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{"", "m", nil, nil} }, false},
		{"a payment", limited(Allow, 100, 500), true},
		{"a payment, always alone", limited(Allow, 500, 500), true},
		{"a payment, always asked", limited(Ask, 0, 500), true},
		{"alone over the most", limited(Allow, 501, 500), false},
		{"no most", limited(Ask, 0, 0), false},
		{"negative", limited(Ask, -1, 500), false},
		{"allowed, but nothing alone", limited(Allow, 0, 500), false},
		{"asked, but something alone", limited(Ask, 100, 500), false},
		{"with totals", totals(Allow, 100, 300, 500, 1000), true},
		{"asked, with a total", totals(Ask, 0, 0, 500, 1000), true},
		{"total alone is all of it", totals(Allow, 100, 1000, 500, 1000), true},
		{"no totals", totals(Allow, 100, 0, 500, 0), false},
		{"no total alone", totals(Allow, 100, 0, 500, 1000), false},
		{"no total", totals(Ask, 0, 0, 500, 0), false},
		{"total alone under one payment", totals(Allow, 100, 99, 500, 1000), false},
		{"total under one payment", totals(Allow, 100, 300, 500, 499), false},
		{"total alone over the total", totals(Allow, 100, 1001, 500, 1000), false},
		{"asked, but a total alone", totals(Ask, 0, 100, 500, 1000), false},
		{"negative total", totals(Ask, 0, -1, 500, 1000), false},
		{"no meaning", func(m *Mandate) { m.Companies["company-b"]["read_claim"] = Grant{Allow, "", nil, nil} }, false},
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

func limited(rule Rule, alone, most money.Amount) func(*Mandate) {
	return func(m *Mandate) {
		m.Companies["company-b"]["pay"] = Grant{rule, "m", &Limit{alone, alone, most, most}, nil}
	}
}

func totals(rule Rule, alone, aloneTotal, most, mostTotal money.Amount) func(*Mandate) {
	return func(m *Mandate) {
		m.Companies["company-b"]["pay"] = Grant{rule, "m", &Limit{Alone: alone, AloneTotal: aloneTotal, Most: most, MostTotal: mostTotal}, nil}
	}
}

func TestValidateTargets(t *testing.T) {
	many := make([]Target, MaxTargets+1)
	for i := range many {
		many[i] = Target{fmt.Sprint("name ", i), fmt.Sprint(1000 + i)}
	}
	for _, tt := range []struct {
		name    string
		rule    Rule
		targets []Target
		wantOK  bool
	}{
		{"no list", Allow, nil, true}, // the authority knows whether this action needs one
		{"two", Allow, []Target{{"landlord", "1111"}, {"my friend", "2222"}}, true},
		{"as many as possible", Ask, many[:MaxTargets], true},
		{"too many", Ask, many, false},
		{"empty, asked", Ask, []Target{}, true},
		{"empty, alone", Allow, []Target{}, false},
		{"no name", Ask, []Target{{"", "1111"}}, false},
		{"no value", Ask, []Target{{"landlord", ""}}, false},
		{"hidden characters", Ask, []Target{{"land\u202elord", "1111"}}, false},
		{"two lines", Ask, []Target{{"landlord\nother", "1111"}}, false},
		{"a space at the end", Ask, []Target{{"landlord ", "1111"}}, false},
		{"a long name", Ask, []Target{{strings.Repeat("a", maxTargetName+1), "1111"}}, false},
		{"one name twice", Ask, []Target{{"landlord", "1111"}, {"Landlord", "2222"}}, false},
		{"one value twice", Ask, []Target{{"landlord", "1111"}, {"friend", "1111"}}, false},
	} {
		m := validRequest(time.Now())
		m.Companies["company-b"]["send"] = Grant{tt.rule, "m", nil, tt.targets}
		if err := m.validate(time.Now()); (err == nil) != tt.wantOK || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// An empty list and no list are different answers, so they must stay different in the signed text.
func TestEmptyListOfTargetsStays(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	m := validRequest(time.Now())
	m.Companies["company-a"]["send"] = Grant{Ask, "m", nil, []Target{}}
	_, token, err := Issue(m, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(token, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if list := got.Companies["company-a"]["send"].Targets; list == nil {
		t.Error("the empty list is gone")
	}
	if list := got.Companies["company-a"]["read_claim"].Targets; list != nil {
		t.Errorf("a list from nowhere: %v", list)
	}
}
