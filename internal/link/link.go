// Package link is what the broker and the authority say to each other. The broker asks whether a mandate was
// revoked, passes on a question for the person, and tells what happened to a request. The authority sends back the signed answer.
package link

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"agent-mandate/internal/proof"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// The addresses of the authority that only the broker uses.
const (
	RevocationsPath = "/revocations"
	QuestionsPath   = "/questions"
	AttemptsPath    = "/attempts"
)

// ApprovalsPath is the address of the broker that only the authority uses.
const ApprovalsPath = "/approvals"

// MaxQuestionSize has room for the largest body that the broker accepts, which grows in JSON, and for the mandate.
const MaxQuestionSize = 4 * web.MaxBodySize

// RevocationQuery asks about one mandate.
type RevocationQuery struct {
	Person  string `json:"person"`
	Mandate string `json:"mandate"` // the id
}

// RevocationAnswer repeats the id. Revoked is a pointer, so that an answer without it is not a "no".
type RevocationAnswer struct {
	Mandate string `json:"mandate"`
	Revoked *bool  `json:"revoked"`
}

// Question is the request of the agent, exactly as it was signed. The authority checks the signatures again and
// reads the company, the action and the details from here, so the broker cannot invent a question.
type Question struct {
	Method  string `json:"method"`
	URI     string `json:"uri"`
	Body    []byte `json:"body"`
	Mandate string `json:"mandate"`
	Proof   string `json:"proof"`
	// Claim, Paid and Unclear are the only things that the broker adds. The authority accepts only known words, and an amount.
	Claim string `json:"claim"`
	Paid  string `json:"paid"` // what was paid with this mandate before. Empty if there is no money
	// Unclear is the part of Paid where the company gave no clear answer. Empty if there is none.
	Unclear string `json:"unclear"`
}

// Asked is the answer when the question waits for the person.
type Asked struct {
	Request string `json:"request"`
}

// Attempt is a request of an agent, as it was signed, and what the broker did with it. The authority checks the
// signatures again. It cannot check the result.
type Attempt struct {
	Method  string       `json:"method"`
	URI     string       `json:"uri"`
	Body    []byte       `json:"body"`
	Mandate string       `json:"mandate"`
	Proof   string       `json:"proof"`
	Result  store.Result `json:"result"`
}

// Approval carries a signed yes.
type Approval struct {
	Approval string `json:"approval"`
}

// NotAsked means that the authority decided not to ask the person. Its text is the reason.
type NotAsked struct{ Reason string }

func (e *NotAsked) Error() string { return e.Reason }

// Client is how the broker reaches the authority.
type Client struct {
	address string
	http    *http.Client
}

// NewClient returns a client for the authority at this address, for example http://authority:8082.
func NewClient(address string) (*Client, error) {
	if err := web.CheckAddress(address); err != nil {
		return nil, fmt.Errorf("address of the authority: %w", err)
	}
	return &Client{strings.TrimRight(address, "/"), web.NewClient(3 * time.Second)}, nil
}

// IsRevoked asks whether this person revoked this mandate. Only a clear answer about this mandate counts. For
// anything else it returns an error, and the caller must deny the request.
func (c *Client) IsRevoked(person, id string) (bool, error) {
	var answer RevocationAnswer
	status, reason, err := c.post(RevocationsPath, RevocationQuery{person, id}, &answer)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK || answer.Revoked == nil || answer.Mandate != id || id == "" {
		return false, fmt.Errorf("the authority gave no usable answer, status %d %s", status, reason)
	}
	return *answer.Revoked, nil
}

// Ask passes a question to the person, and returns its id. If the authority decided that the person must not be
// asked, the error is a *NotAsked.
func (c *Client) Ask(r proof.Request, signature, claim, paid, unclear string) (string, error) {
	var asked Asked
	status, reason, err := c.post(QuestionsPath, Question{r.Method, r.URI, r.Body, r.Mandate, signature, claim, paid, unclear}, &asked)
	switch {
	case err != nil:
		return "", err
	case status == http.StatusForbidden && reason != "":
		return "", &NotAsked{reason}
	case status != http.StatusAccepted || asked.Request == "":
		return "", fmt.Errorf("the authority gave no usable answer, status %d %s", status, reason)
	}
	return asked.Request, nil
}

// Report tells the authority what happened to a request.
func (c *Client) Report(a Attempt) error {
	status, reason, err := c.post(AttemptsPath, a, nil)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("the authority did not accept the report, status %d %s", status, reason)
	}
	return nil
}

// post sends a value and reads the answer. The reason is the text of an answer that is an error.
func (c *Client) post(path string, value, answer any) (status int, reason string, err error) {
	data, err := json.Marshal(value)
	if err != nil {
		return 0, "", err
	}
	resp, err := c.http.Post(c.address+path, "application/json", bytes.NewReader(data))
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, web.MaxBodySize))
	if err != nil {
		return 0, "", err
	}
	if resp.StatusCode >= 300 {
		var failed web.Error
		json.Unmarshal(body, &failed) // without a reason it stays empty
		return resp.StatusCode, failed.Error, nil
	}
	if resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, "", nil
	}
	if err := json.Unmarshal(body, answer); err != nil {
		return 0, "", errors.New("the answer of the authority is not valid JSON")
	}
	return resp.StatusCode, "", nil
}
