// Package policy holds the fixed rules of each company, and combines them with what one mandate
// allows. The stricter answer always wins.
package policy

import "agent-mandate/internal/mandate"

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

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Outcome Outcome
	Reason  string
}

// Rules says for each action of one company what happens when a mandate allows it.
type Rules map[string]Outcome

// Policy holds the rules of each company, from the forms of the companies, see internal/form. A company that is
// not here allows nothing.
type Policy map[string]Rules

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
