// Package form reads the form of each company: which actions a company offers to agents, which details each
// action needs, and what happens when an agent asks for it. A new company or action is a change in a file, and
// not in the code of the broker or the authority.
package form

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"agent-mandate/internal/money"
	"agent-mandate/internal/policy"
)

// maxValues is how many values a choice can have, so that a person can read them all.
const maxValues = 20

// maxText is the longest text of a company that a person has to read.
const maxText = 200

// name is what an action or a field may be called. A name reaches logs, addresses and agents, so it has no room
// for a sentence.
var name = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// companyName is what a company may be called. It is also the name of its file.
var companyName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// formats are the ways to write a target. Each one leaves only one way to write the same target, because a target is compared
// with the list of the person letter by letter. A street address is not here: people write the same one in many ways.
var formats = map[string]*regexp.Regexp{
	"digits": regexp.MustCompile(`^[0-9]{4,20}$`),
	"email":  regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,38}[a-z0-9])?@([a-z0-9]([a-z0-9-]{0,28}[a-z0-9])?\.){1,3}[a-z]{2,20}$`),
	"phone":  regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`),
}

// rules are the words that a form may use for what happens with an action.
var rules = map[string]policy.Outcome{"deny": policy.Deny, "ask": policy.NeedsApproval, "allow": policy.Allow}

// Form is what one company fills in.
type Form struct {
	Company   string            `json:"company"`
	Version   int               `json:"version"`    // the company raises it with every change
	HasClaims *bool             `json:"has_claims"` // whether to look for an open claim before the person is asked
	Actions   map[string]Action `json:"actions"`
}

// Action is one thing that an agent can ask for.
type Action struct {
	Says    string           `json:"says"`     // for the person, in the words of the company
	Changes string           `json:"changes"`  // "none", "reversible" or "irreversible"
	YouLose string           `json:"you_lose"` // for the person. Empty if nothing is lost
	Rule    string           `json:"rule"`     // "allow", "ask" or "deny"
	Fields  map[string]Field `json:"fields"`   // the details. All of them are needed, and nothing else is accepted
}

// Field is one detail of an action. A company chooses the names of its fields, and each type from a short list. This is
// how we can check the requests of a company that we never saw before.
type Field struct {
	Type       string       `json:"type"`                  // "text", "money", "choice", "date" or "target"
	Currency   string       `json:"currency,omitempty"`    // of money. The agent does not send it
	Max        money.Amount `json:"max,omitempty"`         // of money, for one request, also after a yes of the person
	Values     []string     `json:"values,omitempty"`      // of a choice
	WithinDays int          `json:"within_days,omitempty"` // of a date: from today until this number of days
	// Format is how a target is written: "digits", "email" or "phone". A target says to whom or to where something goes. The
	// person lists the ones that they know in the mandate, and they are asked about any other.
	Format string `json:"format,omitempty"`
}

// Forms holds the form of each company, by its name. A company that is not here offers nothing.
type Forms map[string]Form

// Load reads every form in a folder. One bad form is an error, so that no program starts with half of the rules.
func Load(folder string) (Forms, error) {
	paths, err := filepath.Glob(filepath.Join(folder, "*.json"))
	if err != nil {
		return nil, fmt.Errorf("load forms: %w", err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("load forms: no form in %q", folder)
	}
	forms := Forms{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("load forms: %w", err)
		}
		f, err := read(data)
		if err != nil {
			return nil, fmt.Errorf("load form %s: %w", path, err)
		}
		if filepath.Base(path) != f.Company+".json" { // so there cannot be two forms for one company
			return nil, fmt.Errorf("load form %s: it is the form of %q", path, f.Company)
		}
		forms[f.Company] = f
	}
	return forms, nil
}

func read(data []byte) (Form, error) {
	var f Form
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields() // a misspelled "rule" must not be ignored in silence
	if err := decoder.Decode(&f); err != nil {
		return Form{}, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return Form{}, errors.New("there is something after the form")
	}
	if err := noRepeats(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return Form{}, err
	}
	return f, f.validate()
}

func (f Form) validate() error {
	if !companyName.MatchString(f.Company) {
		return fmt.Errorf("%q cannot be the name of a company", f.Company)
	}
	if f.Version < 1 {
		return errors.New("version must be 1 or more")
	}
	if f.HasClaims == nil { // a guess could hide an open claim from the person
		return errors.New("has_claims is missing")
	}
	if len(f.Actions) == 0 {
		return errors.New("there are no actions")
	}
	for action, a := range f.Actions {
		if !name.MatchString(action) {
			return fmt.Errorf("%q cannot be the name of an action", action)
		}
		if err := a.validate(); err != nil {
			return fmt.Errorf("%s: %w", action, err)
		}
	}
	return nil
}

