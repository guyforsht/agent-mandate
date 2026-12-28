package store

import (
	"fmt"
	"time"

	"agent-mandate/internal/money"
)

// Each row is one payment that was sent to a company, or that is about to be sent.
const createPayments = `
CREATE TABLE IF NOT EXISTS payments (
	id         INTEGER PRIMARY KEY,
	mandate_id TEXT NOT NULL,
	company    TEXT NOT NULL,
	action     TEXT NOT NULL,
	amount     INTEGER NOT NULL, -- in small units, 4990 is 49.90
	alone      INTEGER NOT NULL, -- 1 if the person was not asked
	time       TEXT NOT NULL,
	status     TEXT NOT NULL DEFAULT 'done' -- sent, done or unknown, see Unclear
);
CREATE INDEX IF NOT EXISTS payments_of_mandate ON payments (mandate_id, company, action)`

// Payment is one payment with a mandate.
type Payment struct {
	MandateID, Company, Action string
	Amount                     money.Amount
	Alone                      bool // the person was not asked
}

// Pay adds up what was already paid with this mandate for this action at this company, and gives the sums to fits. alone
// is the part that the person was not asked about. If fits says yes, the payment is saved, and Pay returns its id. If not,
// the id is 0.
//
// The sum and the new row are in one transaction, and the store has one connection. So two payments at the same moment
// cannot both use the last of the money. If it returns an error, the caller must deny the request.
// fits must not use the store, because it would wait for the same connection forever.
func (s *Store) Pay(p Payment, fits func(alone, all money.Amount) bool) (int64, error) {
	if p.MandateID == "" || p.Company == "" || p.Action == "" || p.Amount <= 0 {
		return 0, fmt.Errorf("save payment: something is missing")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("save payment: %w", err)
	}
	defer tx.Rollback() // does nothing after Commit

	var alone, all money.Amount
	if err := tx.QueryRow(`SELECT coalesce(sum(amount * alone), 0), coalesce(sum(amount), 0) FROM payments
		WHERE mandate_id = ? AND company = ? AND action = ?`, p.MandateID, p.Company, p.Action).Scan(&alone, &all); err != nil {
		return 0, fmt.Errorf("add up payments: %w", err)
	}
	if !fits(alone, all) {
		return 0, nil
	}
	result, err := tx.Exec(`INSERT INTO payments (mandate_id, company, action, amount, alone, time, status) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.MandateID, p.Company, p.Action, int64(p.Amount), p.Alone, time.Now().UTC().Format(time.RFC3339), sent)
	if err != nil {
		return 0, fmt.Errorf("save payment: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("save payment: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("save payment: %w", err)
	}
	return id, nil
}

// Status of a payment. One that did not happen has no row.
const (
	sent    = "sent"
	done    = "done"
	unknown = "unknown"
)

// sentTime is longer than the broker waits for a company. A payment that is only "sent" after it has no answer, for example
// because the broker stopped in the middle.
const sentTime = 10 * time.Second

// Answered saves whether the company said clearly that it did a payment.
func (s *Store) Answered(id int64, clear bool) error {
	status := unknown
	if clear {
		status = done
	}
	if _, err := s.db.Exec(`UPDATE payments SET status = ? WHERE id = ?`, status, id); err != nil {
		return fmt.Errorf("save the answer to a payment: %w", err)
	}
	return nil
}

// Unclear adds up the payments like p that may have happened or not. An agent that did not get an answer may send the same
// payment again. If it returns an error, the caller must deny the request.
func (s *Store) Unclear(p Payment, now time.Time) (money.Amount, error) {
	var sum money.Amount
	if err := s.db.QueryRow(`SELECT coalesce(sum(amount), 0) FROM payments
		WHERE mandate_id = ? AND company = ? AND action = ? AND (status = ? OR status = ? AND time < ?)`,
		p.MandateID, p.Company, p.Action, unknown, sent, now.Add(-sentTime).UTC().Format(time.RFC3339)).Scan(&sum); err != nil {
		return 0, fmt.Errorf("look for unclear payments: %w", err)
	}
	return sum, nil
}

// TakeBack removes a payment that did not happen, so that it does not count.
func (s *Store) TakeBack(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM payments WHERE id = ?`, id); err != nil {
		return fmt.Errorf("take back payment: %w", err)
	}
	return nil
}
