package policy

import (
	"os"
	"path/filepath"
	"reflect"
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

func TestLoad(t *testing.T) {
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "policy.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	p, err := Load(write(`{"a": {"read": "allow", "cancel": "ask"}, "b": {"read": "deny"}}`))
	want := Policy{"a": {"read": Allow, "cancel": NeedsApproval}, "b": {"read": Deny}}
	if err != nil || !reflect.DeepEqual(p, want) {
		t.Errorf("got %v, %v, want %v", p, err, want)
	}

	bad := map[string]string{
		"missing file":              filepath.Join(t.TempDir(), "missing.json"),
		"empty file":                write(""),
		"no companies":              write(`{}`),
		"null":                      write(`null`),
		"not JSON":                  write(`read: allow`),
		"company without rules":     write(`{"a": {"read": "allow"}, "b": {}}`),
		"company is null":           write(`{"a": {"read": "allow"}, "b": null}`),
		"old file, with no company": write(`{"read": "allow", "cancel": "ask"}`),
		"action twice":              write(`{"a": {"read": "deny", "read": "allow"}}`),
		"company twice":             write(`{"a": {"read": "deny"}, "b": {"read": "ask"}, "a": {"read": "allow"}}`),
		"twice in the last one":     write(`{"a": {"read": "deny"}, "b": {"read": "deny", "read": "allow"}}`),
		"unknown word":              write(`{"a": {"read": "yes"}}`),
		"empty word":                write(`{"a": {"read": ""}}`),
		"wrong case":                write(`{"a": {"read": "Allow"}}`),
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
	rules := Rules{"read_claim": Allow, "update_address": NeedsApproval, "cancel_policy": NeedsApproval}
	if want := (Policy{"company-a": rules, "company-b": rules}); !reflect.DeepEqual(p, want) {
		t.Errorf("got %v, want %v", p, want)
	}
}
