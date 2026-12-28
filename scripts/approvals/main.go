// Command approvals shows a person the requests that wait for their approval, and what their agents tried and was
// blocked, and sends the answers to the authority. Leave it open in a terminal, in the project folder:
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
	"runtime"
	"strings"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/terminal"
	"agent-mandate/internal/web"
)

const pollEvery = 2 * time.Second

// request is one request that waits, as GET /approvals returns it.
type request struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Company string `json:"company"`
	Action  string `json:"action"`
	Details string `json:"details"`
	Claim   string `json:"claim"`
	Says    string `json:"says"` // Says and YouLose are the words of the company
	Changes string `json:"changes"`
	YouLose string `json:"you_lose"`
	Amount  string `json:"amount"`  // with the currency. Empty if this is not a payment
	Paid    string `json:"paid"`    // what was paid with this mandate before, according to the broker
	Unclear string `json:"unclear"` // the part of it with no clear answer from the company
	Total   string `json:"total"`
	// Target is to whom or to where it goes. TargetName is the word of the person for it, and empty if it is not in Targets, their list.
	Target     string           `json:"target"`
	TargetName string           `json:"target_name"`
	Targets    []mandate.Target `json:"targets"`
	ExpiresAt  time.Time        `json:"expires_at"`
}

// tried is one action that was tried at one company.
type tried struct {
	Company string `json:"company"`
	Action  string `json:"action"`
	Count   int    `json:"count"`
}

// report tells what was blocked, as GET /reports returns it. With a mandate it is about someone who used this
// mandate without the key of the agent, and otherwise about the agent itself.
type report struct {
	Agent   string    `json:"agent"`
	Mandate string    `json:"mandate"`
	Blocked []tried   `json:"blocked"`
	Allowed []tried   `json:"allowed"`
	First   time.Time `json:"first"`
	Seen    int64     `json:"seen"`
}

// name is the same for every version of one report.
func (r report) name() string { return r.Agent + "\n" + r.Mandate }

// client talks to the authority as one person.
type client struct{ terminal.Client }

func (c *client) waiting() (list []request, err error) {
	err = c.read("/approvals", &list)
	return list, err
}

func (c *client) reports() (list []report, err error) {
	err = c.read("/reports", &list)
	return list, err
}

// read gets a list from the authority.
func (c *client) read(path string, list any) error {
	status, body, err := c.Call(http.MethodGet, path, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("the authority answered %d", status)
	}
	return json.Unmarshal(body, list)
}

// closeReport says that the person knows about it. Nothing else changes.
func (c *client) closeReport(r report) string {
	answer := map[string]any{"agent": r.Agent, "seen": r.Seen}
	if r.Mandate != "" {
		answer = map[string]any{"mandate": r.Mandate, "seen": r.Seen}
	}
	content, _ := json.Marshal(answer) // text and a number always work
	status, body, err := c.Call(http.MethodPost, "/reports/close", string(content))
	switch {
	case err != nil:
		return "No answer from the authority, so the report may still be open: " + err.Error()
	case status == http.StatusNotFound:
		return "Something was added since you saw it, so it is shown again."
	case status != http.StatusOK:
		return fmt.Sprintf("NOT DONE (%d): %s", status, terminal.Printable(string(body)))
	default:
		return "Closed. What was blocked stays blocked."
	}
}

// revokeReport revokes the mandate of the report, or every mandate of its agent. It returns what to do next.
func (c *client) revokeReport(r report) string {
	answer := map[string]string{"agent": r.Agent}
	if r.Mandate != "" {
		answer = map[string]string{"mandate": r.Mandate}
	}
	content, _ := json.Marshal(answer)
	status, body, err := c.Call(http.MethodPost, "/reports/revoke", string(content))
	if err != nil {
		return "No answer from the authority. The mandates MAY STILL WORK: " + err.Error()
	}
	if status != http.StatusOK {
		return fmt.Sprintf("NOT DONE (%d): %s", status, terminal.Printable(string(body)))
	}
	var done struct {
		Revoked int     `json:"revoked"`
		Allowed []tried `json:"allowed"`
	}
	if err := json.Unmarshal(body, &done); err != nil {
		return "The answer of the authority is not clear. The mandates MAY STILL WORK: " + err.Error()
	}
	if r.Mandate != "" {
		return "Revoked at every company. The key of the agent was not used, so a new mandate for the same agent is enough.\n" +
			"Find out how the mandate was copied before you give a new one."
	}
	return fmt.Sprintf("1. Done: %d mandates of this agent were revoked at every company.\n"+
		"2. Check at the companies what was allowed without asking you:\n%s"+
		"3. If you still want an agent, give it a new name and a new key (go run ./scripts/addagent NEW-NAME),\n"+
		"   and a mandate with fewer actions.", done.Revoked, list(done.Allowed))
}

// list writes one line for each action.
func list(all []tried) string {
	var b strings.Builder
	for _, t := range all {
		fmt.Fprintf(&b, "  - %s at %s, %d times\n", terminal.Printable(t.Action), terminal.Printable(t.Company), t.Count)
	}
	if len(all) == 0 {
		return "  - nothing\n"
	}
	return b.String()
}

