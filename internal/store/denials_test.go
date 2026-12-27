package store

import (
	"testing"
	"time"
)

func TestDenials(t *testing.T) {
	s := openNew(t)
	for _, e := range []Event{
		{Name: "decision", MandateID: "m-1", Company: "company-a", Action: "read_claim", Result: "deny", Reason: "first"},
		{Name: "decision", MandateID: "m-1", Company: "company-a", Result: "allow", Reason: "allowed"},
		{Name: "decision", MandateID: "m-1", Company: "company-b", Result: "deny", Reason: "other company"},
		{Name: "sent", MandateID: "m-1", Company: "company-a", Result: "deny", Reason: "not a decision"},
		{Name: "decision", MandateID: "m-2", Company: "company-a", Result: "deny", Reason: "second"},
	} {
		if err := s.AddEvent(e); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Denials("company-a", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Reason != "first" || got[0].Action != "read_claim" || got[1].Reason != "second" || got[1].MandateID != "m-2" {
		t.Errorf("denials = %+v, want first and second", got)
	}
	if age := time.Since(got[0].Time); age < 0 || age > time.Minute {
		t.Errorf("time = %v, want now", got[0].Time)
	}

	if got, err := s.Denials("company-a", time.Now().Add(time.Minute)); err != nil || len(got) != 0 {
		t.Errorf("denials from the future = %v, %v", got, err)
	}
	s.Close()
	if _, err := s.Denials("company-a", time.Now()); err == nil {
		t.Error("no error from a closed database")
	}
}
