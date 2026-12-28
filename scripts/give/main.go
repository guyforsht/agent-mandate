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

	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/money"
	"agent-mandate/internal/terminal"
)

const (
	mandatePath = "secrets/mandate.json" // where the agents look for it
	maxHours    = 30 * 24                // the authority accepts no more
)

var errNothing = errors.New("nothing was signed")

// offer is one action that can be given, as GET /forms returns it.
type offer struct {
	Says    string                `json:"says"`
	Changes string                `json:"changes"`
	YouLose string                `json:"you_lose"`
	Fields  map[string]form.Field `json:"fields"`
	Rule    string                `json:"rule"`
	Meaning string                `json:"meaning"`
}

// grant is what the person chose for one action.
type grant struct {
	Rule    string         `json:"rule"`
	Meaning string         `json:"meaning"`
	Limit   *mandate.Limit `json:"limit,omitempty"` // only for a payment
	// Targets is only for an action that sends something to someone. An empty list is still sent.
	Targets []mandate.Target `json:"targets,omitzero"`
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
	paying := false
	expires := time.Now().Add(time.Duration(hours) * time.Hour)

	fmt.Fprintf(g.out, "\n=== What you are about to sign ===\nAgent: %s\nUntil: %s\n", agent, expires.Format("2 Jan 2006 15:04"))
	for _, company := range slices.Sorted(maps.Keys(chosen)) {
		for _, action := range slices.Sorted(maps.Keys(chosen[company])) {
			paying = paying || chosen[company][action].Limit != nil
			fmt.Fprintf(g.out, "  - %s at %s: %s\n", terminal.Printable(action), terminal.Printable(company),
				summary(chosen[company][action], forms[company][action]))
		}
	}
	fmt.Fprintln(g.out, "Everything else is denied.")
	if paying {
		fmt.Fprintln(g.out, "A total is for this mandate only. Another mandate that still works has a total of its own.")
	}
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
			for _, name := range slices.Sorted(maps.Keys(o.Fields)) {
				fmt.Fprintf(g.out, "The agent fills in %s: %s\n", terminal.Printable(name), describe(o.Fields[name]))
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
			targets, err := g.targets(o, rule)
			if err != nil {
				return nil, err
			}
			limit, err := g.limit(o, rule)
			if err != nil {
				return nil, err
			}
			chosen[company][action] = grant{rule, o.Meaning, limit, targets}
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

// summary says in one line what the person agrees to.
func summary(chosen grant, o offer) string {
	text := ruleAndLimit(chosen, o)
	if chosen.Targets == nil {
		return text
	}
	if len(chosen.Targets) == 0 {
		return text + ". Your list of targets is empty, so you are always warned"
	}
	var known []string
	for _, t := range chosen.Targets {
		known = append(known, terminal.Printable(t.Name)+" ("+terminal.Printable(t.Value)+")")
	}
	return text + ". Your list: " + strings.Join(known, ", ") + ". For any other target you are asked, with a warning"
}

func ruleAndLimit(chosen grant, o offer) string {
	alone := chosen.Rule == "allow"
	if chosen.Limit != nil {
		currency := terminal.Printable(o.money().Currency)
		l := chosen.Limit
		text := fmt.Sprintf("you are asked for each payment. More than %s %s for one, or %s %s in total, is denied", l.Most, currency, l.MostTotal, currency)
		if alone {
			text = fmt.Sprintf("ALONE, without asking you, up to %s %s for one payment and %s %s in total. ", l.Alone, currency, l.AloneTotal, currency)
			if l.Most > l.Alone || l.MostTotal > l.AloneTotal {
				text += fmt.Sprintf("If you approve, up to %s %s for one and %s %s in total. ", l.Most, currency, l.MostTotal, currency)
			}
			text += "More is denied"
		}
		return text
	}
	if alone {
		return "ALONE, without asking you"
	}
	return "you are asked every time"
}

// describe says in our words what a field accepts.
func describe(f form.Field) string {
	switch f.Type {
	case "text":
		return "free text"
	case "money":
		return fmt.Sprintf("money, and the company accepts at most %s %s each time", f.Max, terminal.Printable(f.Currency))
	case "choice":
		return "one of " + terminal.Printable(strings.Join(f.Values, ", "))
	case "date":
		return fmt.Sprintf("a date, from today until %d days from now", f.WithinDays)
	case "target":
		return "to whom or to where it goes, written as " + format(f)
	default:
		return "WARNING: something that this program does not know"
	}
}

// format says in our words how a target is written.
func format(f form.Field) string {
	switch f.Format {
	case "digits":
		return "4 to 20 digits"
	case "email":
		return "an email address in small letters"
	case "phone":
		return "a phone number with + and the code of the country"
	default:
		return "WARNING: something that this program does not know"
	}
}

// targets asks for the targets that the person knows. It returns nil if this action has none.
func (g giver) targets(o offer, rule string) ([]mandate.Target, error) {
	for _, field := range o.Fields {
		if field.Type == "target" {
			return g.list(field, rule)
		}
	}
	return nil, nil
}

func (g giver) list(field form.Field, rule string) ([]mandate.Target, error) {
	fmt.Fprintf(g.out, "To whom may it send? Type a name of your choice, a space, and then %s.\n"+
		"You are asked about anyone who is not in this list, with a warning.\n", format(field))
	list := []mandate.Target{} // not nil: the person was asked, and may know none
	for {
		fmt.Fprint(g.out, "One more, or an empty line to finish: ")
		line, err := g.line()
		if err != nil {
			return nil, err
		}
		if line == "" {
			if len(list) == 0 && rule == "allow" {
				fmt.Fprintln(g.out, "To do it alone, the agent needs at least one.")
				continue
			}
			return list, nil
		}
		words := strings.Fields(line)
		t := mandate.Target{Name: strings.Join(words[:len(words)-1], " "), Value: words[len(words)-1]}
		same := func(other mandate.Target) bool { return other.Name == t.Name || other.Value == t.Value }
		switch {
		case !mandate.ReadableName(t.Name) || !field.IsTarget(t.Value):
			fmt.Fprintf(g.out, "Please type a short name, a space, and %s.\n", format(field))
		case slices.ContainsFunc(list, same):
			fmt.Fprintln(g.out, "This name or this value is already in the list.")
		case len(list) == mandate.MaxTargets:
			fmt.Fprintf(g.out, "There can be at most %d.\n", mandate.MaxTargets)
		default:
			list = append(list, t)
		}
	}
}

// money returns the field of this offer that holds an amount, or nil. The form allows only one.
func (o offer) money() *form.Field {
	for _, f := range o.Fields {
		if f.Type == "money" {
			return &f
		}
	}
	return nil
}

// limit asks how much one payment may be, and all of them together. It returns nil if this action has no money.
func (g giver) limit(o offer, rule string) (*mandate.Limit, error) {
	field := o.money()
	if field == nil {
		return nil, nil
	}
	limit := &mandate.Limit{}
	if rule == "allow" {
		var err error
		if limit.Alone, err = g.amount("Up to how much may it pay ALONE, each time?", 1, field.Max, *field); err != nil {
			return nil, err
		}
		if limit.AloneTotal, err = g.amount("Up to how much ALONE in total, for all the payments of this mandate? After that you are asked.",
			limit.Alone, money.Largest, *field); err != nil {
			return nil, err
		}
	}
	limit.Most = field.Max
	if limit.Alone < field.Max {
		var err error
		if limit.Most, err = g.amount("Up to how much may it pay each time if you approve? More than this is always denied.",
			max(limit.Alone, 1), field.Max, *field); err != nil {
			return nil, err
		}
	}
	total, err := g.amount("Up to how much in total, together with what you approve? More than this is always denied.",
		max(limit.Most, limit.AloneTotal), money.Largest, *field)
	limit.MostTotal = total
	return limit, err
}

// amount asks for an amount between least and most.
func (g giver) amount(question string, least, most money.Amount, field form.Field) (money.Amount, error) {
	limits := fmt.Sprintf("From %s to %s %s: ", least, most, terminal.Printable(field.Currency))
	fmt.Fprintf(g.out, "%s\n%s", question, limits)
	for {
		line, err := g.line()
		if err != nil {
			return 0, err
		}
		if line != "" && !strings.Contains(line, ".") {
			line += ".00" // a person may type 100
		}
		if amount, err := money.Parse(line); err == nil && amount >= least && amount <= most {
			return amount, nil
		}
		fmt.Fprintf(g.out, "Please type an amount, such as 49.90. %s", limits)
	}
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
		fmt.Printf("The mandate that was there before still works until it expires or you revoke it, with limits of its own: %s\n", terminal.Printable(before))
	}
}
