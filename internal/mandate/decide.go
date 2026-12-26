package mandate

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Allowed bool
	Ask     bool // allowed, but only if the person approves this request
	Reason  string
}

// decide checks whether the mandate allows an action at a company.
// It trusts the mandate, so only Check calls it, after Verify and the revocation check.
func (m Mandate) decide(company, action string) Decision {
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
	switch actions[action] {
	case Allow:
		return Decision{Allowed: true, Reason: "allowed"}
	case Ask:
		return Decision{Allowed: true, Ask: true, Reason: "needs approval"}
	default: // not in the mandate, or a word that we do not know
		return Decision{Reason: "action not allowed"}
	}
}
