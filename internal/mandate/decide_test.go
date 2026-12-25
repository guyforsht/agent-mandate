package mandate

import "testing"

func TestDecide(t *testing.T) {
	const (
		incomplete = "mandate is incomplete"
		badCompany = "company not allowed"
		badAction  = "action not allowed"
	)
	valid := Mandate{
		ID:        "m-1",
		Person:    "dana",
		Agent:     "agent-1",
		Companies: []string{"company-a", "company-b"},
		Actions:   []string{"read_claim"},
	}

	tests := []struct {
		name            string
		change          func(*Mandate) // nil means use the valid mandate as it is
		company, action string
		want            Decision
	}{
		{"allowed", nil, "company-a", "read_claim", Decision{true, "allowed"}},
		{"allowed at second company", nil, "company-b", "read_claim", Decision{true, "allowed"}},
		{"wrong company", nil, "company-c", "read_claim", Decision{false, badCompany}},
		{"action not allowed", nil, "company-a", "cancel_policy", Decision{false, badAction}},
		{"different letter case", nil, "company-a", "READ_CLAIM", Decision{false, badAction}},
		{"no id", func(m *Mandate) { m.ID = "" }, "company-a", "read_claim", Decision{false, incomplete}},
		{"no person", func(m *Mandate) { m.Person = "" }, "company-a", "read_claim", Decision{false, incomplete}},
		{"no agent", func(m *Mandate) { m.Agent = "" }, "company-a", "read_claim", Decision{false, incomplete}},
		{"no companies", func(m *Mandate) { m.Companies = nil }, "company-a", "read_claim", Decision{false, badCompany}},
		{"no actions", func(m *Mandate) { m.Actions = nil }, "company-a", "read_claim", Decision{false, badAction}},
		// An empty name in the list must not match an empty name in the request.
		{"empty company", func(m *Mandate) { m.Companies = []string{""} }, "", "read_claim", Decision{false, badCompany}},
		{"empty action", func(m *Mandate) { m.Actions = []string{""} }, "company-a", "", Decision{false, badAction}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := valid
			if tt.change != nil {
				tt.change(&m)
			}
			if got := m.decide(tt.company, tt.action); got != tt.want {
				t.Errorf("decide(%q, %q) = %+v, want %+v", tt.company, tt.action, got, tt.want)
			}
		})
	}
}
