package store

import (
	"errors"
	"fmt"
	"time"
)

// Result is what happened to a request that a broker reported.
type Result string

const (
	Allowed  Result = "allowed"  // sent to the company without asking the person
	Blocked  Result = "blocked"  // the agent signed it, and it was denied
	Stranger Result = "stranger" // someone used the mandate and could not sign for its agent
)

// ErrNoReport means that this person has no such report, or that something was added to it since they saw it.
var ErrNoReport = errors.New("no such report")

// Requests that are the same are one row with a count, so an agent cannot fill the table by trying again and again.
// A row gets a new id when it changes. AUTOINCREMENT never gives the same id twice, so the newest id that a person
// saw tells exactly what they saw.
//
// The table mandates remembers which mandates an agent has, so that they can be revoked together.
const createAttempts = `
CREATE TABLE IF NOT EXISTS mandates (
	id        TEXT PRIMARY KEY,
	person    TEXT NOT NULL,
	agent     TEXT NOT NULL,
	agent_key BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS attempts (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	person     TEXT NOT NULL,
	agent      TEXT NOT NULL,
	mandate_id TEXT NOT NULL,
	company    TEXT NOT NULL,
	action     TEXT NOT NULL,
	result     TEXT NOT NULL,
	count      INTEGER NOT NULL,
	first_at   INTEGER NOT NULL,
	last_at    INTEGER NOT NULL,
	UNIQUE (person, agent, mandate_id, company, action, result)
)`

const attemptColumns = `id, person, agent, mandate_id, company, action, result, count, first_at, last_at`

// Attempt is what one mandate was used for, once or more. The company and the action must be known words, because
// the person will read them.
type Attempt struct {
	ID                       int64
	Person, Agent, MandateID string
	Company, Action          string
	Result                   Result
	Count                    int
	First, Last              time.Time
}

// SaveMandate remembers that this agent has this mandate. Doing it again changes nothing.
func (s *Store) SaveMandate(id, person, agent string, agentKey []byte) error {
	if person == "" || id == "" {
		return errMissing
	}
	if _, err := s.db.Exec(`INSERT INTO mandates (id, person, agent, agent_key) VALUES (?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, id, person, agent, agentKey); err != nil {
		return fmt.Errorf("save mandate: %w", err)
	}
	return nil
}

// AddAttempt adds one request. The id, the count and the times in a are ignored.
func (s *Store) AddAttempt(a Attempt, now time.Time) error {
	if a.Person == "" || a.MandateID == "" {
		return errMissing
	}
	// REPLACE deletes the old row and adds one with a new id.
	if _, err := s.db.Exec(`WITH old AS (
			SELECT count, first_at FROM attempts WHERE person = ?1 AND agent = ?2 AND mandate_id = ?3
			AND company = ?4 AND action = ?5 AND result = ?6)
		INSERT OR REPLACE INTO attempts (person, agent, mandate_id, company, action, result, count, first_at, last_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6,
			1 + coalesce((SELECT count FROM old), 0), coalesce((SELECT first_at FROM old), ?7), ?7)`,
		a.Person, a.Agent, a.MandateID, a.Company, a.Action, a.Result, now.Unix()); err != nil {
		return fmt.Errorf("save attempt: %w", err)
	}
	return nil
}

// Attempts returns everything that this person did not answer yet, in the order that it changed. What a stranger did
// with a mandate that is revoked now is left out, because there is nothing more to do about it.
func (s *Store) Attempts(person string) ([]Attempt, error) {
	return s.attempts(`SELECT `+attemptColumns+` FROM attempts AS a
		WHERE person = ? AND NOT (result = ? AND EXISTS (
			SELECT 1 FROM revocations AS r WHERE r.person = a.person AND r.mandate_id = a.mandate_id))
		ORDER BY id`, person, Stranger)
}

// CloseAgent deletes what this agent did, up to the id that the person saw. What changed later stays, with its
// whole count, so nothing disappears before the person saw it.
func (s *Store) CloseAgent(person, agent string, seen int64) ([]Attempt, error) {
	return s.closed(`DELETE FROM attempts WHERE person = ? AND agent = ? AND result != ? AND id <= ?
		RETURNING `+attemptColumns, person, agent, Stranger, seen)
}

// CloseStranger deletes what strangers did with this mandate, up to the id that the person saw.
func (s *Store) CloseStranger(person, mandateID string, seen int64) ([]Attempt, error) {
	return s.closed(`DELETE FROM attempts WHERE person = ? AND mandate_id = ? AND result = ? AND id <= ?
		RETURNING `+attemptColumns, person, mandateID, Stranger, seen)
}

// RevokeAgent revokes every mandate that this person gave to this agent, and returns the ids that were not revoked
// before. A mandate of another agent with the same key is revoked too, because the key may be stolen.
func (s *Store) RevokeAgent(person, agent string) ([]string, error) {
	if person == "" || agent == "" {
		return nil, errMissing
	}
	// One statement, so either all of them are revoked or none.
	rows, err := s.db.Query(`INSERT INTO revocations (person, mandate_id, revoked_at)
		SELECT person, id, ? FROM mandates WHERE person = ? AND (agent = ? OR agent_key IN (
			SELECT agent_key FROM mandates WHERE person = ? AND agent = ?))
		ON CONFLICT DO NOTHING RETURNING mandate_id`,
		time.Now().UTC().Format(time.RFC3339), person, agent, person, agent)
	if err != nil {
		return nil, fmt.Errorf("save revokes: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("save revokes: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("save revokes: %w", err)
	}
	return ids, nil
}

func (s *Store) closed(query string, values ...any) ([]Attempt, error) {
	found, err := s.attempts(query, values...)
	if err == nil && len(found) == 0 {
		return nil, ErrNoReport
	}
	return found, err
}

func (s *Store) attempts(query string, values ...any) ([]Attempt, error) {
	rows, err := s.db.Query(query, values...)
	if err != nil {
		return nil, fmt.Errorf("read attempts: %w", err)
	}
	defer rows.Close()
	var found []Attempt
	for rows.Next() {
		var a Attempt
		var first, last int64
		if err := rows.Scan(&a.ID, &a.Person, &a.Agent, &a.MandateID, &a.Company, &a.Action, &a.Result, &a.Count, &first, &last); err != nil {
			return nil, fmt.Errorf("read attempts: %w", err)
		}
		a.First, a.Last = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		found = append(found, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read attempts: %w", err)
	}
	return found, nil
}
