package detect

import (
	"slices"
	"testing"
	"time"

	"agent-mandate/internal/store"
)

var start = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

// denials makes one denial of mandate m-1 for each minute.
func denials(reason string, minutes ...int) []store.Denial {
	var list []store.Denial
	for _, m := range minutes {
		list = append(list, store.Denial{Time: start.Add(time.Duration(m) * time.Minute), MandateID: "m-1", Reason: reason})
	}
	return list
}

func TestAlerts(t *testing.T) {
	const signed, unsigned = "action not allowed", "the request is not signed by the agent's key"
	tests := []struct {
		name    string
		denials []store.Denial
		want    []Kind
		count   int // of the first alert
	}{
		{"nothing", nil, nil, 0},
		{"one proof again", denials("the proof was already used", 0), []Kind{ProofUsedAgain}, 1},
		{"one request without the key", denials(unsigned, 0), []Kind{NoAgentKey}, 1},
		{"a proof moved to another request", denials("the proof belongs to another request", 0), []Kind{NoAgentKey}, 1},
		{"four denials", denials(signed, 0, 1, 2, 3), nil, 0},
		{"five denials", denials(signed, 0, 1, 2, 3, 4), []Kind{ManyDenials}, 5},
		{"five in exactly ten minutes", denials(signed, 0, 1, 2, 3, 10), []Kind{ManyDenials}, 5},
		{"five in eleven minutes", denials(signed, 0, 1, 2, 3, 11), nil, 0},
		{"six, one of them long before", denials(signed, 0, 60, 61, 62, 63, 64), []Kind{ManyDenials}, 5},
		{"a longer run is counted once", denials(signed, 0, 1, 2, 3, 4, 5, 6), []Kind{ManyDenials}, 7},
		{"two runs", denials(signed, 0, 1, 2, 3, 4, 30, 60, 61, 62, 63, 64), []Kind{ManyDenials}, 10},
		// A known gap: whoever knows the numbers can stay under them.
		{"a slow attacker is not found", denials(signed, 0, 3, 6, 9, 12, 15, 18, 21, 24), nil, 0},
		{"a thief does not count against the agent", append(denials(signed, 0, 1, 2, 3), denials(unsigned, 4, 5, 6)...), []Kind{NoAgentKey}, 3},
		{"our own fault", denials("cannot check revocation", 0, 1, 2, 3, 4), nil, 0},
		{"nobody knows who sent it", denials("mandate expired", 0, 1, 2, 3, 4), nil, 0},
		{"a mandate that is not ours", []store.Denial{{Time: start, Reason: unsigned}}, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Alerts("company-a", tt.denials)
			var kinds []Kind
			for _, a := range got {
				kinds = append(kinds, a.Kind)
			}
			if !slices.Equal(kinds, tt.want) {
				t.Fatalf("alerts = %v, want %v", got, tt.want)
			}
			if len(got) > 0 && got[0].Count != tt.count {
				t.Errorf("count = %d, want %d", got[0].Count, tt.count)
			}
		})
	}
}

// Only the actions of the requests that are counted.
func TestAlertActions(t *testing.T) {
	list := denials("action not allowed", 0, 60, 61, 62, 63, 64)
	for i, action := range []string{"long before", "b", "a", "b", "b", "a"} {
		list[i].Action = action
	}
	if got := Alerts("company-a", list); len(got) != 1 || !slices.Equal(got[0].Actions, []string{"a", "b"}) {
		t.Errorf("alerts = %+v, want a and b", got)
	}
}

// Denials of two agents must not add up to one run.
func TestAlertsForEachMandate(t *testing.T) {
	list := denials("action not allowed", 0, 1, 2, 3, 4)
	list[4].MandateID = "m-2"
	if got := Alerts("company-a", list); len(got) != 0 {
		t.Errorf("alerts = %v, want none", got)
	}
}

func TestAlertTimesAndOrder(t *testing.T) {
	list := append(denials("the proof was already used", 0, 5), denials("the request is not signed by the agent's key", 7)...)
	got := Alerts("company-a", list)
	if len(got) != 2 || got[0].Kind != NoAgentKey || got[1].Kind != ProofUsedAgain {
		t.Fatalf("alerts = %v, want the newest first", got)
	}
	if !got[1].First.Equal(start) || !got[1].Last.Equal(start.Add(5*time.Minute)) {
		t.Errorf("from %v to %v, want 5 minutes from %v", got[1].First, got[1].Last, start)
	}
}

func TestHandle(t *testing.T) {
	a, b := Handle("company-a", "m-1"), Handle("company-b", "m-1")
	if a == b {
		t.Error("two companies can see that it is the same mandate")
	}
	if a != Handle("company-a", "m-1") || a == Handle("company-a", "m-2") {
		t.Error("one company cannot tell its mandates apart")
	}
}
