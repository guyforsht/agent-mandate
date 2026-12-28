// Package audit records everything that the broker and the authority decide: on the screen, and in the database.
// It has no parameter for the token, so that the token is never written.
package audit

import (
	"io"
	"log/slog"

	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
)

// maxValue limits text that comes from a request. It is too short for a whole token, in case
// an agent sends one in the wrong field.
const maxValue = 64

// Log writes each event as a line of JSON and as a row in the database. Every method returns
// an error if the row was not saved.
type Log struct {
	logger *slog.Logger
	db     *store.Store
	amount string // see About
}

// New returns a log that writes to w and to db.
func New(w io.Writer, db *store.Store) *Log {
	return &Log{logger: slog.New(slog.NewJSONHandler(w, nil)), db: db}
}

// About returns the same log, where each line has this amount. Zero means that there is no money, and then nothing is added.
func (l *Log) About(amount money.Amount) *Log {
	if amount == 0 {
		return l
	}
	return &Log{logger: l.logger.With("amount", amount.String()), db: l.db, amount: amount.String()}
}

// Decision records the answer to one request: allow, needs approval or deny. The mandate id is
// empty if the token could not be trusted.
func (l *Log) Decision(mandateID, company, action string, outcome policy.Outcome, reason string) error {
	result := outcome.String()
	mandateID, company, action = short(mandateID), short(company), short(action)
	l.logger.Info("decision", "mandate_id", mandateID, "company", company, "action", action,
		"result", result, "reason", reason)
	return l.db.AddEvent(store.Event{Name: "decision", MandateID: mandateID, Company: company,
		Action: action, Result: result, Reason: reason, Amount: l.amount})
}

// Sent records what a company answered to a payment, or to a request that a person approved.
func (l *Log) Sent(mandateID, company, action, result, reason string) error {
	l.logger.Info("sent", "mandate_id", mandateID, "company", company, "action", action,
		"result", result, "reason", reason)
	return l.db.AddEvent(store.Event{Name: "sent", MandateID: mandateID, Company: company,
		Action: action, Result: result, Reason: reason, Amount: l.amount})
}

// Approved records that a person said yes to a request. The broker makes the last checks after this, so it is
// not a decision yet.
func (l *Log) Approved(mandateID, person, company, action, reason string) error {
	l.logger.Info("approved", "mandate_id", mandateID, "person", person, "company", company, "action", action, "reason", reason)
	return l.db.AddEvent(store.Event{Name: "approved", MandateID: mandateID, Person: person, Company: company,
		Action: action, Reason: reason, Amount: l.amount})
}

// Issued records that a person gave a new mandate to an agent.
func (l *Log) Issued(mandateID, person, agent string) error {
	mandateID, agent = short(mandateID), short(agent)
	l.logger.Info("issued", "mandate_id", mandateID, "person", person, "agent", agent)
	return l.db.AddEvent(store.Event{Name: "issued", MandateID: mandateID, Person: person, Agent: agent})
}

// RevokeRequested records that a person asked to revoke a mandate. It has an effect only if
// the mandate is theirs.
func (l *Log) RevokeRequested(mandateID, person string) error {
	mandateID = short(mandateID)
	l.logger.Info("revoke requested", "mandate_id", mandateID, "person", person)
	return l.db.AddEvent(store.Event{Name: "revoke requested", MandateID: mandateID, Person: person})
}

// ReportClosed records that a person read a report about blocked requests and did nothing more. It is about an agent,
// or about one mandate.
func (l *Log) ReportClosed(mandateID, person, agent string) error {
	mandateID, agent = short(mandateID), short(agent)
	l.logger.Info("report closed", "mandate_id", mandateID, "person", person, "agent", agent)
	return l.db.AddEvent(store.Event{Name: "report closed", MandateID: mandateID, Person: person, Agent: agent})
}

// Refused records a request to issue or revoke that was not accepted. The person is empty
// if the secret was missing or wrong.
func (l *Log) Refused(operation, person, reason string) error {
	reason = short(reason)
	l.logger.Info("refused", "operation", operation, "person", person, "reason", reason)
	return l.db.AddEvent(store.Event{Name: operation + " refused", Person: person, Reason: reason})
}

func short(value string) string {
	if len(value) <= maxValue {
		return value
	}
	return value[:maxValue] + "..."
}
