package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"agent-mandate/internal/mandate"
)

var now = time.Unix(1_800_000_000, 0).UTC()

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "broker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func request(details string) Approval {
	return Approval{MandateID: "m-1", Person: "dana", Agent: "agent-1", Company: "company-a",
		Action: "update_address", Details: details, Paid: "80.00", Total: 40000, ExpiresAt: now.Add(time.Hour)}
}

func mustAsk(t *testing.T, s *Store, a Approval) string {
	t.Helper()
	id, err := s.AskApproval(a, now)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestApprovalIsAnsweredOnce(t *testing.T) {
	s := openTestStore(t)
	id := mustAsk(t, s, request("one"))

	list, err := s.Waiting("dana", now)
	want := request("one")
	want.ID, want.Targets = id, []mandate.Target{}
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want) {
		t.Fatalf("Waiting = %+v, %v, want %+v", list, err, want)
	}

	// Many answers at the same time: exactly one gets through.
	var wg sync.WaitGroup
	results := make(chan error, 20)
	for range cap(results) {
		wg.Go(func() {
			_, err := s.Answer("dana", id, true, now)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, ErrNotWaiting) {
			t.Error(err)
		}
	}
	if accepted != 1 {
		t.Errorf("%d answers were accepted, want 1", accepted)
	}
	if list, _ := s.Waiting("dana", now); len(list) != 0 {
		t.Errorf("still waiting: %v", list)
	}
}

func TestAnswerThatDoesNotCount(t *testing.T) {
	s := openTestStore(t)
	id := mustAsk(t, s, request("one"))
	for name, answer := range map[string]func() (Approval, error){
		"someone else": func() (Approval, error) { return s.Answer("yossi", id, true, now) },
		"unknown id":   func() (Approval, error) { return s.Answer("dana", "other", true, now) },
		"too late":     func() (Approval, error) { return s.Answer("dana", id, true, now.Add(time.Hour)) },
	} {
		if _, err := answer(); !errors.Is(err, ErrNotWaiting) {
			t.Errorf("%s: error = %v, want ErrNotWaiting", name, err)
		}
	}
	if list, _ := s.Waiting("yossi", now); len(list) != 0 {
		t.Error("yossi sees a request of dana")
	}
	if _, err := s.Answer("dana", id, true, now); err != nil {
		t.Errorf("the right answer afterwards: %v", err)
	}
}

func TestSameRequestAgain(t *testing.T) {
	s := openTestStore(t)
	id := mustAsk(t, s, request("one"))
	if again := mustAsk(t, s, request("one")); again != id {
		t.Error("the same request made a second question")
	}
	if other := mustAsk(t, s, request("two")); other == id {
		t.Error("a request with other details got the same id")
	}

	if _, err := s.Answer("dana", id, false, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AskApproval(request("one"), now); !errors.Is(err, ErrRefused) {
		t.Errorf("after a no: error = %v, want ErrRefused", err)
	}
	later := request("one")
	later.ExpiresAt = now.Add(3 * time.Hour)
	if _, err := s.AskApproval(later, now.Add(2*time.Hour)); err != nil {
		t.Errorf("two hours after a no: %v", err)
	}
}

func TestTooManyWaiting(t *testing.T) {
	s := openTestStore(t)
	for i := range MaxWaiting {
		mustAsk(t, s, request(fmt.Sprint(i)))
	}
	if _, err := s.AskApproval(request("one more"), now); !errors.Is(err, ErrTooManyWaiting) {
		t.Errorf("error = %v, want ErrTooManyWaiting", err)
	}
	other := request("one more")
	other.MandateID = "m-2"
	mustAsk(t, s, other) // another mandate has its own limit
}

func TestWaitingWithoutRevoked(t *testing.T) {
	s := openTestStore(t)
	mustAsk(t, s, request("one"))
	if err := s.Revoke("dana", "m-1"); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Waiting("dana", now); err != nil || len(list) != 0 {
		t.Errorf("Waiting = %v, %v, want none", list, err)
	}
}

func TestExpireWaiting(t *testing.T) {
	s := openTestStore(t)
	id := mustAsk(t, s, request("one"))
	if list, err := s.ExpireWaiting(now); err != nil || len(list) != 0 {
		t.Errorf("too early: %v, %v", list, err)
	}
	if list, err := s.ExpireWaiting(now.Add(time.Hour)); err != nil || len(list) != 1 || list[0].ID != id {
		t.Errorf("after an hour: %v, %v", list, err)
	}
	if list, err := s.ExpireWaiting(now.Add(time.Hour)); err != nil || len(list) != 0 {
		t.Errorf("expired twice: %v, %v", list, err)
	}
}

// A database from before approvals had a claim, a meaning and a total still opens, and says that nothing was checked.
func TestOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE approvals (id TEXT PRIMARY KEY, mandate_id TEXT NOT NULL, person TEXT NOT NULL,
		agent TEXT NOT NULL, company TEXT NOT NULL, action TEXT NOT NULL, details TEXT NOT NULL, status TEXT NOT NULL,
		expires_at INTEGER NOT NULL);
		INSERT INTO approvals VALUES ('old', 'm-1', 'dana', 'agent-1', 'company-a', 'cancel_policy', '', 'waiting', 1800003600)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	for range 2 { // the second time there is nothing to update
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.Waiting("dana", now)
		if err != nil || len(list) != 1 || list[0].Claim != "not checked" || list[0].Meaning != "" || list[0].Paid != "" || list[0].Total != 0 {
			t.Errorf("Waiting = %+v, %v", list, err)
		}
		s.Close()
	}
}

// An agent that changes a few letters after each no gets only MaxWaiting questions in an hour.
func TestRefusedRequestsCount(t *testing.T) {
	s := openTestStore(t)
	for i := range MaxWaiting {
		id := mustAsk(t, s, request(fmt.Sprint(i)))
		if _, err := s.Answer("dana", id, false, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AskApproval(request("one more"), now); !errors.Is(err, ErrTooManyWaiting) {
		t.Errorf("error = %v, want ErrTooManyWaiting", err)
	}
	later := request("one more")
	later.ExpiresAt = now.Add(3 * time.Hour)
	if _, err := s.AskApproval(later, now.Add(2*time.Hour)); err != nil {
		t.Errorf("two hours later: %v", err)
	}
}
