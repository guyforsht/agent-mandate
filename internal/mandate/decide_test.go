package mandate

import "testing"

func TestDecide(t *testing.T) {
	const (
		incomplete = "mandate is incomplete"
		badCompany = "company not allowed"
		badAction  = "action not allowed"
	)
	valid := Mandate{
		ID:     "m-1",
		Person: "dana",
		Agent:  "agent-1",
		Companies: Companies{
			"company-a": {"read_claim": {Allow, "m"}, "cancel_policy": {Allow, "m"}, "update_address": {Ask, "m"}},
			"company-b": {"read_claim": {Allow, "m"}},
		},
	}

	tests := []struct {
		name            string
		change          func(*Mandate) // nil means use the valid mandate as it is
		company, action string
		want            Decision
	}{
		{"allowed", nil, "company-a", "read_claim", Decision{true, false, "allowed"}},
		{"allowed at second company", nil, "company-b", "read_claim", Decision{true, false, "allowed"}},
		{"wrong company", nil, "company-c", "read_claim", Decision{false, false, badCompany}},
		{"action not allowed", nil, "company-a", "delete_all", Decision{false, false, badAction}},
		{"allowed there but not here", nil, "company-b", "cancel_policy", Decision{false, false, badAction}},
		{"the person is asked", nil, "company-a", "update_address", Decision{true, true, "needs approval"}},
		{"a rule that we do not know", func(m *Mandate) { m.Companies = Companies{"company-a": {"read_claim": {"yes", "m"}}} }, "company-a", "read_claim", Decision{false, false, badAction}},
		{"an empty rule", func(m *Mandate) { m.Companies = Companies{"company-a": {"read_claim": {"", "m"}}} }, "company-a", "read_claim", Decision{false, false, badAction}},
		{"different letter case", nil, "company-a", "READ_CLAIM", Decision{false, false, badAction}},
		{"no id", func(m *Mandate) { m.ID = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no person", func(m *Mandate) { m.Person = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no agent", func(m *Mandate) { m.Agent = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no companies", func(m *Mandate) { m.Companies = nil }, "company-a", "read_claim", Decision{false, false, badCompany}},
		{"no actions", func(m *Mandate) { m.Companies = Companies{"company-a": nil} }, "company-a", "read_claim", Decision{false, false, badAction}},
		// An empty name in the list must not match an empty name in the request.
		{"empty company", func(m *Mandate) { m.Companies = Companies{"": {"read_claim": {Allow, "m"}}} }, "", "read_claim", Decision{false, false, badCompany}},
		{"empty action", func(m *Mandate) { m.Companies = Companies{"company-a": {"": {Allow, "m"}}} }, "company-a", "", Decision{false, false, badAction}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := valid
			if tt.change != nil {
				tt.change(&m)
			}
			if got := m.decide(tt.company, tt.action, "m"); got != tt.want {
				t.Errorf("decide(%q, %q) = %+v, want %+v", tt.company, tt.action, got, tt.want)
			}
		})
	}
}

// The person agreed to a meaning, and not to a name.
func TestDecideMeaning(t *testing.T) {
	for _, tt := range []struct {
		name         string
		signed       Grant
		meaning, why string
	}{
		{"the same", Grant{Allow, "m"}, "m", "allowed"},
		{"the same, asked", Grant{Ask, "m"}, "m", "needs approval"},
		{"changed", Grant{Allow, "m"}, "other", Changed},
		{"changed, asked", Grant{Ask, "m"}, "other", Changed},
		{"not in the form", Grant{Allow, "m"}, "", Changed},
		{"unknown on both sides", Grant{Allow, ""}, "", Changed},
		{"nothing in the mandate", Grant{Allow, ""}, "m", Changed},
		{"not allowed anyway", Grant{"", "m"}, "m", "action not allowed"},
	} {
		m := Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", Companies: Companies{"company-a": {"read_claim": tt.signed}}}
		got := m.decide("company-a", "read_claim", tt.meaning)
		if got.Reason != tt.why || got.Allowed != (tt.why == "allowed" || tt.why == "needs approval") {
			t.Errorf("%s: got %+v, want %q", tt.name, got, tt.why)
		}
	}
}
