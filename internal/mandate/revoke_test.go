package mandate

import (
	"fmt"
	"sync"
	"testing"
)

func TestRevocationList(t *testing.T) {
	list := NewRevocationList()
	checkRevoked(t, list, "dana", "m-1", false)

	// Revoking twice must be safe.
	for range 2 {
		if err := list.Revoke("dana", "m-1"); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
	}

	checkRevoked(t, list, "dana", "m-1", true)
	checkRevoked(t, list, "dana", "m-2", false)
	checkRevoked(t, list, "yossi", "m-1", false)
}

func TestRevocationListRejectsMissingValues(t *testing.T) {
	list := NewRevocationList()
	for _, tt := range []struct{ person, id string }{{"dana", ""}, {"", "m-1"}, {"", ""}} {
		if err := list.Revoke(tt.person, tt.id); err == nil {
			t.Errorf("Revoke(%q, %q) returned no error", tt.person, tt.id)
		}
		if _, err := list.IsRevoked(tt.person, tt.id); err == nil {
			t.Errorf("IsRevoked(%q, %q) returned no error", tt.person, tt.id)
		}
	}
}

// Many requests at the same time, as in a real server. Run with: go test -race
func TestRevocationListConcurrentUse(t *testing.T) {
	const requests = 100
	list := NewRevocationList()

	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			id := fmt.Sprintf("m-%d", i)
			if err := list.Revoke("dana", id); err != nil {
				t.Errorf("Revoke(%q): %v", id, err)
			}
			checkRevoked(t, list, "dana", id, true)
		})
	}
	wg.Wait()
}

func checkRevoked(t *testing.T, list *RevocationList, person, id string, want bool) {
	t.Helper()
	got, err := list.IsRevoked(person, id)
	if err != nil {
		t.Errorf("IsRevoked(%q, %q): %v", person, id, err)
	}
	if got != want {
		t.Errorf("IsRevoked(%q, %q) = %v, want %v", person, id, got, want)
	}
}
