package mandate

import (
	"errors"
	"sync"
)

var errMissing = errors.New("person or mandate id is empty")

// revocation is one revoke, together with the person who asked for it. A mandate is revoked
// only if its own person asked, so nobody can revoke a mandate of someone else.
type revocation struct {
	person, id string
}

// RevocationList remembers which mandates were revoked.
// It is kept in memory, so it is lost when the program stops.
type RevocationList struct {
	mu      sync.Mutex // the server handles requests at the same time, so protect revoked
	revoked map[revocation]bool
}

// NewRevocationList returns an empty list.
func NewRevocationList() *RevocationList {
	return &RevocationList{revoked: make(map[revocation]bool)}
}

// Revoke records that a person revoked one of their mandates. Doing it again changes nothing.
// It cannot tell whether a mandate with this id was ever issued.
func (l *RevocationList) Revoke(person, id string) error {
	if person == "" || id == "" {
		return errMissing
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.revoked[revocation{person, id}] = true
	return nil
}

// IsRevoked reports whether this person revoked this mandate.
// If it returns an error, the caller must deny the request.
func (l *RevocationList) IsRevoked(person, id string) (bool, error) {
	if person == "" || id == "" {
		return false, errMissing
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revoked[revocation{person, id}], nil
}
