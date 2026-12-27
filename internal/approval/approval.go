// Package approval is the signed "yes" of a person to one request. The authority signs it, and the broker
// checks it with the public key, so the broker cannot invent a yes.
package approval

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/money"
)

const (
	// MaxAge is how long the broker accepts an approval. It is sent at once, so this is enough.
	MaxAge = time.Minute

	tokenType = "approval.3" // so that a mandate, signed with the same key, is never an approval
)

// What the person is told about a claim when there is no known status to show.
const (
	ClaimUnknown    = "unknown"     // the company answered something that we do not know
	ClaimNotChecked = "not checked" // there was no usable answer
	ClaimNone       = "no claims"   // the form of the company says that it has no claims at all
)

// ClaimStatuses are the only words from a company that reach the person.
var ClaimStatuses = []string{"in review", "approved", "rejected"}

// CleanClaim returns the claim if it is one of our words, and ClaimUnknown for any other text. ClaimNone is also
// not accepted from a broker: it could hide an open claim, so only our own copy of the form can say it. The
// broker belongs to the company's side, so the authority does not show its text to the person as it is.
func CleanClaim(claim string) string {
	if claim == ClaimNotChecked || slices.Contains(ClaimStatuses, claim) {
		return claim
	}
	return ClaimUnknown
}

// Approval is one request, exactly as the person saw it.
type Approval struct {
	ID        string // the id of the question, so there is at most one approval for each
	MandateID string
	Person    string
	Company   string
	Action    string
	Details   string
	Claim     string // the status of the claim that the person saw
	Meaning   string // what the action meant when the person was asked, see form.Forms
	// Total is the most that the mandate allows for all the payments together. The broker does not have the mandate when the
	// yes arrives. It is zero if there is no money, and then a payment is denied.
	Total     money.Amount
	ExpiresAt time.Time
}

type claims struct {
	MandateID string       `json:"mandate"`
	Company   string       `json:"company"`
	Action    string       `json:"action"`
	Details   string       `json:"details"`
	Claim     string       `json:"claim"`
	Meaning   string       `json:"meaning"`
	Total     money.Amount `json:"total,omitempty"`
	jwt.RegisteredClaims
}

// Sign turns an approval into a signed text.
func Sign(a Approval, key ed25519.PrivateKey) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("sign approval: invalid private key size")
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		MandateID: a.MandateID, Company: a.Company, Action: a.Action, Details: a.Details, Claim: a.Claim, Meaning: a.Meaning, Total: a.Total,
		RegisteredClaims: jwt.RegisteredClaims{ID: a.ID, Subject: a.Person, ExpiresAt: jwt.NewNumericDate(a.ExpiresAt)},
	})
	token.Header["typ"] = tokenType
	signed, err := token.SignedString(key)
	if err != nil {
		return "", fmt.Errorf("sign approval: %w", err)
	}
	return signed, nil
}

// Verify checks the signature, the type and the time. It cannot know whether the approval was used
// before: the caller must save the id until ExpiresAt, and refuse the same id until then.
func Verify(token string, key ed25519.PublicKey) (Approval, error) {
	useOurKey := func(t *jwt.Token) (any, error) {
		if t.Header["typ"] != tokenType {
			return nil, errors.New("not an approval")
		}
		return key, nil
	}
	var c claims
	if _, err := jwt.ParseWithClaims(token, &c, useOurKey,
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithStrictDecoding(),
	); err != nil {
		return Approval{}, fmt.Errorf("verify approval: %w", err)
	}
	if c.ID == "" || c.MandateID == "" || c.Subject == "" || c.Company == "" || c.Action == "" || c.Claim == "" || c.Meaning == "" {
		return Approval{}, errors.New("verify approval: something is missing")
	}
	return Approval{ID: c.ID, MandateID: c.MandateID, Person: c.Subject, Company: c.Company, Action: c.Action,
		Details: c.Details, Claim: c.Claim, Meaning: c.Meaning, Total: c.Total, ExpiresAt: c.ExpiresAt.Time}, nil
}
