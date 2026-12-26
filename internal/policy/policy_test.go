package policy

import (
	"os"
	"path/filepath"
	"testing"

	"agent-mandate/internal/mandate"
)

func TestDecide(t *testing.T) {
	p := Policy{"read": Allow, "cancel": NeedsApproval, "delete": Deny}
	yes := mandate.Decision{Allowed: true, Reason: "allowed"}
	no := mandate.Decision{Reason: "action not allowed"}

	tests := []struct {
		name        string
		policy      Policy
		fromMandate mandate.Decision
		action      string
		want        Decision
	}{
		{"both allow", p, yes, "read", Decision{Allow, "allowed"}},
		{"policy asks", p, yes, "cancel", Decision{NeedsApproval, "needs approval"}},
		{"policy denies", p, yes, "delete", Decision{Deny, "denied by the policy"}},
		{"policy does not know the action", p, yes, "other", Decision{Deny, "action is not in the policy"}},
		{"no policy", nil, yes, "read", Decision{Deny, "action is not in the policy"}},
		{"mandate denies, policy allows", p, no, "read", Decision{Deny, "action not allowed"}},
		{"mandate denies, policy asks: the person is not bothered", p, no, "cancel", Decision{Deny, "action not allowed"}},
		{"empty mandate decision", p, mandate.Decision{}, "read", Decision{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.policy.Decide(tt.fromMandate, tt.action); got != tt.want {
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

func TestLoad(t *testing.T) {
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "policy.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	p, err := Load(write(`{"read": "allow", "cancel": "ask", "delete": "deny"}`))
	if err != nil || len(p) != 3 || p["read"] != Allow || p["cancel"] != NeedsApproval || p["delete"] != Deny {
		t.Errorf("got %v, %v", p, err)
	}

	bad := map[string]string{
		"missing file": filepath.Join(t.TempDir(), "missing.json"),
		"empty file":   write(""),
		"no rules":     write(`{}`),
		"null":         write(`null`),
		"not JSON":     write(`read: allow`),
		"twice":        write(`{"read": "deny", "read": "allow"}`),
		"unknown word": write(`{"read": "yes"}`),
		"empty word":   write(`{"read": ""}`),
		"wrong case":   write(`{"read": "Allow"}`),
	}
	for name, path := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(path); err == nil {
				t.Error("Load returned no error")
			}
		})
	}
}

// The file that the broker really uses. Changing a rule is a decision, so it changes this test.
func TestProjectPolicy(t *testing.T) {
	p, err := Load("../../policy.json")
	if err != nil {
		t.Fatal(err)
	}
	want := Policy{"read_claim": Allow, "update_address": NeedsApproval, "cancel_policy": NeedsApproval}
	if len(p) != len(want) {
		t.Errorf("got %v, want %v", p, want)
	}
	for action, rule := range want {
		if p[action] != rule {
			t.Errorf("%s: %v, want %v", action, p[action], rule)
		}
	}
}
