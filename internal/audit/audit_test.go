package audit

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
)

// readLine checks that the log holds exactly one line of JSON and returns it.
func readLine(t *testing.T, buf *bytes.Buffer) map[string]string {
	t.Helper()
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Fatalf("log has %d lines, want 1:\n%s", n, buf)
	}
	line := map[string]string{}
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("line is not JSON: %v", err)
	}
	return line
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "broker.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestDecision(t *testing.T) {
	for outcome, result := range map[policy.Outcome]string{
		policy.Allow: "allow", policy.NeedsApproval: "needs approval", policy.Deny: "deny",
	} {
		var buf bytes.Buffer
		New(&buf, openStore(t)).Decision("m-1", "company-a", "read_claim", outcome, "some reason")

		line := readLine(t, &buf)
		want := map[string]string{
			"mandate_id": "m-1", "company": "company-a", "action": "read_claim",
			"result": result, "reason": "some reason",
		}
		for field, value := range want {
			if line[field] != value {
				t.Errorf("%s = %q, want %q", field, line[field], value)
			}
		}
		if _, err := time.Parse(time.RFC3339, line["time"]); err != nil {
			t.Errorf("time: %v", err)
		}
	}
}

func TestDecisionWithHostileText(t *testing.T) {
	var buf bytes.Buffer
	// A new line in the request must not create a second, fake line in the log.
	New(&buf, openStore(t)).Decision("", strings.Repeat("a", 500), "x\n{\"result\":\"allow\"}", policy.Deny, "no")

	line := readLine(t, &buf)
	if len(line["company"]) > maxValue+len("...") {
		t.Errorf("company has %d characters, want it cut", len(line["company"]))
	}
	if line["result"] != "deny" {
		t.Errorf("result = %q, want deny", line["result"])
	}
}

// Every event becomes one row, and the rows are still there when the file is opened again.
func TestEventsAreSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l := New(io.Discard, s)
	for _, err := range []error{
		l.Issued("m-1", "dana", "agent-1"),
		l.Decision("m-1", "company-a", "read_claim", policy.Allow, "allowed"),
		l.Decision("m-1", strings.Repeat("a", 500), "cancel_policy", policy.Deny, "company not allowed"),
		l.RevokeRequested("m-1", "dana"),
		l.Refused("issue", "", "a valid personal secret is required"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT concat_ws('|', event, mandate_id, person, agent, company, action, result, reason), time
		FROM audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var line, at string
		if err := rows.Scan(&line, &at); err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			t.Errorf("time: %v", err)
		}
		got = append(got, line)
	}
	want := []string{
		"issued|m-1|dana|agent-1||||",
		"decision|m-1|||company-a|read_claim|allow|allowed",
		"decision|m-1|||" + strings.Repeat("a", maxValue) + "...|cancel_policy|deny|company not allowed",
		"revoke requested|m-1|dana|||||",
		"issue refused|||||||a valid personal secret is required",
	}
	if !slices.Equal(got, want) {
		t.Errorf("saved rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestErrorWhenNotSaved(t *testing.T) {
	s := openStore(t)
	s.Close()
	l := New(io.Discard, s)
	for name, err := range map[string]error{
		"Issued":          l.Issued("m-1", "dana", "agent-1"),
		"Decision":        l.Decision("m-1", "company-a", "read_claim", policy.Allow, "allowed"),
		"RevokeRequested": l.RevokeRequested("m-1", "dana"),
		"Refused":         l.Refused("issue", "", "no"),
	} {
		if err == nil {
			t.Errorf("%s returned no error", name)
		}
	}
}
