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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"agent-mandate/internal/policy"
)

// maxText is the longest text of a company that a person has to read.
const maxText = 200

// name is what an action or a field may be called. A name reaches logs, addresses and agents, so it has no room
// for a sentence.
var name = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// companyName is what a company may be called. It is also the name of its file.
var companyName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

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

// Field is one detail of an action.
type Field struct {
	Type string `json:"type"` // only "text" for now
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
	for field, f := range a.Fields {
		if !name.MatchString(field) {
			return fmt.Errorf("%q cannot be the name of a field", field)
		}
		if f.Type != "text" {
			return fmt.Errorf("the type of %s is %q, want text", field, f.Type)
		}
		if outcome == policy.Allow {
			// We cannot check what a free text says, so only the person can.
			return fmt.Errorf("%s is free text, so the rule cannot be allow", field)
		}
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
// It reads one value, and calls itself for an object inside an object. A form has no lists.
func noRepeats(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') { // anything else has nothing inside
		return err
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
// The rule is not in it: the stricter one of the form and the mandate always wins, so a change there is safe. The hash is
// not cut to a shorter one, because the company writes both the old text and the new one, and could look for two that match.
func (f Forms) Meaning(company, action string) string {
	a, known := f[company].Actions[action]
	if !known {
		return ""
	}
	a.Rule = ""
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
