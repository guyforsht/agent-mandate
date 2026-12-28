package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
)

// MaxWaiting is how many requests of one mandate can wait at the same time, so that an agent
// cannot bury the person in questions. A request that was refused counts for an hour from when it
// was asked. Otherwise an agent could ask again and again with a small change.
const MaxWaiting = 5

var (
	// ErrTooManyWaiting means that the mandate already has MaxWaiting requests that wait or were refused.
	ErrTooManyWaiting = errors.New("too many requests are waiting for approval or were refused")
	// ErrRefused means that the person said no to exactly this request a short time ago.
	ErrRefused = errors.New("the person refused this request")
	// ErrNotWaiting means that this person has no such request that waits for an answer.
	ErrNotWaiting = errors.New("no such request is waiting")
)

// Status of an approval. It starts as waiting and leaves it only once.
const (
	waiting  = "waiting"
	approved = "approved"
	refused  = "refused"
	expired  = "expired"
)

// Times are in seconds since 1970, so that SQLite can compare them.
const createApprovals = `
CREATE TABLE IF NOT EXISTS approvals (
	id         TEXT PRIMARY KEY,
	mandate_id TEXT NOT NULL,
	person     TEXT NOT NULL,
	agent      TEXT NOT NULL,
	company    TEXT NOT NULL,
	action     TEXT NOT NULL,
	details    TEXT NOT NULL,
	status     TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	claim      TEXT NOT NULL DEFAULT 'not checked',
	meaning    TEXT NOT NULL DEFAULT '',
	paid       TEXT NOT NULL DEFAULT '',
	total      INTEGER NOT NULL DEFAULT 0,
	targets    TEXT NOT NULL DEFAULT '[]', -- JSON
	unclear    TEXT NOT NULL DEFAULT ''
)`

const approvalColumns = `id, mandate_id, person, agent, company, action, details, claim, meaning, paid, total, targets, unclear, expires_at`

// addNewColumns updates a database that was made before these columns. A request with no
// meaning can no longer be approved, and neither can a payment with no total.
func addNewColumns(db *sql.DB) error {
	for _, column := range []struct{ table, name, start string }{
		{"approvals", "claim", "TEXT NOT NULL DEFAULT 'not checked'"}, {"approvals", "meaning", "TEXT NOT NULL DEFAULT ''"},
		{"approvals", "paid", "TEXT NOT NULL DEFAULT ''"}, {"approvals", "total", "INTEGER NOT NULL DEFAULT 0"},
		{"approvals", "targets", "TEXT NOT NULL DEFAULT '[]'"}, {"approvals", "unclear", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "status", "TEXT NOT NULL DEFAULT 'done'"}, {"audit_log", "amount", "TEXT NOT NULL DEFAULT ''"},
	} {
		var exists bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = ?)`, column.table, column.name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE ` + column.table + ` ADD COLUMN ` + column.name + ` ` + column.start); err != nil {
			return err
		}
	}
	return nil
}

// Approval is one request that waits for the person. Details is exactly what will be sent to
// the company if the person approves. Claim is the status of the person's claim when they were asked, and
// Meaning is what the action meant then, see form.Forms.
type Approval struct {
	ID, MandateID, Person, Agent    string
	Company, Action, Details, Claim string
	Meaning                         string
	Paid                            string           // what was paid before, according to the broker. Empty if there is no money
	Unclear                         string           // the part of it with no clear answer from the company. Empty if there is none
	Total                           money.Amount     // the most that the mandate allows for all the payments together
	Targets                         []mandate.Target // the ones that the person knows, from the mandate
	ExpiresAt                       time.Time
}

// FindApproval returns the id of the same request if it already waits, or "" if this would be a new
// one. It returns ErrRefused or ErrTooManyWaiting if the person must not be asked.
func (s *Store) FindApproval(a Approval, now time.Time) (string, error) {
	return findApproval(s.db, a, now)
}

