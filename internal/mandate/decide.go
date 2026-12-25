package mandate

import "slices"

// Decision is the answer to one request. An empty Decision means "no".
type Decision struct {
	Allowed bool
	Reason  string
}

// decide checks whether the mandate allows an action at a company.
// It trusts the mandate, so only Check calls it, after Verify and the revocation check.
func (m Mandate) decide(company, action string) Decision {
	if m.ID == "" || m.Person == "" || m.Agent == "" {
		return Decision{Reason: "mandate is incomplete"}
	}
	if company == "" || !slices.Contains(m.Companies, company) {
		return Decision{Reason: "company not allowed"}
	}
	if action == "" || !slices.Contains(m.Actions, action) {
		return Decision{Reason: "action not allowed"}
	}
	return Decision{Allowed: true, Reason: "allowed"}
}
