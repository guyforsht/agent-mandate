// Package terminal is what the programs that a person runs in a terminal share: how they talk to the authority as this
// person, and how they show text that someone else wrote.
package terminal

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ErrSecret means that the authority does not know this person.
var ErrSecret = errors.New("the authority does not accept this secret")

// Client talks to the authority as one person.
type Client struct {
	Authority, Secret string
	HTTP              *http.Client
}

// NewClient reads the secret of a person. Run it only on the computer of the person, where no agent can reach it.
func NewClient(person string) (Client, error) {
	secret, err := os.ReadFile(filepath.Join("secrets", filepath.Base(person)+".secret"))
	if err != nil {
		return Client{}, err
	}
	authority := cmp.Or(os.Getenv("AUTHORITY_PEOPLE_URL"), "http://127.0.0.1:8081")
	return Client{strings.TrimRight(authority, "/"), strings.TrimSpace(string(secret)), &http.Client{Timeout: 20 * time.Second}}, nil
}

// Call sends one request, and returns the status and the body of the answer.
func (c Client) Call(method, path, content string) (int, []byte, error) {
	req, err := http.NewRequest(method, c.Authority+path, strings.NewReader(content))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Secret)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized {
		return 0, nil, ErrSecret
	}
	return resp.StatusCode, body, err
}

// Printable makes text from an agent or a company safe to show. Characters that could move the
// cursor, clear the screen or change the direction of the text are written as codes.
func Printable(text string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(text) {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "\\u%04x", r)
		}
	}
	return b.String()
}

// Quote breaks long text into short lines and marks each one. Otherwise an agent or a company could use many
// spaces to start a new line on the screen, and write there something that looks like our own words.
func Quote(text string) string {
	const mark, most = "  | ", 60
	var b strings.Builder
	used := most // so that the first letter starts a line
	for _, r := range Printable(text) {
		width := 1
		if r >= 0x1100 { // from here on many letters take two places, for example Chinese ones. For the others it only makes the line shorter
			width = 2
		}
		if used+width > most {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(mark)
			used = 0
		}
		b.WriteRune(r)
		used += width
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return b.String()
}

// Describe shows what an action does. The words of the company are marked as a quote, and the rest is ours. Anything
// but a known word about what changes is a warning.
func Describe(says, changes, youLose string) string {
	if says == "" {
		return "WARNING: the company does not say what this action does now.\n"
	}
	text := "The company says that this is what it does:\n" + Quote(says)
	if youLose != "" {
		text += "The company says that you lose:\n" + Quote(youLose)
	}
	switch changes {
	case "none":
		return text + "It changes nothing, according to the company.\n"
	case "reversible":
		return text + "It changes something, and it can be changed back, according to the company.\n"
	case "irreversible":
		return text + "WARNING: it CANNOT be undone, according to the company.\n"
	default:
		return text + "WARNING: we do not know whether it can be undone. Assume that it cannot.\n"
	}
}
