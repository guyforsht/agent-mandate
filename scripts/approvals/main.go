// Command approvals shows a person the requests that wait for their approval, and sends their
// answers to the authority. Leave it open in a terminal, in the project folder:
//
//	go run ./scripts/approvals dana
//
// It uses the person's secret, so it must never run where an agent can reach it.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

const pollEvery = 2 * time.Second

// request is one request that waits, as GET /approvals returns it.
type request struct {
	ID        string    `json:"id"`
	Agent     string    `json:"agent"`
	Company   string    `json:"company"`
	Action    string    `json:"action"`
	Details   string    `json:"details"`
	Claim     string    `json:"claim"`
	ExpiresAt time.Time `json:"expires_at"`
}

var errSecret = errors.New("the authority does not accept this secret")

// client talks to the authority as one person.
type client struct {
	authority, secret string
	http              *http.Client
}

func (c *client) call(method, path string) (int, []byte, error) {
	req, err := http.NewRequest(method, c.authority+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized {
		return 0, nil, errSecret
	}
	return resp.StatusCode, body, err
}

func (c *client) waiting() ([]request, error) {
	status, body, err := c.call(http.MethodGet, "/approvals")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the authority answered %d", status)
	}
	var list []request
	return list, json.Unmarshal(body, &list)
}

// answer sends a yes or a no, and returns a line that tells the person what happened.
func (c *client) answer(r request, yes bool) string {
	operation := "refuse"
	if yes {
		operation = "approve"
	}
	status, body, err := c.call(http.MethodPost, "/approvals/"+url.PathEscape(r.ID)+"/"+operation)
	switch {
	case err != nil:
		// Not "failed": the authority may have received the answer.
		return "No answer from the authority, so it is not known what happened: " + err.Error()
	case status != http.StatusOK:
		return fmt.Sprintf("NOT DONE (%d): %s", status, printable(string(body)))
	case yes:
		return "Done. The company answered: " + printable(string(body))
	default:
		return "Refused. Nothing was sent to the company."
	}
}

// printable makes text from an agent or a company safe to show. Characters that could move the
// cursor, clear the screen or change the direction of the text are written as codes.
func printable(text string) string {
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

// session is what the person sees now.
type session struct {
	client  *client
	out     io.Writer
	notify  func(text string)
	lines   <-chan string   // what the person types
	seen    map[string]bool // requests that already got a notification
	current *request        // the question on the screen, if any
	down    bool
}

// refresh asks the authority what is waiting, notifies about new requests, and shows the oldest
// one if there is no question on the screen.
func (s *session) refresh() error {
	list, err := s.client.waiting()
	if errors.Is(err, errSecret) {
		return err // asking again would only fill the log of the authority
	}
	if err != nil {
		if !s.down {
			fmt.Fprintln(s.out, "\nCannot read the requests, trying again:", err)
		}
		s.down = true
		return nil
	}
	s.down = false

	stillWaiting := false
	for _, r := range list {
		if !s.seen[r.ID] {
			s.seen[r.ID] = true
			s.notify(printable(fmt.Sprintf("%s wants %s at %s", r.Agent, r.Action, r.Company)))
		}
		stillWaiting = stillWaiting || s.current != nil && r.ID == s.current.ID
	}
	if s.current != nil && !stillWaiting {
		fmt.Fprintln(s.out, "\nThis request no longer waits. It expired, or its mandate was revoked.")
		s.current = nil
	}
	if s.current == nil && len(list) > 0 {
		s.show(list[0])
	}
	return nil
}

func (s *session) show(r request) {
	// Something typed before the question appeared is not an answer to it.
	for len(s.lines) > 0 {
		<-s.lines
	}
	s.current = &r
	details := printable(r.Details)
	if details == "" {
		details = "(none)"
	}
	fmt.Fprintf(s.out, "\n--- An agent asks for your approval ---\n"+
		"Agent:   %s\nCompany: %s\nAction:  %s\nClaim:   %s\nUntil:   %s\n"+
		"Details, written by the agent:\n%s"+
		"The broker checked only the claim. The agent did not write that line, and was not told what it says.\n"+
		"Type yes to approve or no to refuse: ",
		printable(r.Agent), printable(r.Company), printable(r.Action), describeClaim(r.Claim),
		r.ExpiresAt.Local().Format("15:04"), quote(details))
}

// describeClaim explains the status of the claim. Anything but a known status is a warning.
func describeClaim(status string) string {
	switch status {
	case "in review":
		return "WARNING: you have an OPEN claim there (in review)"
	case "approved", "rejected":
		return status + ", according to the company"
	case "unknown":
		return "WARNING: the company gave a status that the broker does not know"
	default:
		return "WARNING: could not be checked. There may be an open claim"
	}
}

// quote breaks long text into short lines and marks each one. Otherwise an agent could use many
// spaces to start a new line on the screen, and write there something that looks like the broker.
func quote(text string) string {
	var b strings.Builder
	for part := range slices.Chunk([]rune(text), 60) {
		b.WriteString("  | " + string(part) + "\n")
	}
	return b.String()
}

// typed handles one line from the person. Only the whole words yes and no are an answer.
func (s *session) typed(line string) {
	if s.current == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "yes":
		fmt.Fprintln(s.out, s.client.answer(*s.current, true))
	case "no":
		fmt.Fprintln(s.out, s.client.answer(*s.current, false))
	default:
		fmt.Fprint(s.out, "Please type yes or no: ")
		return
	}
	s.current = nil
}

// run works until the input ends or the broker does not accept the secret.
func (s *session) run(every time.Duration) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if err := s.refresh(); err != nil {
			return err
		}
		select {
		case <-ticker.C:
		case line, ok := <-s.lines:
			if !ok {
				return nil
			}
			s.typed(line)
		}
	}
}

func readLines(in io.Reader) <-chan string {
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(in); scanner.Scan(); {
			lines <- scanner.Text()
		}
	}()
	return lines
}

// notifyPerson makes a sound, and on a Mac also shows a notification. The text is passed as an
// argument and not inside the script, so text from an agent cannot become a command.
func notifyPerson(text string) {
	fmt.Print("\a")
	if runtime.GOOS != "darwin" {
		return
	}
	err := exec.Command("osascript", "-e", "on run argv",
		"-e", `display notification (item 1 of argv) with title "Approval needed" sound name "Glass"`,
		"-e", "end run", text).Run()
	if err != nil {
		log.Printf("could not show a notification: %v", err)
	}
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/approvals <name>")
	}
	secret, err := os.ReadFile(filepath.Join("secrets", filepath.Base(os.Args[1])+".secret"))
	if err != nil {
		log.Fatal(err)
	}
	authority := os.Getenv("AUTHORITY_PEOPLE_URL")
	if authority == "" {
		authority = "http://127.0.0.1:8081"
	}
	s := &session{
		client: &client{strings.TrimRight(authority, "/"), strings.TrimSpace(string(secret)), &http.Client{Timeout: 20 * time.Second}},
		out:    os.Stdout, notify: notifyPerson, lines: readLines(os.Stdin), seen: map[string]bool{},
	}
	fmt.Println("Waiting for requests that need your approval. Stop with Ctrl+C.")
	if err := s.run(pollEvery); err != nil {
		log.Fatal(err)
	}
}
