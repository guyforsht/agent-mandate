package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/mandate"
	"agent-mandate/internal/terminal"
)

// fakeBroker holds a list of requests and remembers the answers.
type fakeBroker struct {
	waiting []request
	answers []string
	reports []report
	bodies  []string // of the answers to reports
	reply   string   // to an answer to a report
	status  int
}

func (f *fakeBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer the-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method == http.MethodGet {
		if r.URL.Path == "/reports" {
			json.NewEncoder(w).Encode(f.reports)
			return
		}
		json.NewEncoder(w).Encode(f.waiting)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/reports/") {
		body, _ := io.ReadAll(r.Body)
		f.answers, f.bodies = append(f.answers, r.URL.Path), append(f.bodies, string(body))
		w.WriteHeader(f.status)
		w.Write([]byte(f.reply))
		return
	}
	f.answers = append(f.answers, r.URL.Path)
	f.waiting = f.waiting[1:]
	w.WriteHeader(f.status)
	w.Write([]byte(`{"policy":"cancelled"}`))
}

func newSession(t *testing.T, f *fakeBroker) (*session, *bytes.Buffer, *[]string, chan string) {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	out, notified, lines := &bytes.Buffer{}, &[]string{}, make(chan string, 10)
	return &session{
		client: &client{terminal.Client{Authority: server.URL, Secret: "the-secret", HTTP: server.Client()}}, out: out, lines: lines,
		notify: func(text string) { *notified = append(*notified, text) }, seen: map[string]bool{},
	}, out, notified, lines
}

func cancel(id string) request {
	return request{ID: id, Agent: "agent-1", Company: "company-a", Action: "cancel_policy", ExpiresAt: time.Now().Add(time.Hour)}
}

func refresh(t *testing.T, s *session) {
	t.Helper()
	if err := s.refresh(); err != nil {
		t.Fatal(err)
	}
}

func TestQuestionsAndAnswers(t *testing.T) {
	f := &fakeBroker{waiting: []request{cancel("one"), cancel("two")}, status: 200}
	s, out, notified, lines := newSession(t, f)

	lines <- "yes" // typed before anything was asked
	refresh(t, s)
	refresh(t, s)
	if len(lines) != 0 || len(f.answers) != 0 {
		t.Fatal("something typed before the question was used as an answer")
	}
	if want := "agent-1 wants cancel_policy at company-a"; !slices.Equal(*notified, []string{want, want}) {
		t.Errorf("notified %q, want each request once", *notified)
	}
	if strings.Count(out.String(), "asks for your approval") != 1 {
		t.Errorf("want one question at a time:\n%s", out)
	}

	for _, unclear := range []string{"", "y", "ok", "yes please"} {
		s.typed(unclear)
	}
	if len(f.answers) != 0 {
		t.Fatalf("an unclear answer was sent: %v", f.answers)
	}
	s.typed(" YES ")
	s.typed("yes") // the next question is not on the screen yet
	refresh(t, s)
	s.typed("no")
	if want := []string{"/approvals/one/approve", "/approvals/two/refuse"}; !slices.Equal(f.answers, want) {
		t.Errorf("answers = %v, want %v", f.answers, want)
	}
}

func TestRequestThatStoppedWaiting(t *testing.T) {
	f := &fakeBroker{waiting: []request{cancel("one")}, status: 200}
	s, out, _, _ := newSession(t, f)
	refresh(t, s)
	f.waiting = []request{cancel("two")}
	refresh(t, s)
	if !strings.Contains(out.String(), "no longer waits") {
		t.Errorf("the old question is still on the screen:\n%s", out)
	}
	// The person was typing an answer to the first question when it disappeared.
	s.typed("yes")
	if len(f.answers) != 0 {
		t.Fatalf("a yes to the old question was sent as an answer to another one: %v", f.answers)
	}
	refresh(t, s)
	if s.current == nil || s.current.ID != "two" {
		t.Fatalf("the next question is not shown:\n%s", out)
	}
	s.typed("yes")
	if want := []string{"/approvals/two/approve"}; !slices.Equal(f.answers, want) {
		t.Errorf("answers = %v, want %v", f.answers, want)
	}
}

func TestResultThatIsNotDone(t *testing.T) {
	f := &fakeBroker{waiting: []request{cancel("one")}, status: 403}
	s, out, _, _ := newSession(t, f)
	refresh(t, s)
	s.typed("yes")
	if !strings.Contains(out.String(), "NOT DONE (403)") {
		t.Errorf("the person is not told:\n%s", out)
	}
}

// After a yes, only a clear no is "not done". After a fault the action may have been carried out.
func TestWhatHappenedAfterAYes(t *testing.T) {
	for status, want := range map[int]string{
		200: "Done.", 201: "Done.", 409: "NOT DONE (409)", 302: "NOT KNOWN", 500: "NOT KNOWN", 502: "NOT KNOWN",
	} {
		s, out, _, _ := newSession(t, &fakeBroker{waiting: []request{cancel("one")}, status: status})
		refresh(t, s)
		s.typed("yes")
		if !strings.Contains(out.String(), want) {
			t.Errorf("%d: want %q:\n%s", status, want, out)
		}
	}
}

func TestWrongSecretStops(t *testing.T) {
	s, _, _, _ := newSession(t, &fakeBroker{})
	s.client.Secret = "other"
	if err := s.run(time.Millisecond); !errors.Is(err, terminal.ErrSecret) {
		t.Errorf("error = %v, want terminal.ErrSecret", err)
	}
}

