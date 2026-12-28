package mandate

import "agent-mandate/internal/money"

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Allowed bool
	Ask     bool // allowed, but only if the person approves this request
	Reason  string
}

// Changed is the reason to deny an action that is not what the person agreed to any more. It is not the fault of the
// agent.
const Changed = "the company changed this action after the person agreed"

// Reasons to deny a payment.
const (
	NoAmount  = "the amount is missing or not valid"
	NoLimit   = "the mandate has no limit for this amount"
	OverLimit = "the amount is over the limit of the mandate"
)

// Reasons to deny a request that sends something to someone.
const (
	NoTarget  = "the target is missing or not valid"
	NoTargets = "the mandate has no list of targets for this action"
)

// NameOf returns the word of the person for a target, and false if it is not in the list. The value must be equal letter by
// letter. A target that is written in another way is not found, and then the person is asked.
func NameOf(targets []Target, value string) (string, bool) {
	for _, t := range targets {
		if value != "" && t.Value == value {
			return t.Name, true
		}
	}
	return "", false
}

// decide checks whether the mandate allows an action at a company. meaning is what the action means now, according to
// our copy of the form, and "" if it is not there. amount is the
// money in this request, and nil if there is none or if it cannot be read. target is to whom the
// request goes, and "" in the same two cases.
// It trusts the mandate, so only Check calls it, after Verify and the revocation check.
func (m Mandate) decide(company, action, meaning string, amount *money.Amount, target string) Decision {
	if m.ID == "" || m.Person == "" || m.Agent == "" {
		return Decision{Reason: "mandate is incomplete"}
	}
	actions, known := m.Companies[company]
	if company == "" || !known {
		return Decision{Reason: "company not allowed"}
	}
	if action == "" {
		return Decision{Reason: "action not allowed"}
	}
	grant := actions[action] // empty if it is not in the mandate
	if grant.Rule != Allow && grant.Rule != Ask {
		return Decision{Reason: "action not allowed"}
	}
	if meaning == "" || grant.Meaning != meaning { // without the first part, two empty ones would be equal
		return Decision{Reason: Changed}
	}
	ask := grant.Rule == Ask
	switch {
	case grant.Limit == nil && amount == nil: // no money here
	case grant.Limit == nil:
		return Decision{Reason: NoLimit} // no limit is not "without a limit"
	case amount == nil || *amount <= 0:
		return Decision{Reason: NoAmount}
	case *amount > grant.Limit.Most:
		return Decision{Reason: OverLimit}
	case *amount > grant.Limit.Alone:
		ask = true
	}
	_, known = NameOf(grant.Targets, target)
	switch {
	case grant.Targets == nil && target == "": // nothing is sent to anyone
	case grant.Targets == nil:
		return Decision{Reason: NoTargets} // no list is not "to everyone"
	case target == "":
		return Decision{Reason: NoTarget}
	case !known:
		ask = true
	}
	if ask {
		return Decision{Allowed: true, Ask: true, Reason: "needs approval"}
	}
	return Decision{Allowed: true, Reason: "allowed"}
}
