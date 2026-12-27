package store

import (
	"path/filepath"
	"sync"
	"testing"

	"agent-mandate/internal/money"
)

var bill = Payment{MandateID: "m-1", Company: "company-c", Action: "pay_bill", Amount: 100, Alone: true}

// sums returns what was paid like p, and saves nothing.
func sums(t *testing.T, s *Store, p Payment) (alone, all money.Amount) {
	t.Helper()
	id, err := s.Pay(p, func(a, b money.Amount) bool { alone, all = a, b; return false })
	if err != nil || id != 0 {
		t.Fatalf("got id %d, %v", id, err)
	}
	return alone, all
}

func pay(t *testing.T, s *Store, p Payment) int64 {
	t.Helper()
	id, err := s.Pay(p, func(_, _ money.Amount) bool { return true })
	if err != nil || id == 0 {
		t.Fatalf("got id %d, %v", id, err)
	}
	return id
}

func TestPay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pay(t, s, bill)
	second := pay(t, s, bill)
	approved := bill
	approved.Alone, approved.Amount = false, 5000
	pay(t, s, approved)
	for _, change := range []func(*Payment){ // these have sums of their own
		func(p *Payment) { p.MandateID = "m-2" },
		func(p *Payment) { p.Company = "company-d" },
		func(p *Payment) { p.Action = "pay_other" },
	} {
		other := bill
		change(&other)
		if alone, all := sums(t, s, other); alone != 0 || all != 0 {
			t.Errorf("%+v starts with %s and %s", other, alone, all)
		}
		pay(t, s, other)
	}
	s.Close()

	if s, err = Open(path); err != nil { // the sums survive a restart
		t.Fatal(err)
	}
	defer s.Close()
	if alone, all := sums(t, s, bill); alone != 200 || all != 5200 {
		t.Errorf("got %s and %s", alone, all)
	}
	if err := s.TakeBack(second); err != nil {
		t.Fatal(err)
	}
	if alone, all := sums(t, s, bill); alone != 100 || all != 5100 {
		t.Errorf("after one was taken back: %s and %s", alone, all)
	}
}

// Many payments at the same moment, and there is money for three.
func TestPayTogether(t *testing.T) {
	s := openTestStore(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := s.Pay(bill, func(_, all money.Amount) bool { return all+bill.Amount <= 300 }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, all := sums(t, s, bill); all != 300 {
		t.Errorf("paid %s, want 3.00", all)
	}
}

func TestPayFails(t *testing.T) {
	s := openTestStore(t)
	never := func(_, _ money.Amount) bool { t.Error("fits was asked"); return true }
	for _, change := range []func(*Payment){
		func(p *Payment) { p.MandateID = "" }, func(p *Payment) { p.Company = "" }, func(p *Payment) { p.Action = "" },
		func(p *Payment) { p.Amount = 0 }, func(p *Payment) { p.Amount = -100 },
	} {
		p := bill
		change(&p)
		if id, err := s.Pay(p, never); err == nil || id != 0 {
			t.Errorf("%+v was saved", p)
		}
	}
	s.Close()
	if id, err := s.Pay(bill, never); err == nil || id != 0 {
		t.Error("saved in a closed database")
	}
}
