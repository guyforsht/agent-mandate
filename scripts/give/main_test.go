package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/terminal"
)

const offers = `{"company-a":{
	"cancel_policy":{"says":"Cancel your policy","changes":"irreversible","you_lose":"Your cover","fields":{},"rule":"ask","meaning":"m-cancel"},
	"read_claim":{"says":"See your claim","changes":"none","you_lose":"","fields":{"number":{"type":"text"}},"rule":"allow","meaning":"m-read"}}}`

type request struct {
	Agent     string                      `json:"agent"`
	AgentKey  string                      `json:"agent_key"`
	Companies map[string]map[string]grant `json:"companies"`
	ExpiresAt time.Time                   `json:"expires_at"`
}

// give runs the program with these answers. sent is nil if nothing was signed.
func give(t *testing.T, forms, reply string, answers ...string) (got issued, screen string, sent *request, err error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer the-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/forms" {
			w.Write([]byte(forms))
			return
		}
		sent = &request{}
		if err := json.NewDecoder(r.Body).Decode(sent); err != nil {
			t.Error(err)
		}
		if reply == "" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"the forms changed"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(reply))
	}))
	defer server.Close()
	out := &bytes.Buffer{}
	g := giver{terminal.Client{Authority: server.URL, Secret: "the-secret", HTTP: server.Client()},
		bufio.NewScanner(strings.NewReader(strings.Join(answers, "\n"))), out}
	got, err = g.give("agent-1", "the-key")
	return got, out.String(), sent, err
}

const signed = `{"id":"m-1","mandate":"a.b.c"}`

