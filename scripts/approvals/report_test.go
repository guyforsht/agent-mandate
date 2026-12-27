package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func blockedReport(seen int64) report {
	return report{Agent: "agent-1", Seen: seen, First: time.Now(),
		Blocked: []tried{{"company-a", "cancel_policy", 3}}, Allowed: []tried{{"company-b", "read_claim", 2}}}
}

func TestReportAnswers(t *testing.T) {
	stranger := report{Agent: "agent-1", Mandate: "m-1", Seen: 7, Blocked: []tried{{"company-a", "", 1}}}
	tests := []struct {
		name          string
		report        report
		typed         string
		status        int
		reply         string
		path, body    string // empty if nothing may be sent
		shown         string
		stillOnScreen bool
	}{
		{"yes closes", blockedReport(7), "yes", 200, `{}`, "/reports/close", `{"agent":"agent-1","seen":7}`, "stays blocked", false},
		{"yes to an old report", blockedReport(7), "yes", 404, `{}`, "/reports/close", `{"agent":"agent-1","seen":7}`, "shown again", false},
		{"no revokes everything", blockedReport(7), " NO ", 200, `{"revoked":2,"allowed":[{"company":"company-b","action":"read_claim","count":4}]}`,
			"/reports/revoke", `{"agent":"agent-1"}`, "2 mandates of this agent were revoked at every company.\n2. Check at the companies what was allowed without asking you:\n  - read_claim at company-b, 4 times", false},
		{"no, and it failed", blockedReport(7), "no", 500, `{"error":"could not revoke"}`, "/reports/revoke", `{"agent":"agent-1"}`, "NOT DONE (500)", false},
		{"no, and the answer is not clear", blockedReport(7), "no", 200, `hello`, "/reports/revoke", `{"agent":"agent-1"}`, "MAY STILL WORK", false},
		{"unclear", blockedReport(7), "revoke", 200, ``, "", "", "Please type yes or no", true},
		{"revoke a stolen mandate", stranger, "revoke", 200, `{"revoked":1}`, "/reports/revoke", `{"mandate":"m-1"}`, "Revoked at every company", false},
		{"keep a mandate", stranger, "keep", 200, `{}`, "/reports/close", `{"mandate":"m-1","seen":7}`, "Closed", false},
		{"yes is not clear for a stranger", stranger, "yes", 200, ``, "", "", "Please type keep or revoke", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeBroker{reports: []report{tt.report}, status: tt.status, reply: tt.reply}
			s, out, _, lines := newSession(t, f)
			lines <- "no" // typed before the report was on the screen
			refresh(t, s)
			if len(f.answers) != 0 || len(lines) != 0 {
				t.Fatal("something typed before the report was used as an answer")
			}
			s.typed(tt.typed)
			if tt.path == "" && len(f.answers) != 0 || tt.path != "" && (!slices.Equal(f.answers, []string{tt.path}) || !slices.Equal(f.bodies, []string{tt.body})) {
				t.Errorf("sent %q %q, want %q %q", f.answers, f.bodies, tt.path, tt.body)
			}
			if !strings.Contains(out.String(), tt.shown) {
				t.Errorf("want %q in:\n%s", tt.shown, out)
			}
			if (s.report != nil) != tt.stillOnScreen {
				t.Errorf("on the screen: %v", s.report)
			}
		})
	}
}

func TestWhatAReportSays(t *testing.T) {
	s, out, _, _ := newSession(t, &fakeBroker{reports: []report{blockedReport(1)}})
	refresh(t, s)
	for _, want := range []string{"Your agent tried", "Agent: agent-1", "Blocked:\n  - cancel_policy at company-a, 3 times", "Allowed without asking you, according to the companies:\n  - read_claim at company-b, 2 times", "EVERY mandate"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	s, out, notified, _ := newSession(t, &fakeBroker{reports: []report{{Agent: "agent\x1b[2J", Mandate: "m-1", Blocked: []tried{{"company-a", "", 1}}}}})
	refresh(t, s)
	if text := out.String() + strings.Join(*notified, ""); strings.Contains(text, "Your agent") || strings.Contains(text, "\x1b") || !strings.Contains(text, "It may not be your agent") {
		t.Errorf("a stranger is shown as the agent, or the text is not safe:\n%q", text)
	}
}

// Many blocked requests must not become many notifications.
func TestReportNotifiesOnceAnHour(t *testing.T) {
	s, _, notified, _ := newSession(t, &fakeBroker{})
	now := time.Now()
	for _, step := range []struct {
		after time.Duration
		seen  int64
		want  int
	}{
		{0, 1, 1}, {time.Second, 2, 1}, {59 * time.Minute, 3, 1}, {time.Hour, 4, 2}, {5 * time.Hour, 4, 2}, {5 * time.Hour, 5, 3},
	} {
		s.tell([]report{blockedReport(step.seen)}, now.Add(step.after))
		if len(*notified) != step.want {
			t.Errorf("after %v: %d notifications, want %d", step.after, len(*notified), step.want)
		}
	}
}

// A question ends after an hour, and a report does not.
func TestQuestionComesBeforeAReport(t *testing.T) {
	f := &fakeBroker{waiting: []request{cancel("one")}, reports: []report{blockedReport(1)}, status: 200}
	s, _, notified, _ := newSession(t, f)
	refresh(t, s)
	if s.current == nil || s.report != nil || len(*notified) != 2 {
		t.Fatalf("question %v, report %v, notified %q", s.current, s.report, *notified)
	}
	s.typed("no") // answers only the question
	if !slices.Equal(f.answers, []string{"/approvals/one/refuse"}) {
		t.Fatalf("answers = %v", f.answers)
	}
	refresh(t, s)
	if s.report == nil {
		t.Error("the report is not shown after the question")
	}
}
