// Package policy holds the fixed rules of each company, and combines them with what one mandate
// allows. The stricter answer always wins.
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

// Rules says for each action of one company what happens when a mandate allows it.
type Rules map[string]Outcome

// Policy holds the rules of each company. A company that is not here allows nothing.
type Policy map[string]Rules

// Load reads the policy file, for example {"company-a": {"read_claim": "allow", "cancel_policy": "ask"}}.
// A missing file, a company without rules or an unknown word is an error.
func Load(path string) (Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	var file map[string]map[string]string
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	if err := noRepeats(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return nil, fmt.Errorf("load policy: %w", err)
	}
	if len(file) == 0 {
		return nil, errors.New("load policy: file has no companies")
	}
	p := Policy{}
	for company, actions := range file {
		if len(actions) == 0 {
			return nil, fmt.Errorf("load policy: %q has no rules", company)
		}
		p[company] = Rules{}
		for action, word := range actions {
			outcome, ok := words[word]
			if !ok {
				return nil, fmt.Errorf("load policy: %q at %q is %q, want allow, ask or deny", action, company, word)
			}
			p[company][action] = outcome
		}
	}
	return p, nil
}

// noRepeats returns an error if a company, or an action of one company, is written twice. Go would
// keep only the last one, so a "deny" that a person sees in the file could have no effect.
// It reads one value, and calls itself for an object inside an object.
func noRepeats(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') { // a word has nothing inside
		return err
	}
	seen := map[any]bool{}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("%q is written twice", name)
		}
		seen[name] = true
		if err := noRepeats(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token() // the closing }
	return err
}

// Rule is what this company decided about this action. A company or an action that is not in the
// policy is a no.
func (p Policy) Rule(company, action string) Outcome {
	return p[company][action]
}

// UnknownAction and UnknownCompany stand for a name that is not in the policy, when a denied request is shown.
const (
	UnknownAction  = "unknown action"
	UnknownCompany = "unknown company"
)

// Names returns the company and the action of a request in words that may be shown. An agent can ask for an action
// with any name, so a name that is not in the policy is never passed on. Otherwise it could write a message there.
func (p Policy) Names(company, action string) (string, string) {
	rules, known := p[company]
	if !known {
		return UnknownCompany, UnknownAction
	}
	if _, known := rules[action]; !known {
		return company, UnknownAction
	}
	return company, action
}

// Decide combines the answer of the mandate with the rule of this company for this action. The
// policy can only make an answer stricter: it never allows what the mandate does not.
func (p Policy) Decide(fromMandate mandate.Decision, company, action string) Decision {
	if !fromMandate.Allowed {
		return Decision{Reason: fromMandate.Reason}
	}
	rules, known := p[company]
	if !known {
		return Decision{Reason: "company is not in the policy"}
	}
	if _, known := rules[action]; !known {
		return Decision{Reason: "action is not in the policy"}
	}
	switch p.Rule(company, action) {
	case Allow:
		if fromMandate.Ask { // the company asked when the person signed, and is less strict now
			return Decision{NeedsApproval, "needs approval"}
		}
		return Decision{Allow, fromMandate.Reason}
	case NeedsApproval:
		return Decision{NeedsApproval, "needs approval"}
	default:
		return Decision{Reason: "denied by the policy"}
	}
}
