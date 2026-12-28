package main

import (
	"log"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// counted is what count found out about a payment.
type counted struct {
	id     int64        // 0 if nothing was saved
	before money.Amount // what was paid with this mandate before
	// The part of it where the company gave no clear answer. The agent may be trying the same payment again.
	unclear money.Amount
}

// count checks a payment against the total of the mandate. If the payment may be sent now, it is also saved, in the same
// step. d is the decision until here. The result can only be stricter. For a request without money nothing changes.
//
// The payment is saved before it is sent. So a fault in the middle leaves less money for the agent, and never more.
func (b *broker) count(p store.Payment, limit mandate.Limit, d policy.Decision) (policy.Decision, counted) {
	var c counted
	if d.Outcome == policy.Deny || p.Amount == 0 {
		return d, c
	}
	unclear, err := b.db.Unclear(p, time.Now())
	if err != nil {
		log.Printf("count payment: %v", err)
		return policy.Decision{Reason: "cannot count the payments"}, counted{}
	}
	c.unclear = unclear
	id, err := b.db.Pay(p, func(alone, all money.Amount) bool {
		c.before = all
		total := limit.Total(mandate.Spent{Alone: alone, All: all}, p.Amount)
		if !total.Allowed {
			d = policy.Decision{Reason: total.Reason}
		} else if (total.Ask || unclear > 0) && p.Alone {
			d = policy.Decision{Outcome: policy.NeedsApproval, Reason: "needs approval"}
		}
		return d.Outcome == policy.Allow
	})
	if err != nil {
		log.Printf("count payment: %v", err)
		return policy.Decision{Reason: "cannot count the payments"}, counted{}
	}
	c.id = id
	return d, c
}

// settle takes a payment back if the company clearly refused it. With any other answer, or none, the money may be gone, so
// the payment stays counted, and the
// person is asked before the next one.
func (b *broker) settle(payment int64, status int) {
	if payment == 0 {
		return
	}
	var err error
	if result := web.Result(status); result == web.Failed {
		err = b.db.TakeBack(payment)
	} else {
		err = b.db.Answered(payment, result == web.Done)
	}
	if err != nil {
		log.Printf("%v", err) // it stays counted, and soon it is unclear, see store.Unclear
	}
}