// answer sends a yes or a no, and returns a line that tells the person what happened.
func (c *client) answer(r request, yes bool) string {
	operation := "refuse"
	if yes {
		operation = "approve"
	}
	status, body, err := c.Call(http.MethodPost, "/approvals/"+url.PathEscape(r.ID)+"/"+operation, "")
	switch {
	case err != nil:
		// Not "failed": the authority may have received the answer.
		return "No answer from the authority, so it is not known what happened: " + err.Error()
	case web.Result(status) == web.Failed:
		return fmt.Sprintf("NOT DONE (%d):\n%s", status, terminal.Quote(string(body)))
	case web.Result(status) == web.Unknown:
		return fmt.Sprintf("It is NOT KNOWN what happened (%d):\n%sIt may have been done. Check at the company before you approve it again.",
			status, terminal.Quote(string(body)))
	case yes:
		return "Done. The company answered:\n" + terminal.Quote(string(body))
	default:
		return "Refused. Nothing was sent to the company."
	}
}

// notifyAgain is how long a report stays silent after a notification. Whoever sends many requests must not teach the
// person to ignore them.
const notifyAgain = time.Hour

// told is the last notification about one report.
type told struct {
	at   time.Time
	seen int64
}

// session is what the person sees now.
type session struct {
	client  *client
	out     io.Writer
	notify  func(text string)
	lines   <-chan string   // what the person types
	seen    map[string]bool // requests that already got a notification
	current *request        // the question on the screen, if any
	report  *report         // or the report on the screen. Never both
	told    map[string]told // the reports that already got a notification
	gone    bool            // the question disappeared, and the person did not press Enter yet
	down    bool
}

// refresh asks the authority what is waiting and what was blocked, notifies about what is new, and shows one thing if
// there is nothing on the screen. A question comes before a report, because it ends after an hour.
func (s *session) refresh() error {
	list, err := s.client.waiting()
	var reports []report
	if err == nil {
		reports, err = s.client.reports()
	}
	if errors.Is(err, terminal.ErrSecret) {
		return err // asking again would only fill the log of the authority
	}
	if err != nil {
		if !s.down {
			fmt.Fprintln(s.out, "\nCannot read the requests and reports, trying again:", err)
		}
		s.down = true
		return nil
	}
	s.down = false

	stillWaiting := false
	for _, r := range list {
		if !s.seen[r.ID] {
			s.seen[r.ID] = true
			s.notify(terminal.Printable(fmt.Sprintf("%s wants %s at %s", r.Agent, r.Action, r.Company)))
		}
		stillWaiting = stillWaiting || s.current != nil && r.ID == s.current.ID
	}
	if s.current != nil && !stillWaiting {
		// The person may be typing "yes" right now. If the next question came at once, this yes would approve it.
		fmt.Fprint(s.out, "\nThis request no longer waits. It expired, or its mandate was revoked. Press Enter to continue: ")
		s.current, s.gone = nil, true
	}
	s.tell(reports, time.Now())
	switch {
	case s.current != nil || s.report != nil || s.gone:
	case len(list) > 0:
		s.show(list[0])
	case len(reports) > 0:
		s.showReport(reports[0])
	}
	return nil
}

// tell notifies about each report that is new or changed, but at most once an hour for each.
func (s *session) tell(reports []report, now time.Time) {
	for _, r := range reports {
		last, found := s.told[r.name()]
		if found && (last.seen == r.Seen || now.Sub(last.at) < notifyAgain) {
			continue
		}
		if s.told == nil {
			s.told = map[string]told{}
		}
		s.told[r.name()] = told{now, r.Seen}
		text := "Your agent " + r.Agent + " was blocked. Did you ask for it?"
		if r.Mandate != "" {
			text = "Someone tried to use a mandate of " + r.Agent
		}
		s.notify(terminal.Printable(text))
	}
}

func (s *session) showReport(r report) {
	s.drain()
	s.report = &r
	since := r.First.Local().Format("2 Jan 15:04")
	if r.Mandate != "" {
		fmt.Fprintf(s.out, "\n--- Someone tried to use your mandate ---\n"+
			"Mandate: %s\nAgent:   %s\nAt:      %s\nSince:   %s\n"+
			"They had a copy of the mandate and not the key of the agent, so they were blocked. It may not be your agent.\n"+
			"Type revoke to stop this mandate (recommended), or keep to close this report: ",
			terminal.Printable(r.Mandate), terminal.Printable(r.Agent), companies(r.Blocked), since)
		return
	}
	fmt.Fprintf(s.out, "\n--- Your agent tried something that was blocked ---\n"+
		"Agent: %s\nSince: %s\nBlocked:\n%sAllowed without asking you, according to the companies:\n%s"+
		"Did you ask for this?\n"+
		"  yes: closes this report. What was blocked stays blocked.\n"+
		"  no:  revokes EVERY mandate of this agent, at every company.\n"+
		"Type yes or no: ",
		terminal.Printable(r.Agent), since, list(r.Blocked), list(r.Allowed))
}

