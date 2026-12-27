package policy

import (
	"testing"

	"agent-mandate/internal/mandate"
)

func TestDecide(t *testing.T) {
	p := Policy{
		"a": {"read": Allow, "cancel": NeedsApproval, "delete": Deny},
		"b": {"read": NeedsApproval, "cancel": Allow},
	}
	yes := mandate.Decision{Allowed: true, Reason: "allowed"}
	asked := mandate.Decision{Allowed: true, Ask: true, Reason: "needs approval"}
	no := mandate.Decision{Reason: "action not allowed"}

	tests := []struct {
		name        string
		policy      Policy
		fromMandate mandate.Decision
		company     string
		action      string
		want        Decision
	}{
		{"both allow", p, yes, "a", "read", Decision{Allow, "allowed"}},
		{"policy allows now, but asked when the person signed", p, asked, "a", "read", Decision{NeedsApproval, "needs approval"}},
		{"both ask", p, asked, "a", "cancel", Decision{NeedsApproval, "needs approval"}},
		{"policy denies now, but asked when the person signed", p, asked, "a", "delete", Decision{Deny, "denied by the policy"}},
		{"policy asks", p, yes, "a", "cancel", Decision{NeedsApproval, "needs approval"}},
		{"policy denies", p, yes, "a", "delete", Decision{Deny, "denied by the policy"}},
		{"policy does not know the action", p, yes, "a", "other", Decision{Deny, "action is not in the policy"}},
		{"another company asks where the first allows", p, yes, "b", "read", Decision{NeedsApproval, "needs approval"}},
		{"another company allows where the first asks", p, yes, "b", "cancel", Decision{Allow, "allowed"}},
		{"a rule of another company does not count", p, yes, "b", "delete", Decision{Deny, "action is not in the policy"}},
		{"policy does not know the company", p, yes, "c", "read", Decision{Deny, "company is not in the policy"}},
		{"different letter case", p, yes, "A", "read", Decision{Deny, "company is not in the policy"}},
		{"no policy", nil, yes, "a", "read", Decision{Deny, "company is not in the policy"}},
		{"mandate denies, policy allows", p, no, "a", "read", Decision{Deny, "action not allowed"}},
		{"mandate denies, policy asks: the person is not bothered", p, no, "a", "cancel", Decision{Deny, "action not allowed"}},
		{"empty mandate decision", p, mandate.Decision{}, "a", "read", Decision{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.policy.Decide(tt.fromMandate, tt.company, tt.action); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestEmptyOutcomeIsDeny(t *testing.T) {
	var o Outcome
	if o != Deny || o.String() != "deny" || Outcome(99).String() != "deny" {
		t.Error("an empty or unknown outcome is not deny")
	}
}
