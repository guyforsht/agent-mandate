// Command give lets a person choose what an agent may do, from the forms of the companies, and saves the signed
// mandate. Run it from the project folder:
//
//	go run ./scripts/give dana agent-1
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
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-mandate/internal/terminal"
)

const (
	mandatePath = "secrets/mandate.json" // where the agents look for it
	maxHours    = 30 * 24                // the authority accepts no more
)

var errNothing = errors.New("nothing was signed")

// offer is one action that can be given, as GET /forms returns it.
type offer struct {
	Says    string   `json:"says"`
	Changes string   `json:"changes"`
	YouLose string   `json:"you_lose"`
	Fields  []string `json:"fields"`
	Rule    string   `json:"rule"`
	Meaning string   `json:"meaning"`
}

// grant is what the person chose for one action.
type grant struct {
	Rule    string `json:"rule"`
	Meaning string `json:"meaning"`
}

// issued is a signed mandate, as the authority returns it.
type issued struct {
	ID      string `json:"id"`
	Mandate string `json:"mandate"`
}

// giver asks the person, and talks to the authority.
type giver struct {
	client terminal.Client
	in     *bufio.Scanner
	out    io.Writer
}

// give shows every action, asks about each one, and gets a signed mandate. It signs only after a last "yes".
func (g giver) give(agent, agentKey string) (issued, error) {
	status, body, err := g.client.Call(http.MethodGet, "/forms", "")
	if err != nil {
		return issued{}, err
	}
	var forms map[string]map[string]offer
	if status != http.StatusOK || json.Unmarshal(body, &forms) != nil {
		return issued{}, fmt.Errorf("the authority gave no usable forms, status %d", status)
	}

	chosen, err := g.choose(forms)
	if err != nil {
		return issued{}, err
	}
	if len(chosen) == 0 {
		fmt.Fprintln(g.out, "\nYou chose no action.")
		return issued{}, errNothing
	}
	hours, err := g.hours()
	if err != nil {
		return issued{}, err
	}
	expires := time.Now().Add(time.Duration(hours) * time.Hour)

	fmt.Fprintf(g.out, "\n=== What you are about to sign ===\nAgent: %s\nUntil: %s\n", agent, expires.Format("2 Jan 2006 15:04"))
	for _, company := range slices.Sorted(maps.Keys(chosen)) {
		for _, action := range slices.Sorted(maps.Keys(chosen[company])) {
			what := "you are asked every time"
			if chosen[company][action].Rule == "allow" {
				what = "ALONE, without asking you"
			}
			fmt.Fprintf(g.out, "  - %s at %s: %s\n", terminal.Printable(action), terminal.Printable(company), what)
		}
	}
	fmt.Fprintln(g.out, "Everything else is denied.")
	answer, err := g.ask("Sign it? Type yes, or no to stop: ", "yes", "no")
	if err != nil || answer != "yes" {
		return issued{}, errNothing
	}

	request, err := json.Marshal(map[string]any{
		"agent": agent, "agent_key": agentKey, "companies": chosen, "expires_at": expires.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return issued{}, err
	}
	status, body, err = g.client.Call(http.MethodPost, "/mandates", string(request))
	if err != nil {
		return issued{}, fmt.Errorf("no answer from the authority, so a mandate may exist, but nobody has it: %w", err)
	}
	var done issued
	if status != http.StatusCreated {
		return issued{}, fmt.Errorf("not signed (%d): %s", status, terminal.Printable(string(body)))
	}
	if err := json.Unmarshal(body, &done); err != nil || done.ID == "" || done.Mandate == "" {
		return issued{}, errors.New("the answer of the authority is not clear")
	}
	return done, nil
}

// choose asks about each action. What is not chosen is not in the result.
func (g giver) choose(forms map[string]map[string]offer) (map[string]map[string]grant, error) {
	chosen := map[string]map[string]grant{}
	for _, company := range slices.Sorted(maps.Keys(forms)) {
		for _, action := range slices.Sorted(maps.Keys(forms[company])) {
			o := forms[company][action]
			fmt.Fprintf(g.out, "\n--- %s at %s ---\n%s", terminal.Printable(action), terminal.Printable(company),
				terminal.Describe(o.Says, o.Changes, o.YouLose))
			if len(o.Fields) > 0 {
				fmt.Fprintf(g.out, "The agent fills in: %s\n", terminal.Printable(strings.Join(o.Fields, ", ")))
			}
			rule, err := g.rule(o)
			if err != nil {
				return nil, err
			}
			if rule == "" {
				continue
			}
			if chosen[company] == nil {
				chosen[company] = map[string]grant{}
			}
			chosen[company][action] = grant{rule, o.Meaning}
		}
	}
	return chosen, nil
}

// rule asks what the agent may do with one action. It returns "" for no. Only an offer that says "allow" can be given
// without questions. The authority checks this again.
func (g giver) rule(o offer) (string, error) {
	question, words := "May the agent do it? Type ask (you approve each time), or no: ", []string{"ask", "no"}
	if o.Rule == "allow" {
		question = "May the agent do it? Type alone (it never asks you), ask (you approve each time), or no: "
		words = append(words, "alone")
	} else {
		fmt.Fprintln(g.out, "Here you are asked every time, so the agent cannot do it alone.")
	}
	answer, err := g.ask(question, words...)
	return map[string]string{"alone": "allow", "ask": "ask"}[answer], err
}

func (g giver) hours() (int, error) {
	fmt.Fprintf(g.out, "\nFor how many hours? A number from 1 to %d: ", maxHours)
	for {
		line, err := g.line()
		if err != nil {
			return 0, err
		}
		if n, err := strconv.Atoi(line); err == nil && n >= 1 && n <= maxHours {
			return n, nil
		}
		fmt.Fprintf(g.out, "Please type a number from 1 to %d: ", maxHours)
	}
}

// ask repeats the question until the answer is one of these words. An empty line or a guess is not an answer.
func (g giver) ask(question string, words ...string) (string, error) {
	fmt.Fprint(g.out, question)
	for {
		line, err := g.line()
		if err != nil {
			return "", err
		}
		if slices.Contains(words, line) {
			return line, nil
		}
		fmt.Fprintf(g.out, "Please type one of these: %s. ", strings.Join(words, ", "))
	}
}

// line reads one line. If the input ends in the middle, nothing is signed.
func (g giver) line() (string, error) {
	if !g.in.Scan() {
		return "", errNothing
	}
	return strings.ToLower(strings.TrimSpace(g.in.Text())), nil
}

// save writes the mandate where only this user can read it. It returns the id of the mandate that was there before,
// because that one still works.
func save(path string, m issued) (before string, err error) {
	if old, err := os.ReadFile(path); err == nil {
		var o issued
		if json.Unmarshal(old, &o) == nil {
			before = o.ID
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	// A new file each time, because writing into an old one would keep its permissions.
	file, err := os.CreateTemp(filepath.Dir(path), "mandate-*") // only this user can read it
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name()) // does nothing after Rename
	if _, err := file.Write(append(data, '\n')); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return before, os.Rename(file.Name(), path)
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: go run ./scripts/give <your name> <agent>")
	}
	client, err := terminal.NewClient(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	agent := filepath.Base(os.Args[2])
	key, err := os.ReadFile(filepath.Join("secrets", agent+".pub"))
	if err != nil {
		log.Fatalf("%v. Create the key of the agent first: go run ./scripts/addagent %s", err, agent)
	}

	done, err := giver{client, bufio.NewScanner(os.Stdin), os.Stdout}.give(agent, strings.TrimSpace(string(key)))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("\nSigned. The id, which you need to revoke it:", terminal.Printable(done.ID))
	before, err := save(mandatePath, done)
	if err != nil {
		log.Fatalf("The mandate works, but it could not be saved: %v", err)
	}
	fmt.Println("Saved in", mandatePath)
	if before != "" {
		fmt.Printf("The mandate that was there before still works until it expires or you revoke it: %s\n", terminal.Printable(before))
	}
}