func companies(all []tried) string {
	var names []string
	for _, t := range all {
		names = append(names, terminal.Printable(t.Company))
	}
	return strings.Join(names, ", ")
}

// drain forgets what was typed before something appeared, because it is not an answer to it.
func (s *session) drain() {
	for len(s.lines) > 0 {
		<-s.lines
	}
}

func (s *session) show(r request) {
	s.drain()
	s.current = &r
	details := r.Details
	if details == "" {
		details = "(none)"
	}
	amount := ""
	if r.Amount != "" {
		amount = "AMOUNT:  " + terminal.Printable(r.Amount) + "\n" + describePaid(r)
	}
	target, warning := describeTarget(r)
	fmt.Fprintf(s.out, "\n--- An agent asks for your approval ---\n"+
		"Agent:   %s\nCompany: %s\nAction:  %s\n%s%sClaim:   %s\nUntil:   %s\n%s"+
		"Details, written by the agent:\n%s"+
		"The broker checked only the claim. The agent did not write that line, and was not told what it says.\n%s"+
		"Type yes to approve or no to refuse: ",
		terminal.Printable(r.Agent), terminal.Printable(r.Company), terminal.Printable(r.Action), amount, target, describeClaim(r.Claim),
		r.ExpiresAt.Local().Format("15:04"), terminal.Describe(r.Says, r.Changes, r.YouLose), terminal.Quote(details), warning)
}

// describeTarget tells to whom it goes. For a target that is not in the list of the person it also returns a warning, which is
// shown last, next to the place where they answer.
func describeTarget(r request) (target, warning string) {
	if r.Target == "" {
		return "", ""
	}
	value := terminal.Printable(r.Target)
	if r.TargetName != "" {
		return fmt.Sprintf("TO:      %s, which is %q in your list\n", value, terminal.Printable(r.TargetName)), ""
	}
	warning = fmt.Sprintf("\nWARNING: %s is NOT in your list for this action. Your list:\n", value)
	for _, t := range r.Targets {
		warning += fmt.Sprintf("  - %s: %s\n", terminal.Printable(t.Name), terminal.Printable(t.Value))
	}
	if len(r.Targets) == 0 {
		warning += "  - nobody\n"
	}
	warning += "Someone may have given your agent a false one. If you were told that it changed, ask first, in a way that you already had,\n" +
		"and not by answering the message. A yes is for this time only.\n"
	return "TO:      " + value + ", NOT in your list\n", warning
}

// describePaid tells how much was already paid. The authority sends "unknown" if the broker did not give an amount.
func describePaid(r request) string {
	paid := terminal.Printable(r.Paid) + ", according to the broker"
	if r.Paid == "" || r.Paid == "unknown" {
		paid = "WARNING: the broker did not say"
	}
	unclear := ""
	if r.Unclear != "" {
		unclear = fmt.Sprintf("WARNING: an earlier payment got no clear answer (%s). It may have been paid, and this may be the same one again.\n"+
			"Check at the company before you approve.\n", terminal.Printable(r.Unclear))
	}
	return unclear + fmt.Sprintf("Before:  %s\nLimit:   %s for all the payments of this mandate together\n"+
		"What was paid before is from the moment when the agent last asked. It may be more now.\n", paid, terminal.Printable(r.Total))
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
	case "no claims":
		return "this company has no claims"
	default:
		return "WARNING: could not be checked. There may be an open claim"
	}
}

// typedReport handles an answer to a report. A report about a stranger has other words, because there a "yes" to
// revoke would be the opposite of the "yes" above.
func (s *session) typedReport(word string) {
	know, stop := "yes", "no"
	if s.report.Mandate != "" {
		know, stop = "keep", "revoke"
	}
	switch word {
	case know:
		fmt.Fprintln(s.out, s.client.closeReport(*s.report))
	case stop:
		fmt.Fprintln(s.out, s.client.revokeReport(*s.report))
	default:
		fmt.Fprintf(s.out, "Please type %s or %s: ", know, stop)
		return
	}
	s.report = nil
}

// typed handles one line from the person. Only whole words are an answer.
func (s *session) typed(line string) {
	if s.gone { // whatever it says, it is not an answer to what comes next
		s.gone = false
		return
	}
	if s.report != nil {
		s.typedReport(strings.ToLower(strings.TrimSpace(line)))
		return
	}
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

// run works until the input ends or the authority does not accept the secret.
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
		"-e", `display notification (item 1 of argv) with title "Sayag" sound name "Glass"`,
		"-e", "end run", text).Run()
	if err != nil {
		log.Printf("could not show a notification: %v", err)
	}
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/approvals <name>")
	}
	c, err := terminal.NewClient(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	s := &session{
		client: &client{c}, out: os.Stdout, notify: notifyPerson, lines: readLines(os.Stdin), seen: map[string]bool{},
	}
	fmt.Println("Waiting for requests that need your approval, and for reports about blocked requests. Stop with Ctrl+C.")
	if err := s.run(pollEvery); err != nil {
		log.Fatal(err)
	}
}