func TestGive(t *testing.T) {
	got, screen, sent, err := give(t, offers, signed, "ask", "alone", "2", "yes")
	if err != nil || got != (issued{"m-1", "a.b.c"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	want := map[string]map[string]grant{"company-a": {"cancel_policy": {"ask", "m-cancel", nil, nil}, "read_claim": {"allow", "m-read", nil, nil}}}
	if !reflect.DeepEqual(sent.Companies, want) || sent.Agent != "agent-1" || sent.AgentKey != "the-key" {
		t.Errorf("sent %+v, want %+v", sent, want)
	}
	if left := time.Until(sent.ExpiresAt); left > 2*time.Hour || left < 2*time.Hour-time.Minute {
		t.Errorf("it lives %v, want 2 hours", left)
	}
	for _, text := range []string{
		"  | Cancel your policy\n", "you lose:\n  | Your cover\n", "CANNOT be undone", "The agent fills in number: free text",
		"cancel_policy at company-a: you are asked every time", "read_claim at company-a: ALONE",
	} {
		if !strings.Contains(screen, text) {
			t.Errorf("%q is not on the screen:\n%s", text, screen)
		}
	}
	if strings.Contains(screen, "the-secret") || strings.Contains(screen, "a.b.c") {
		t.Error("a secret is on the screen")
	}
}

func TestChoices(t *testing.T) {
	for name, tt := range map[string]struct {
		answers []string
		want    map[string]grant
	}{
		"stricter than the company":                     {[]string{"no", "ask", "1", "yes"}, map[string]grant{"read_claim": {"ask", "m-read", nil, nil}}},
		"alone is not an answer where the company asks": {[]string{"alone", "no", "ask", "1", "yes"}, map[string]grant{"read_claim": {"ask", "m-read", nil, nil}}},
		"only whole words":                              {[]string{"", "y", "a", "ask me", " ASK ", "no", "1", "yes"}, map[string]grant{"cancel_policy": {"ask", "m-cancel", nil, nil}}},
		"only a real number of hours":                   {[]string{"ask", "no", "0", "-1", "721", "two", "", "720", "yes"}, map[string]grant{"cancel_policy": {"ask", "m-cancel", nil, nil}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, screen, sent, err := give(t, offers, signed, tt.answers...)
			if err != nil || sent == nil || !reflect.DeepEqual(sent.Companies["company-a"], tt.want) {
				t.Errorf("sent %+v, %v, want %+v\n%s", sent, err, tt.want, screen)
			}
		})
	}
}

func TestNothingIsSigned(t *testing.T) {
	for name, answers := range map[string][]string{
		"nothing chosen":              {"no", "no"},
		"no at the end":               {"ask", "alone", "1", "no"},
		"stops at the first question": {},
		"stops before the hours":      {"ask", "alone"},
		"stops before the last yes":   {"ask", "alone", "1"},
		"enter is not a yes":          {"ask", "alone", "1", "", ""},
	} {
		if _, _, sent, err := give(t, offers, signed, answers...); !errors.Is(err, errNothing) || sent != nil {
			t.Errorf("%s: sent %+v, error = %v", name, sent, err)
		}
	}
}

func TestBadAnswersOfTheAuthority(t *testing.T) {
	if _, _, sent, err := give(t, `{"error":1`, signed); err == nil || sent != nil {
		t.Errorf("broken forms: %v", err)
	}
	if _, _, _, err := give(t, offers, "", "ask", "no", "1", "yes"); err == nil || !strings.Contains(err.Error(), "the forms changed") {
		t.Errorf("refused: %v", err)
	}
	if _, _, _, err := give(t, offers, `{"id":"m-1"}`, "ask", "no", "1", "yes"); err == nil {
		t.Error("an answer without a mandate was accepted")
	}
	// A rule that we do not know is not an "allow".
	odd := strings.Replace(offers, `"rule":"allow"`, `"rule":"maybe"`, 1)
	if _, screen, _, _ := give(t, odd, signed, "no", "alone"); strings.Contains(screen, "Type alone") {
		t.Errorf("offers more than the company said:\n%s", screen)
	}
}

func TestSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mandate.json")
	if before, err := save(path, issued{"m-1", "a"}); err != nil || before != "" {
		t.Fatalf("got %q, %v", before, err)
	}
	if err := os.Chmod(path, 0o644); err != nil { // as if a shell made it
		t.Fatal(err)
	}
	if before, err := save(path, issued{"m-2", "b"}); err != nil || before != "m-1" {
		t.Errorf("got %q, %v, want m-1", before, err)
	}
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(data) != `{"id":"m-2","mandate":"b"}`+"\n" || info.Mode().Perm() != 0o600 {
		t.Errorf("got %s with mode %v", data, info.Mode())
	}
}

const shop = `{"company-c":{"pay_bill":{"says":"Pay your bill","changes":"irreversible","rule":"allow","meaning":"m-pay",
	"fields":{"amount":{"type":"money","currency":"ILS","max":"500.00"}}}}}`

func TestLimits(t *testing.T) {
	asks := strings.Replace(shop, `"rule":"allow"`, `"rule":"ask"`, 1)
	for name, tt := range map[string]struct {
		forms   string
		answers []string
		rule    string
		want    mandate.Limit
		screen  string
	}{
		"four limits": {shop, []string{"alone", "100", "300", "500", "1000", "1", "yes"}, "allow", limits(10000, 30000, 50000, 100000),
			"ALONE, without asking you, up to 100.00 ILS for one payment and 300.00 ILS in total. If you approve, up to 500.00 ILS for one and 1000.00 ILS in total. More is denied"},
		"never asked": {shop, []string{"alone", "49.90", "49.90", "49.90", "49.90", "1", "yes"}, "allow", limits(4990, 4990, 4990, 4990),
			"49.90 ILS in total. More is denied"},
		"all of it alone": {shop, []string{"alone", "500.00", "500", "700", "1", "yes"}, "allow", limits(50000, 50000, 50000, 70000),
			"up to 500.00 ILS for one payment"},
		"asked each time": {shop, []string{"ask", "200", "300", "1", "yes"}, "ask", limits(0, 0, 20000, 30000),
			"you are asked for each payment. More than 200.00 ILS for one, or 300.00 ILS in total, is denied"},
		"the company asks": {asks, []string{"alone", "ask", "200", "200", "1", "yes"}, "ask", limits(0, 0, 20000, 20000), "Here you are asked every time"},
		"only a real amount": {shop, []string{"alone", "", "0", "-5", "501", "1,000", "all", "5.5", "100", "99", "300", "99", "501", "500", "299", "499", "10000000", "1000", "1", "yes"},
			"allow", limits(10000, 30000, 50000, 100000), "at most 500.00 ILS each time"},
		"the total is at least the total alone": {shop, []string{"alone", "100", "900", "500", "899", "900", "1", "yes"}, "allow", limits(10000, 90000, 50000, 90000), "From 900.00"},
	} {
		t.Run(name, func(t *testing.T) {
			_, screen, sent, err := give(t, tt.forms, signed, tt.answers...)
			if err != nil || sent == nil {
				t.Fatalf("%v\n%s", err, screen)
			}
			got := sent.Companies["company-c"]["pay_bill"]
			if got.Rule != tt.rule || got.Limit == nil || *got.Limit != tt.want || !strings.Contains(screen, tt.screen) {
				t.Errorf("sent %+v %+v, want %+v\n%s", got, got.Limit, tt.want, screen)
			}
			if !strings.Contains(screen, "Another mandate that still works has a total of its own") {
				t.Errorf("no note about other mandates:\n%s", screen)
			}
		})
	}
	for _, answers := range [][]string{{"alone"}, {"alone", "100"}, {"alone", "100", "300"}, {"alone", "100", "300", "500"}, {"ask"}, {"ask", "200"}} {
		if _, _, sent, err := give(t, shop, signed, answers...); !errors.Is(err, errNothing) || sent != nil {
			t.Errorf("%v: sent %+v, %v", answers, sent, err)
		}
	}
}

func limits(alone, aloneTotal, most, mostTotal money.Amount) mandate.Limit {
	return mandate.Limit{Alone: alone, AloneTotal: aloneTotal, Most: most, MostTotal: mostTotal}
}

func TestDescribeFields(t *testing.T) {
	for want, f := range map[string]form.Field{
		"free text":          {Type: "text"},
		"one of basic, plus": {Type: "choice", Values: []string{"basic", "plus"}},
		"until 30 days":      {Type: "date", WithinDays: 30},
		"WARNING":            {Type: "password"},
		"4 to 20 digits":     {Type: "target", Format: "digits"},
		"email address":      {Type: "target", Format: "email"},
		"+ and the code":     {Type: "target", Format: "phone"},
		"written as WARNING": {Type: "target", Format: "street"},
	} {
		if got := describe(f); !strings.Contains(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

const bank = `{"company-d":{"transfer":{"says":"Transfer money","changes":"irreversible","rule":"allow","meaning":"m-send",
	"fields":{"amount":{"type":"money","currency":"ILS","max":"500.00"},"to":{"type":"target","format":"digits"}}}}}`

func TestTargets(t *testing.T) {
	landlord := mandate.Target{Name: "landlord", Value: "1111"}
	for name, tt := range map[string]struct {
		answers []string
		want    []mandate.Target
		screen  string
	}{
		"alone, for two": {[]string{"alone", "landlord 1111", "my  friend 2222", "", "100", "300", "500", "900", "1", "yes"},
			[]mandate.Target{landlord, {Name: "my friend", Value: "2222"}}, "Your list: landlord (1111), my friend (2222). For any other target you are asked, with a warning"},
		"alone needs one": {[]string{"alone", "", "landlord 1111", "", "100", "300", "500", "900", "1", "yes"},
			[]mandate.Target{landlord}, "needs at least one"},
		"asked, and knows nobody": {[]string{"ask", "", "500", "900", "1", "yes"}, []mandate.Target{}, "you are always warned"},
		"only a name and a value": {[]string{"ask", "1111", "landlord", "landlord 11-11", "landlord 1111", "", "500", "900", "1", "yes"},
			[]mandate.Target{landlord}, "Please type a short name"},
		"nothing twice": {[]string{"ask", "landlord 1111", "landlord 9999", "other 1111", "", "500", "900", "1", "yes"},
			[]mandate.Target{landlord}, "already in the list"},
	} {
		t.Run(name, func(t *testing.T) {
			_, screen, sent, err := give(t, bank, signed, tt.answers...)
			if err != nil || sent == nil {
				t.Fatalf("%v\n%s", err, screen)
			}
			if got := sent.Companies["company-d"]["transfer"].Targets; !reflect.DeepEqual(got, tt.want) || !strings.Contains(screen, tt.screen) {
				t.Errorf("sent %+v, want %+v\n%s", got, tt.want, screen)
			}
		})
	}
	for _, answers := range [][]string{{"alone"}, {"alone", "landlord 1111"}, {"ask", "landlord 1111", ""}} {
		if _, _, sent, err := give(t, bank, signed, answers...); !errors.Is(err, errNothing) || sent != nil {
			t.Errorf("%v: sent %+v, %v", answers, sent, err)
		}
	}
	// An action without a target must not have a list, also not an empty one.
	if _, _, sent, _ := give(t, offers, signed, "ask", "no", "1", "yes"); sent.Companies["company-a"]["cancel_policy"].Targets != nil {
		t.Error("a list where there is no target")
	}
}