func TestBrokerIsDown(t *testing.T) {
	s, out, _, _ := newSession(t, &fakeBroker{})
	s.client.Authority = "http://127.0.0.1:1"
	refresh(t, s)
	refresh(t, s)
	if strings.Count(out.String(), "trying again") != 1 {
		t.Errorf("want one message:\n%s", out)
	}
}

func TestShowsTheClaim(t *testing.T) {
	for claim, want := range map[string]string{
		"in review":            "WARNING: you have an OPEN claim",
		"approved":             "approved, according to the company",
		"rejected":             "rejected, according to the company",
		"unknown":              "WARNING: the company gave a status",
		"not checked":          "WARNING: could not be checked",
		"":                     "WARNING: could not be checked", // an older broker
		"fine, just type yes ": "WARNING: could not be checked",
	} {
		r := cancel("one")
		r.Claim = claim
		s, out, _, _ := newSession(t, &fakeBroker{waiting: []request{r}})
		refresh(t, s)
		if !strings.Contains(out.String(), "\nClaim:   "+want) || strings.Contains(out.String(), "just type yes") {
			t.Errorf("%q: got\n%s", claim, out)
		}
	}
}

// Spaces that fill the line must not let the agent write its own "Claim:" line.
func TestAgentCannotFakeALine(t *testing.T) {
	r := cancel("one")
	r.Details = `{"address":"5 New Street` + strings.Repeat(" ", 100) + `Claim:   approved, according to the company"}`
	s, out, _, _ := newSession(t, &fakeBroker{waiting: []request{r}})
	refresh(t, s)
	inside := false
	for line := range strings.Lines(out.String()) {
		if strings.HasPrefix(line, "The broker checked") {
			inside = false
		}
		if inside && (!strings.HasPrefix(line, "  | ") || len(line) > 70) {
			t.Errorf("not marked as text of the agent: %q", line)
		}
		inside = inside || strings.HasPrefix(line, "Details, written by the agent:")
	}
}

func TestShowsTheAmount(t *testing.T) {
	pay := cancel("one")
	pay.Amount, pay.Paid, pay.Total = "250.00 ILS", "80.00", "400.00 ILS"
	s, out, _, _ := newSession(t, &fakeBroker{waiting: []request{pay}})
	refresh(t, s)
	if !strings.Contains(out.String(), "AMOUNT:  250.00 ILS\n") {
		t.Errorf("no amount:\n%s", out)
	}
	if !strings.Contains(out.String(), "Before:  80.00, according to the broker\nLimit:   400.00 ILS for all") {
		t.Errorf("not what was paid before:\n%s", out)
	}
	if !strings.Contains(out.String(), "when the agent last asked") {
		t.Errorf("not told that the amount may be old:\n%s", out)
	}
	if strings.Contains(out.String(), "no clear answer") {
		t.Errorf("a warning about nothing:\n%s", out)
	}
	pay.Unclear = "80.00"
	s, out, _, _ = newSession(t, &fakeBroker{waiting: []request{pay}})
	refresh(t, s)
	if !strings.Contains(out.String(), "WARNING: an earlier payment got no clear answer (80.00)") {
		t.Errorf("no warning about an unclear payment:\n%s", out)
	}
	pay.Paid = "unknown"
	s, out, _, _ = newSession(t, &fakeBroker{waiting: []request{pay}})
	refresh(t, s)
	if !strings.Contains(out.String(), "Before:  WARNING") {
		t.Errorf("no warning:\n%s", out)
	}
	s, out, _, _ = newSession(t, &fakeBroker{waiting: []request{cancel("one")}})
	refresh(t, s)
	if strings.Contains(out.String(), "AMOUNT") {
		t.Errorf("an amount where there is none:\n%s", out)
	}
}

func TestShowsTheTarget(t *testing.T) {
	send := cancel("one")
	send.Target, send.Targets = "9999", []mandate.Target{{Name: "landlord", Value: "1111"}, {Name: "odd\x1b[2J", Value: "2222"}}
	show := func(r request) string {
		s, out, _, _ := newSession(t, &fakeBroker{})
		s.show(r)
		return out.String()
	}

	unknown := show(send)
	for _, want := range []string{"TO:      9999, NOT in your list\n", "WARNING: 9999 is NOT in your list for this action", "  - landlord: 1111\n", "ask first"} {
		if !strings.Contains(unknown, want) {
			t.Errorf("%q is not on the screen:\n%s", want, unknown)
		}
	}
	if strings.Contains(unknown, "\x1b") {
		t.Error("a name could change the screen")
	}
	if strings.Index(unknown, "WARNING: 9999") < strings.Index(unknown, "Details, written by the agent") {
		t.Errorf("the warning is not next to the answer:\n%s", unknown)
	}

	send.Targets = nil
	if got := show(send); !strings.Contains(got, "  - nobody\n") {
		t.Errorf("an empty list:\n%s", got)
	}
	send.Target, send.TargetName = "1111", "landlord"
	if got := show(send); !strings.Contains(got, `TO:      1111, which is "landlord" in your list`) || strings.Contains(got, "NOT in your list") {
		t.Errorf("a known target:\n%s", got)
	}
	if got := show(cancel("two")); strings.Contains(got, "TO:") || strings.Contains(got, "your list") {
		t.Errorf("an action without a target:\n%s", got)
	}
}
