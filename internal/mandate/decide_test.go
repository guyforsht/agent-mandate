package mandate

import (
	"testing"

	"agent-mandate/internal/money"
)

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
			"company-a": {"read_claim": {Allow, "m", nil, nil}, "cancel_policy": {Allow, "m", nil, nil}, "update_address": {Ask, "m", nil, nil}},
			"company-b": {"read_claim": {Allow, "m", nil, nil}},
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
		{"a rule that we do not know", func(m *Mandate) { m.Companies = Companies{"company-a": {"read_claim": {"yes", "m", nil, nil}}} }, "company-a", "read_claim", Decision{false, false, badAction}},
		{"an empty rule", func(m *Mandate) { m.Companies = Companies{"company-a": {"read_claim": {"", "m", nil, nil}}} }, "company-a", "read_claim", Decision{false, false, badAction}},
		{"different letter case", nil, "company-a", "READ_CLAIM", Decision{false, false, badAction}},
		{"no id", func(m *Mandate) { m.ID = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no person", func(m *Mandate) { m.Person = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no agent", func(m *Mandate) { m.Agent = "" }, "company-a", "read_claim", Decision{false, false, incomplete}},
		{"no companies", func(m *Mandate) { m.Companies = nil }, "company-a", "read_claim", Decision{false, false, badCompany}},
		{"no actions", func(m *Mandate) { m.Companies = Companies{"company-a": nil} }, "company-a", "read_claim", Decision{false, false, badAction}},
		// An empty name in the list must not match an empty name in the request.
		{"empty company", func(m *Mandate) { m.Companies = Companies{"": {"read_claim": {Allow, "m", nil, nil}}} }, "", "read_claim", Decision{false, false, badCompany}},
		{"empty action", func(m *Mandate) { m.Companies = Companies{"company-a": {"": {Allow, "m", nil, nil}}} }, "company-a", "", Decision{false, false, badAction}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := valid
			if tt.change != nil {
				tt.change(&m)
			}
			if got := m.decide(tt.company, tt.action, "m", nil, ""); got != tt.want {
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
		{"the same", Grant{Allow, "m", nil, nil}, "m", "allowed"},
		{"the same, asked", Grant{Ask, "m", nil, nil}, "m", "needs approval"},
		{"changed", Grant{Allow, "m", nil, nil}, "other", Changed},
		{"changed, asked", Grant{Ask, "m", nil, nil}, "other", Changed},
		{"not in the form", Grant{Allow, "m", nil, nil}, "", Changed},
		{"unknown on both sides", Grant{Allow, "", nil, nil}, "", Changed},
		{"nothing in the mandate", Grant{Allow, "", nil, nil}, "m", Changed},
		{"not allowed anyway", Grant{"", "m", nil, nil}, "m", "action not allowed"},
	} {
		m := Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", Companies: Companies{"company-a": {"read_claim": tt.signed}}}
		got := m.decide("company-a", "read_claim", tt.meaning, nil, "")
		if got.Reason != tt.why || got.Allowed != (tt.why == "allowed" || tt.why == "needs approval") {
			t.Errorf("%s: got %+v, want %q", tt.name, got, tt.why)
		}
	}
}

func TestDecideAmount(t *testing.T) {
	units := func(a money.Amount) *money.Amount { return &a }
	limit := &Limit{Alone: 100, Most: 500}
	for _, tt := range []struct {
		name   string
		signed Grant
		amount *money.Amount
		want   Decision
	}{
		{"under", Grant{Allow, "m", limit, nil}, units(1), Decision{true, false, "allowed"}},
		{"exactly alone", Grant{Allow, "m", limit, nil}, units(100), Decision{true, false, "allowed"}},
		{"a little more", Grant{Allow, "m", limit, nil}, units(101), Decision{true, true, "needs approval"}},
		{"exactly the most", Grant{Allow, "m", limit, nil}, units(500), Decision{true, true, "needs approval"}},
		{"over", Grant{Allow, "m", limit, nil}, units(501), Decision{false, false, OverLimit}},
		{"always asked", Grant{Ask, "m", &Limit{Most: 500}, nil}, units(1), Decision{true, true, "needs approval"}},
		{"asked, and over", Grant{Ask, "m", &Limit{Most: 500}, nil}, units(501), Decision{false, false, OverLimit}},
		// Ask stays, also with a limit that Issue would not sign.
		{"asked, with alone", Grant{Ask, "m", limit, nil}, units(1), Decision{true, true, "needs approval"}},
		{"no amount", Grant{Allow, "m", limit, nil}, nil, Decision{false, false, NoAmount}},
		{"zero", Grant{Allow, "m", limit, nil}, units(0), Decision{false, false, NoAmount}},
		{"negative", Grant{Allow, "m", limit, nil}, units(-1), Decision{false, false, NoAmount}},
		{"no limit is not unlimited", Grant{Allow, "m", nil, nil}, units(1), Decision{false, false, NoLimit}},
		{"an empty limit", Grant{Allow, "m", &Limit{}, nil}, units(1), Decision{false, false, OverLimit}},
	} {
		m := Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", Companies: Companies{"company-a": {"pay": tt.signed}}}
		if got := m.decide("company-a", "pay", "m", tt.amount, ""); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestDecideTarget(t *testing.T) {
	known := []Target{{"landlord", "1111"}, {"electricity", "2222"}}
	units := func(a money.Amount) *money.Amount { return &a }
	limit := &Limit{Alone: 100, Most: 500}
	for _, tt := range []struct {
		name   string
		signed Grant
		amount *money.Amount
		target string
		want   Decision
	}{
		{"in the list", Grant{Allow, "m", nil, known}, nil, "1111", Decision{true, false, "allowed"}},
		{"the second one", Grant{Allow, "m", nil, known}, nil, "2222", Decision{true, false, "allowed"}},
		{"in the list, asked anyway", Grant{Ask, "m", nil, known}, nil, "1111", Decision{true, true, "needs approval"}},
		{"not in the list", Grant{Allow, "m", nil, known}, nil, "9999", Decision{true, true, "needs approval"}},
		{"written in another way", Grant{Allow, "m", nil, known}, nil, "01111", Decision{true, true, "needs approval"}},
		{"a part of one", Grant{Allow, "m", nil, known}, nil, "111", Decision{true, true, "needs approval"}},
		{"a name is not a value", Grant{Allow, "m", nil, known}, nil, "landlord", Decision{true, true, "needs approval"}},
		{"an empty list", Grant{Allow, "m", nil, []Target{}}, nil, "1111", Decision{true, true, "needs approval"}},
		{"no list is not everyone", Grant{Allow, "m", nil, nil}, nil, "1111", Decision{false, false, NoTargets}},
		{"no target", Grant{Allow, "m", nil, known}, nil, "", Decision{false, false, NoTarget}},
		{"no target, and an empty one in the list", Grant{Allow, "m", nil, []Target{{"x", ""}}}, nil, "", Decision{false, false, NoTarget}},
		// With money, the stricter answer wins.
		{"in the list, little", Grant{Allow, "m", limit, known}, units(100), "1111", Decision{true, false, "allowed"}},
		{"in the list, more", Grant{Allow, "m", limit, known}, units(101), "1111", Decision{true, true, "needs approval"}},
		{"not in the list, little", Grant{Allow, "m", limit, known}, units(1), "9999", Decision{true, true, "needs approval"}},
		{"in the list, too much", Grant{Allow, "m", limit, known}, units(501), "1111", Decision{false, false, OverLimit}},
		{"not in the list, too much", Grant{Allow, "m", limit, known}, units(501), "9999", Decision{false, false, OverLimit}},
	} {
		m := Mandate{ID: "m-1", Person: "dana", Agent: "agent-1", Companies: Companies{"company-a": {"send": tt.signed}}}
		if got := m.decide("company-a", "send", "m", tt.amount, tt.target); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
