// Package policy holds the fixed rules that apply to every mandate, and combines them with
// what one mandate allows. The stricter answer always wins.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"agent-mandate/internal/mandate"
)

// Outcome is one of the three possible answers. An empty Outcome means "no".
type Outcome int

const (
	Deny Outcome = iota
	NeedsApproval
	Allow
)

func (o Outcome) String() string {
	switch o {
	case Allow:
		return "allow"
	case NeedsApproval:
		return "needs approval"
	default:
		return "deny"
	}
}

// words are the only values that the policy file may contain.
var words = map[string]Outcome{"deny": Deny, "ask": NeedsApproval, "allow": Allow}

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Outcome Outcome
	Reason  string
}

// Policy says for each action what happens when a mandate allows it.
type Policy map[string]Outcome

// Load reads the policy file, for example {"read_claim": "allow", "cancel_policy": "ask"}.
// A missing file, an empty one or an unknown word is an error.
func Load(path string) (Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	var rules map[string]string
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	if err := noRepeats(data); err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	if len(rules) == 0 {
		return nil, errors.New("load policy: file has no rules")
	}
	p := Policy{}
	for action, word := range rules {
		outcome, ok := words[word]
		if !ok {
			return nil, fmt.Errorf("load policy: %q is %q, want allow, ask or deny", action, word)
		}
		p[action] = outcome
	}
	return p, nil
}

// noRepeats returns an error if an action is written twice. Go would keep only the last one, so
// a "deny" that a person sees in the file could have no effect.
func noRepeats(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil { // the opening {
		return err
	}
	seen := map[any]bool{}
	for decoder.More() {
		action, err := decoder.Token()
		if err != nil {
			return err
		}
		if _, err := decoder.Token(); err != nil { // its word
			return err
		}
		if seen[action] {
			return fmt.Errorf("%q is written twice", action)
		}
		seen[action] = true
	}
	return nil
}

// Decide combines the answer of the mandate with the rule for this action. The policy can
// only make an answer stricter: it never allows what the mandate does not.
func (p Policy) Decide(fromMandate mandate.Decision, action string) Decision {
	if !fromMandate.Allowed {
		return Decision{Reason: fromMandate.Reason}
	}
	rule, known := p[action]
	switch {
	case !known:
		return Decision{Reason: "action is not in the policy"}
	case rule == Allow:
		return Decision{Allow, fromMandate.Reason}
	case rule == NeedsApproval:
		return Decision{NeedsApproval, "needs approval"}
	default:
		return Decision{Reason: "denied by the policy"}
	}
}
