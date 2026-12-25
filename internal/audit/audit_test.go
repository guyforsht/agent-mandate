package audit

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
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

func TestDecision(t *testing.T) {
	for allowed, result := range map[bool]string{true: "allow", false: "deny"} {
		var buf bytes.Buffer
		New(&buf).Decision("m-1", "company-a", "read_claim", allowed, "some reason")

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
	New(&buf).Decision("", strings.Repeat("a", 500), "x\n{\"result\":\"allow\"}", false, "no")

	line := readLine(t, &buf)
	if len(line["company"]) > maxValue+len("...") {
		t.Errorf("company has %d characters, want it cut", len(line["company"]))
	}
	if line["result"] != "deny" {
		t.Errorf("result = %q, want deny", line["result"])
	}
}
