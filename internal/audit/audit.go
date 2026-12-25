// Package audit writes one line for everything the broker decides.
// It has no parameter for the token, so that the token is never written.
package audit

import (
	"io"
	"log/slog"
)

// maxValue limits text that comes from a request. It is too short for a whole token, in case
// an agent sends one in the wrong field.
const maxValue = 64

// Log writes events as lines of JSON. The time is added to each line.
type Log struct {
	logger *slog.Logger
}

// New returns a log that writes to w.
func New(w io.Writer) *Log {
	return &Log{logger: slog.New(slog.NewJSONHandler(w, nil))}
}

// Decision records the answer to one request. The mandate id is empty if the token could
// not be trusted.
func (l *Log) Decision(mandateID, company, action string, allowed bool, reason string) {
	result := "deny"
	if allowed {
		result = "allow"
	}
	l.logger.Info("decision",
		"mandate_id", short(mandateID),
		"company", short(company),
		"action", short(action),
		"result", result,
		"reason", reason,
	)
}

// Issued records that a person gave a new mandate to an agent.
func (l *Log) Issued(mandateID, person, agent string) {
	l.logger.Info("issued", "mandate_id", short(mandateID), "person", person, "agent", short(agent))
}

// RevokeRequested records that a person asked to revoke a mandate. It has an effect only if
// the mandate is theirs.
func (l *Log) RevokeRequested(mandateID, person string) {
	l.logger.Info("revoke requested", "mandate_id", short(mandateID), "person", person)
}

// Refused records a request to issue or revoke that was not accepted. The person is empty
// if the secret was missing or wrong.
func (l *Log) Refused(operation, person, reason string) {
	l.logger.Info("refused", "operation", operation, "person", person, "reason", short(reason))
}

func short(value string) string {
	if len(value) <= maxValue {
		return value
	}
	return value[:maxValue] + "..."
}
