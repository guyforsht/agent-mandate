package main

import (
	"log"
	"sync"
	"time"

	"agent-mandate/internal/detect"
	"agent-mandate/internal/link"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
)

// strangerEvery is how often the authority hears about a mandate that is used without the key of its agent. Whoever
// copied a mandate can send many requests, and must not keep the authority busy.
const strangerEvery = time.Minute

// reportLater reports without making the agent wait: the authority may be slow, and the agent would think that its request
// failed and send it again. If the broker stops now, the report is lost.
func (b *broker) reportLater(m mandate.Mandate, signed mandate.Request, d policy.Decision) {
	b.reports.Go(func() { b.report(m, signed, d) })
}

// report tells the authority what happened to a request, so that the person can know. It runs after the decision was
// carried out, and it can change nothing: if the report fails, a denied request is still denied.
//
// A request that waits for the person is not reported, because they see the question. A fault of ours is not
// reported either: it says nothing about the agent.
func (b *broker) report(m mandate.Mandate, signed mandate.Request, d policy.Decision) {
	var result store.Result
	kind, known := detect.KindOf(d.Reason)
	switch {
	case d.Outcome == policy.Allow:
		result = store.Allowed
	case d.Outcome != policy.Deny || !known:
		return
	case kind == detect.ManyDenials: // the agent signed it
		result = store.Blocked
	default:
		company, _ := b.policy.Names(signed.Company, signed.Action) // a known name, so the list stays short
		if !b.strangers.first(m.ID+" "+company, time.Now()) {
			return
		}
		result = store.Stranger
	}
	err := b.authority.Report(link.Attempt{
		Method: signed.Method, URI: signed.URI, Body: signed.Body, Mandate: signed.Mandate, Proof: signed.Proof, Result: result,
	})
	if err != nil {
		log.Printf("report to the authority: %v", err)
	}
}

// recent remembers what was reported in the last minute.
type recent struct {
	mu    sync.Mutex
	times map[string]time.Time
}

// first tells whether this was not reported in the last minute, and remembers it.
func (r *recent) first(name string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if at, found := r.times[name]; found && now.Sub(at) < strangerEvery {
		return false
	}
	for old, at := range r.times { // this keeps the list small
		if now.Sub(at) >= strangerEvery {
			delete(r.times, old)
		}
	}
	if r.times == nil {
		r.times = map[string]time.Time{}
	}
	r.times[name] = now
	return true
}