func (a Action) validate() error {
	if strings.TrimSpace(a.Says) == "" {
		return errors.New("says is missing")
	}
	if !readable(a.Says) || !readable(a.YouLose) {
		return fmt.Errorf("a text must be one line of at most %d letters, with no hidden characters", maxText)
	}
	switch a.Changes {
	case "none", "reversible", "irreversible":
	default:
		return fmt.Errorf("changes is %q, want none, reversible or irreversible", a.Changes)
	}
	outcome, known := rules[a.Rule]
	if !known {
		return fmt.Errorf("rule is %q, want allow, ask or deny", a.Rule)
	}
	if a.Fields == nil {
		return errors.New("fields is missing. Write {} if the action has no details")
	}
	amounts, targets := 0, 0
	for field, f := range a.Fields {
		if !name.MatchString(field) {
			return fmt.Errorf("%q cannot be the name of a field", field)
		}
		if err := f.validate(); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		if f.Type == "money" {
			amounts++
		}
		if f.Type == "target" {
			targets++
		}
		if f.Type == "text" && outcome == policy.Allow {
			// We cannot check what a free text says, so only the person can.
			return fmt.Errorf("%s is free text, so the rule cannot be allow", field)
		}
	}
	if amounts > 1 { // the limit of a person is for one amount
		return errors.New("an action can have only one field of money")
	}
	if targets > 1 { // the list of a person is for one target
		return errors.New("an action can have only one target")
	}
	return nil
}

// validate checks that a field has what its type needs, and nothing of another type: a "max" that does nothing would look
// like a limit.
func (f Field) validate() error {
	want := Field{Type: f.Type}
	switch f.Type {
	case "text":
	case "money":
		if !slices.Contains(money.Currencies, f.Currency) || f.Max <= 0 {
			return fmt.Errorf("money needs a max, and a currency from %v", money.Currencies)
		}
		want.Currency, want.Max = f.Currency, f.Max
	case "choice":
		if len(f.Values) == 0 || len(f.Values) > maxValues {
			return fmt.Errorf("a choice needs between 1 and %d values", maxValues)
		}
		for i, value := range f.Values {
			if !name.MatchString(value) || slices.Contains(f.Values[:i], value) {
				return fmt.Errorf("%q cannot be a value here", value)
			}
		}
		want.Values = f.Values
	case "date":
		if f.WithinDays < 1 || f.WithinDays > 365 {
			return errors.New("a date needs within_days, from 1 to 365")
		}
		want.WithinDays = f.WithinDays
	case "target":
		if formats[f.Format] == nil {
			return fmt.Errorf("a target needs a format from %v", slices.Sorted(maps.Keys(formats)))
		}
		want.Format = f.Format
	default:
		return fmt.Errorf("the type is %q, want text, money, choice, date or target", f.Type)
	}
	if !reflect.DeepEqual(f, want) {
		return fmt.Errorf("something here does not belong to the type %s", f.Type)
	}
	return nil
}

// readable tells whether a person sees all of a text. Unicode has characters that hide a part of it, or
// show it in another order.
func readable(text string) bool {
	for _, r := range text {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return len([]rune(text)) <= maxText
}

// noRepeats returns an error if a name is written twice in one object. Go would keep only the last one, so a
// "deny" that a person sees in the file could have no effect. Go also reads "Rule" as "rule", so
// the size of the letters does not count.
// It reads one value, and calls itself for what is inside an object or a list.
func noRepeats(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token == json.Delim('[') {
		for decoder.More() {
			if err := noRepeats(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token() // the closing ]
		return err
	}
	if token != json.Delim('{') { // anything else has nothing inside
		return nil
	}
	seen := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key := strings.ToLower(strings.ToUpper(fmt.Sprint(token))) // both, as Go compares: "ſ" is also an "s"
		if seen[key] {
			return fmt.Errorf("%q is written twice", token)
		}
		seen[key] = true
		if err := noRepeats(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token() // the closing }
	return err
}

// Meaning returns a fingerprint of everything in an action that a person reads before they agree, or that the agent
// can fill in. A person agrees to this, and not to a name. If the action or the company is not here, it returns "".
//
// The rule and the max of money are not in it: the stricter one of the form and the mandate always wins, and a mandate
// always has both, so a change there is safe. The hash is
// not cut to a shorter one, because the company writes both the old text and the new one, and could look for two that match.
func (f Forms) Meaning(company, action string) string {
	a, known := f[company].Actions[action]
	if !known {
		return ""
	}
	a.Rule = ""
	a.Fields = maps.Clone(a.Fields) // otherwise the next lines would change the form itself
	for name, f := range a.Fields {
		f.Max = 0
		a.Fields[name] = f
	}
	text, err := json.Marshal(a) // JSON marks where each text ends, and always writes the fields in the same order
	if err != nil {
		return "" // and then every request is denied
	}
	sum := sha256.Sum256(text)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Policy returns the rule of each action at each company.
func (f Forms) Policy() policy.Policy {
	p := policy.Policy{}
	for company, form := range f {
		p[company] = policy.Rules{}
		for action, a := range form.Actions {
			p[company][action] = rules[a.Rule]
		}
	}
	return p
}

// HasClaims tells whether this company has claims that the person should hear about. If we do not know the
// company, the answer is yes, and then the person is told that the claim could not be checked.
func (f Forms) HasClaims(company string) bool {
	form, known := f[company]
	return !known || form.HasClaims == nil || *form.HasClaims
}
