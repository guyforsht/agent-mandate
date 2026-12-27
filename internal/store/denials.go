package store

import (
	"fmt"
	"time"
)

// The search for denials must be fast, because the broker has one connection to the database and every
// decision waits for it.
const createDenialsIndex = `
CREATE INDEX IF NOT EXISTS audit_log_company_time ON audit_log (company, time)`

// Denial is one request to a company that was denied.
type Denial struct {
	Time      time.Time
	MandateID string // empty if the mandate was not ours
	Action    string // as it was asked for. The sender chose this text
	Reason    string
}

// Denials returns what was denied at this one company since a time, from the oldest to the newest.
func (s *Store) Denials(company string, since time.Time) ([]Denial, error) {
	rows, err := s.db.Query(
		`SELECT time, mandate_id, action, reason FROM audit_log
		WHERE company = ? AND time >= ? AND event = 'decision' AND result = 'deny'
		ORDER BY time, id`,
		company, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("read denials: %w", err)
	}
	defer rows.Close()
	var list []Denial
	for rows.Next() {
		var d Denial
		var at string
		if err := rows.Scan(&at, &d.MandateID, &d.Action, &d.Reason); err != nil {
			return nil, fmt.Errorf("read denials: %w", err)
		}
		if d.Time, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, fmt.Errorf("read denials: %w", err)
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read denials: %w", err)
	}
	return list, nil
}
