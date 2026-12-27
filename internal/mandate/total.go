package mandate

import "agent-mandate/internal/money"

// OverTotal is the reason to deny a payment that is small enough, when too much was already paid.
const OverTotal = "the payments together are over the limit of the mandate"

// Spent is what was already paid with one mandate, for one action at one company.
type Spent struct {
	Alone money.Amount // the part that the person was not asked about
	All   money.Amount // together with what they approved
}

// Total decides about a payment when what was paid before is known. It comes after decide, which looks at one payment
// only, and the stricter answer wins. The caller must save the payment in the same step, before it is sent. Otherwise
// two payments at the same moment would both see the same Spent.
func (l Limit) Total(spent Spent, amount money.Amount) Decision {
	switch {
	case amount <= 0:
		return Decision{Reason: NoAmount}
	case spent.All+amount > l.MostTotal:
		return Decision{Reason: OverTotal}
	case spent.Alone+amount > l.AloneTotal:
		return Decision{Allowed: true, Ask: true, Reason: "needs approval"}
	}
	return Decision{Allowed: true, Reason: "allowed"}
}
