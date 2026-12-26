// Package store keeps what the broker must not forget in one SQLite file.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // teaches database/sql to open SQLite files
)

var errMissing = errors.New("person or mandate id is empty")

// Each row of revocations is one revoke, together with the person who asked for it. A mandate is revoked
// only if its own person asked, so nobody can revoke a mandate of someone else.
const createTables = `
CREATE TABLE IF NOT EXISTS revocations (
	person     TEXT NOT NULL,
	mandate_id TEXT NOT NULL,
	revoked_at TEXT NOT NULL,
	PRIMARY KEY (person, mandate_id)
);
CREATE TABLE IF NOT EXISTS audit_log (
	id         INTEGER PRIMARY KEY, -- 1, 2, 3: the order of events
	time       TEXT NOT NULL,
	event      TEXT NOT NULL,
	mandate_id TEXT NOT NULL,
	person     TEXT NOT NULL,
	agent      TEXT NOT NULL,
	company    TEXT NOT NULL,
	action     TEXT NOT NULL,
	result     TEXT NOT NULL,
	reason     TEXT NOT NULL
)`

// Event is one line of the audit log. Fields that do not fit the event stay empty.
type Event struct {
	Name                     string
	MandateID, Person, Agent string
	Company, Action          string
	Result, Reason           string
}

// Store is an open database.
type Store struct {
	db *sql.DB
}

// Open opens the database file, and creates it if it does not exist.
func Open(path string) (*Store, error) {
	// If another program is using the file, wait up to 5 seconds before giving up.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite allows one writer at a time, so requests take turns
	if _, err := db.Exec(createTables + ";" + createApprovals); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := addClaimColumn(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("update database: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Revoke records that a person revoked one of their mandates. When it returns without an
// error, the revoke is in the file. Doing it again changes nothing.
// It cannot tell whether a mandate with this id was ever issued.
func (s *Store) Revoke(person, id string) error {
	if person == "" || id == "" {
		return errMissing
	}
	_, err := s.db.Exec(
		`INSERT INTO revocations (person, mandate_id, revoked_at) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`,
		person, id, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save revoke: %w", err)
	}
	return nil
}

// IsRevoked reports whether this person revoked this mandate.
// If it returns an error, the caller must deny the request.
func (s *Store) IsRevoked(person, id string) (bool, error) {
	if person == "" || id == "" {
		return false, errMissing
	}
	var revoked bool
	err := s.db.QueryRow(
		`SELECT EXISTS (SELECT 1 FROM revocations WHERE person = ? AND mandate_id = ?)`,
		person, id).Scan(&revoked)
	if err != nil {
		return false, fmt.Errorf("check revoke: %w", err)
	}
	return revoked, nil
}

// AddEvent adds a line to the audit log. When it returns without an error, the line is in the file.
func (s *Store) AddEvent(e Event) error {
	_, err := s.db.Exec(
		`INSERT INTO audit_log (time, event, mandate_id, person, agent, company, action, result, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UTC().Format(time.RFC3339), e.Name, e.MandateID, e.Person, e.Agent, e.Company, e.Action, e.Result, e.Reason)
	if err != nil {
		return fmt.Errorf("save audit event: %w", err)
	}
	return nil
}
