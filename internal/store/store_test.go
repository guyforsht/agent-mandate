package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func openNew(t *testing.T) *Store {
	t.Helper()
	return open(t, filepath.Join(t.TempDir(), "broker.db"))
}

func checkRevoked(t *testing.T, s *Store, person, id string, want bool) {
	t.Helper()
	got, err := s.IsRevoked(person, id)
	if err != nil {
		t.Errorf("IsRevoked(%q, %q): %v", person, id, err)
	}
	if got != want {
		t.Errorf("IsRevoked(%q, %q) = %v, want %v", person, id, got, want)
	}
}

func TestRevoke(t *testing.T) {
	s := openNew(t)
	checkRevoked(t, s, "dana", "m-1", false)

	// Revoking twice must be safe.
	for range 2 {
		if err := s.Revoke("dana", "m-1"); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
	}

	checkRevoked(t, s, "dana", "m-1", true)
	checkRevoked(t, s, "dana", "m-2", false)
	checkRevoked(t, s, "yossi", "m-1", false)
}

// This is the reason for the database: the broker stops, starts again, and still remembers.
func TestRevokeSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	before := open(t, path)
	if err := before.Revoke("dana", "m-1"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := before.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	after := open(t, path)
	checkRevoked(t, after, "dana", "m-1", true)
	checkRevoked(t, after, "dana", "m-2", false)
}

// Someone who recorded a request must not be able to send it again after the broker restarts.
func TestUseProof(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	s := open(t, path)
	use := func(mandate, id string, until time.Time, want bool) {
		t.Helper()
		if got, err := s.UseProof(mandate, id, until); err != nil || got != want {
			t.Errorf("UseProof(%q, %q) = %v, %v, want %v", mandate, id, got, err, want)
		}
	}
	later := time.Now().Add(time.Minute)
	use("m-1", "p-1", later, true)
	use("m-1", "p-1", later, false)
	use("m-1", "p-2", later, true)
	use("m-2", "p-1", later, true) // another mandate has its own ids

	s.Close()
	s = open(t, path)
	use("m-1", "p-1", later, false)

	// Old ids are deleted, and the others stay.
	use("m-1", "p-old", time.Now().Add(-time.Minute), true)
	use("m-1", "p-3", later, true)
	var rows int
	if err := s.db.QueryRow(`SELECT count(*) FROM used_proofs`).Scan(&rows); err != nil || rows != 4 {
		t.Errorf("%d rows, %v, want 4", rows, err)
	}
	use("m-1", "p-1", later, false)

	if _, err := s.UseProof("", "p", later); err == nil {
		t.Error("no mandate id: no error")
	}
	if _, err := s.UseProof("m-1", "", later); err == nil {
		t.Error("no proof id: no error")
	}
	s.Close()
	if _, err := s.UseProof("m-1", "p-9", later); err == nil {
		t.Error("closed database: no error")
	}
}

func TestMissingValues(t *testing.T) {
	s := openNew(t)
	for _, tt := range []struct{ person, id string }{{"dana", ""}, {"", "m-1"}, {"", ""}} {
		if err := s.Revoke(tt.person, tt.id); err == nil {
			t.Errorf("Revoke(%q, %q) returned no error", tt.person, tt.id)
		}
		if _, err := s.IsRevoked(tt.person, tt.id); err == nil {
			t.Errorf("IsRevoked(%q, %q) returned no error", tt.person, tt.id)
		}
	}
}

// A database that cannot be read must give an error, and never "not revoked".
func TestUnreadableDatabase(t *testing.T) {
	s := openNew(t)
	s.Close()
	if err := s.Revoke("dana", "m-1"); err == nil {
		t.Error("Revoke on a closed database returned no error")
	}
	if _, err := s.IsRevoked("dana", "m-1"); err == nil {
		t.Error("IsRevoked on a closed database returned no error")
	}

	damaged := filepath.Join(t.TempDir(), "damaged.db")
	if err := os.WriteFile(damaged, []byte("this is not a database, only some text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(damaged); err == nil {
		t.Error("Open accepted a damaged file")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "no-such-folder", "broker.db")); err == nil {
		t.Error("Open accepted a folder that does not exist")
	}
}

// Many requests at the same time, as in a real server. Run with: go test -race
func TestConcurrentUse(t *testing.T) {
	s := openNew(t)
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			id := fmt.Sprintf("m-%d", i)
			if err := s.Revoke("dana", id); err != nil {
				t.Errorf("Revoke(%q): %v", id, err)
			}
			checkRevoked(t, s, "dana", id, true)
		})
	}
	wg.Wait()
}
