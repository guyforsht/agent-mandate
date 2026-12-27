package mandate

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Allowed bool
	Ask     bool // allowed, but only if the person approves this request
	Reason  string
}

// Changed is the reason to deny an action that is not what the person agreed to any more. It is not the fault of the
// agent.
const Changed = "the company changed this action after the person agreed"

// decide checks whether the mandate allows an action at a company. meaning is what the action means now, according to
// our copy of the form, and "" if it is not there.
// It trusts the mandate, so only Check calls it, after Verify and the revocation check.
func (m Mandate) decide(company, action, meaning string) Decision {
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
	if grant.Rule == Ask {
		return Decision{Allowed: true, Ask: true, Reason: "needs approval"}
	}
	return Decision{Allowed: true, Reason: "allowed"}
}