// findApproval works both inside a transaction and without one.
func findApproval(db interface {
	QueryRow(query string, values ...any) *sql.Row
}, a Approval, now time.Time) (string, error) {
	var id, status string
	err := db.QueryRow(
		`SELECT id, status FROM approvals
		WHERE mandate_id = ? AND person = ? AND company = ? AND action = ? AND details = ?
		AND status IN (?, ?) AND expires_at > ?`,
		a.MandateID, a.Person, a.Company, a.Action, a.Details, waiting, refused, now.Unix()).Scan(&id, &status)
	switch {
	case err == nil && status == refused:
		return "", ErrRefused
	case err == nil:
		return id, nil
	case !errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("find approval: %w", err)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM approvals WHERE mandate_id = ? AND status IN (?, ?) AND expires_at > ?`,
		a.MandateID, waiting, refused, now.Unix()).Scan(&count); err != nil {
		return "", fmt.Errorf("count approvals: %w", err)
	}
	if count >= MaxWaiting {
		return "", ErrTooManyWaiting
	}
	return "", nil
}

// AskApproval saves a request that waits for the person, and returns its id. If the same
// request already waits, it returns the id of that one, with what was paid until now. The id in a is ignored.
func (s *Store) AskApproval(a Approval, now time.Time) (string, error) {
	if a.Person == "" || a.MandateID == "" {
		return "", errMissing
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("save approval: %w", err)
	}
	defer tx.Rollback() // does nothing after Commit

	id, err := findApproval(tx, a, now)
	if err != nil {
		return "", err
	}
	if id != "" {
		// The agent may have paid since the first time, and the person must not decide by the old amount.
		if _, err := tx.Exec(`UPDATE approvals SET paid = ?, unclear = ? WHERE id = ?`, a.Paid, a.Unclear, id); err != nil {
			return "", fmt.Errorf("update approval: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return "", fmt.Errorf("update approval: %w", err)
		}
		return id, nil
	}

	targets, err := json.Marshal(append([]mandate.Target{}, a.Targets...)) // never null
	if err != nil {
		return "", fmt.Errorf("save approval: %w", err)
	}
	id = rand.Text()
	if _, err := tx.Exec(`INSERT INTO approvals (`+approvalColumns+`, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, a.MandateID, a.Person, a.Agent, a.Company, a.Action, a.Details, a.Claim, a.Meaning, a.Paid, int64(a.Total), string(targets), a.Unclear, a.ExpiresAt.Unix(), waiting); err != nil {
		return "", fmt.Errorf("save approval: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("save approval: %w", err)
	}
	return id, nil
}

// Waiting returns the requests that wait for this person, oldest first. Requests of a revoked
// mandate are left out, because they can no longer be approved.
func (s *Store) Waiting(person string, now time.Time) ([]Approval, error) {
	return s.approvals(`SELECT `+approvalColumns+` FROM approvals AS a
		WHERE person = ? AND status = ? AND expires_at > ? AND NOT EXISTS (
			SELECT 1 FROM revocations AS r WHERE r.person = a.person AND r.mandate_id = a.mandate_id)
		ORDER BY rowid`, person, waiting, now.Unix())
}

// Answer records the person's yes or no and returns the request. Only one answer can succeed,
// also when two arrive together: the others get ErrNotWaiting. So does an answer that comes
// too late, or from someone else.
func (s *Store) Answer(person, id string, yes bool, now time.Time) (Approval, error) {
	status := refused
	if yes {
		status = approved
	}
	found, err := s.approvals(`UPDATE approvals SET status = ?
		WHERE id = ? AND person = ? AND status = ? AND expires_at > ? RETURNING `+approvalColumns,
		status, id, person, waiting, now.Unix())
	if err != nil {
		return Approval{}, err
	}
	if len(found) == 0 {
		return Approval{}, ErrNotWaiting
	}
	return found[0], nil
}

// ExpireWaiting closes the requests that nobody answered in time, and returns them. An answer
// that is late is refused even if this did not run yet.
func (s *Store) ExpireWaiting(now time.Time) ([]Approval, error) {
	return s.approvals(`UPDATE approvals SET status = ? WHERE status = ? AND expires_at <= ? RETURNING `+approvalColumns,
		expired, waiting, now.Unix())
}

func (s *Store) approvals(query string, values ...any) ([]Approval, error) {
	rows, err := s.db.Query(query, values...)
	if err != nil {
		return nil, fmt.Errorf("read approvals: %w", err)
	}
	defer rows.Close()
	var found []Approval
	for rows.Next() {
		var a Approval
		var expires int64
		var targets string
		if err := rows.Scan(&a.ID, &a.MandateID, &a.Person, &a.Agent, &a.Company, &a.Action, &a.Details, &a.Claim, &a.Meaning, &a.Paid, &a.Total, &targets, &a.Unclear, &expires); err != nil {
			return nil, fmt.Errorf("read approvals: %w", err)
		}
		if err := json.Unmarshal([]byte(targets), &a.Targets); err != nil {
			return nil, fmt.Errorf("read approvals: %w", err)
		}
		a.ExpiresAt = time.Unix(expires, 0).UTC()
		found = append(found, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read approvals: %w", err)
	}
	return found, nil
}
