// Package detect finds signs of an attack in the decisions that the broker already logged. It only
// reports. It never blocks, because a thief could then cause a block of an honest agent.
//
// The main question is who a denied request belongs to. Anyone who copied a mandate can send requests
// in the name of its agent. So only a request that the agent signed counts against the agent. The
// others mean that the mandate is in danger, and not that the agent did something.
package detect

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
)

// A run of denials is this many signed requests that were denied within this time. The numbers are a
// first guess. They were not measured on real agents.
const (
	runLength = 5
	runTime   = 10 * time.Minute
)

// Kind is the type of an alert.
type Kind string

const (
	// ProofUsedAgain means that a request was sent twice. Someone may have copied it on the way.
	ProofUsedAgain Kind = "proof used again"
	// NoAgentKey means that someone used a real mandate and could not sign for its agent. The
	// mandate may be stolen.
	NoAgentKey Kind = "mandate used without the agent's key"
	// ManyDenials means that the agent itself keeps asking for what it may not do.
	ManyDenials Kind = "many denials"
)

// kinds says what each reason in the log is a sign of. A reason that is not here is ignored. In
// particular, a fault of the broker or a person who did not answer is never held against an agent. The same is true for
// mandate.Changed: the company changed its form, and the agent cannot know it.
//
// "mandate expired" is not here, because the expiry is checked before the signature of the agent, so
// we do not know who sent it.
var kinds = map[string]Kind{
	"the proof was already used": ProofUsedAgain,

	proof.ErrNotSigned.Error(): NoAgentKey,
	proof.ErrOther.Error():     NoAgentKey, // a real signature, moved to a request that the agent did not make

	// All of these are decided after the signature of the agent was checked.
	"mandate revoked":                                   ManyDenials,
	"company not allowed":                               ManyDenials,
	"action not allowed":                                ManyDenials,
	"action is not in the policy":                       ManyDenials,
	"denied by the policy":                              ManyDenials,
	"this action has no details":                        ManyDenials,
	"the details are not valid JSON":                    ManyDenials,
	"the details are too long to approve":               ManyDenials,
	"the details must be a JSON object":                 ManyDenials,
	"the details are not the fields of this action":     ManyDenials,
	"the details are outside the limits of this action": ManyDenials,
	mandate.NoAmount:                                    ManyDenials,
	mandate.OverLimit:                                   ManyDenials,
	mandate.OverTotal:                                   ManyDenials,
	mandate.NoTarget:                                    ManyDenials,
	store.ErrRefused.Error():                            ManyDenials,
	store.ErrTooManyWaiting.Error():                     ManyDenials,
}

// KindOf returns what a reason in the log is a sign of, and false if it says nothing about an agent or a thief.
func KindOf(reason string) (Kind, bool) {
	kind, known := kinds[reason]
	return kind, known
}

// Alert is one sign of an attack on one company, as this company sees it.
type Alert struct {
	Kind Kind `json:"kind"`
	// Mandate stands for the mandate, see Handle. It is not the id.
	Mandate string `json:"mandate"`
	Count   int    `json:"count"` // how many requests
	// Actions are what these requests asked for, each one once. Without the agent's key it is what the thief chose.
	Actions []string  `json:"actions"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
}

// Handle returns a name for a mandate that is different at each company. With the real id, two companies
// could compare their alerts and find out that they have the same customer. The id is long and random, so
// a company cannot find it by guessing.
func Handle(company, mandateID string) string {
	sum := sha256.Sum256([]byte(company + "\n" + mandateID))
	return hex.EncodeToString(sum[:8])
}

// Alerts returns at most one alert for each mandate and kind, the newest first. The denials must be
// of this company only, from the oldest to the newest. The caller must replace the names of unknown actions,
// because the sender chose them.
func Alerts(company string, denials []store.Denial) []Alert {
	type key struct {
		mandateID string
		kind      Kind
	}
	groups := map[key][]store.Denial{}
	for _, d := range denials {
		kind, known := kinds[d.Reason]
		if !known || d.MandateID == "" { // without an id the mandate was not ours, and anyone can send that
			continue
		}
		k := key{d.MandateID, kind}
		groups[k] = append(groups[k], d)
	}

	alerts := []Alert{} // not nil, so that an empty list is [] in JSON
	for k, at := range groups {
		if k.kind == ManyDenials {
			at = inRuns(at)
		}
		if len(at) == 0 {
			continue
		}
		var actions []string
		for _, d := range at {
			actions = append(actions, d.Action)
		}
		slices.Sort(actions)
		alerts = append(alerts, Alert{
			Kind: k.kind, Mandate: Handle(company, k.mandateID), Count: len(at), Actions: slices.Compact(actions),
			First: at[0].Time, Last: at[len(at)-1].Time,
		})
	}
	slices.SortFunc(alerts, func(a, b Alert) int {
		// The other fields only keep the order the same each time.
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Mandate, b.Mandate), cmp.Compare(a.Kind, b.Kind))
	})
	return alerts
}

// inRuns returns the denials that are part of a run. They must be sorted by time.
func inRuns(at []store.Denial) []store.Denial {
	var found []store.Denial
	next := 0 // the first one that is not in found yet
	for last := runLength - 1; last < len(at); last++ {
		first := last - runLength + 1
		if at[last].Time.Sub(at[first].Time) > runTime {
			continue
		}
		found = append(found, at[max(first, next):last+1]...)
		next = last + 1
	}
	return found
}
