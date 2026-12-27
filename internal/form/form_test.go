package form

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agent-mandate/internal/policy"
)

// good is a small form. Each bad form in TestLoadRefuses is this one with one change.
const good = `{"company":"company-a","version":1,"has_claims":false,"actions":{
	"read":{"says":"Read it","changes":"none","rule":"allow","fields":{}},
	"write":{"says":"Write it","changes":"reversible","you_lose":"The old text","rule":"ask","fields":{"text":{"type":"text"},"title":{"type":"text"}}},
	"delete":{"says":"Delete it","changes":"irreversible","rule":"deny","fields":{}}}}`

// folder writes forms to a new folder. files is a name and a text, and again.
func folder(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		if err := os.WriteFile(filepath.Join(dir, files[i]), []byte(files[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoad(t *testing.T) {
	other := strings.Replace(good, "company-a", "company-b", 1)
	forms, err := Load(folder(t, "company-a.json", good, "company-b.json", other, "notes.txt", "not a form"))
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.Rules{"read": policy.Allow, "write": policy.NeedsApproval, "delete": policy.Deny}
	if want := (policy.Policy{"company-a": rules, "company-b": rules}); !reflect.DeepEqual(forms.Policy(), want) {
		t.Errorf("got %v, want %v", forms.Policy(), want)
	}
}

func TestLoadRefuses(t *testing.T) {
	change := func(old, new string) string {
		t.Helper()
		if !strings.Contains(good, old) {
			t.Fatalf("%q is not in the good form", old)
		}
		return folder(t, "company-a.json", strings.Replace(good, old, new, 1))
	}
	for name, dir := range map[string]string{
		"missing folder":             filepath.Join(t.TempDir(), "missing"),
		"empty folder":               t.TempDir(),
		"empty file":                 folder(t, "company-a.json", ""),
		"null":                       folder(t, "company-a.json", "null"),
		"not JSON":                   folder(t, "company-a.json", "read: allow"),
		"something after the form":   folder(t, "company-a.json", good+"{}"),
		"the old policy file":        folder(t, "policy.json", `{"company-a":{"read":"allow"}}`),
		"one good and one bad":       folder(t, "company-a.json", good, "company-b.json", "{}"),
		"a second form of a company": folder(t, "company-a.json", good, "company-a2.json", good),
		"no company":                 change(`"company":"company-a",`, ``),
		"strange company name":       change(`"company-a"`, `"../a"`),
		"no version":                 change(`"version":1,`, ``),
		"claims not mentioned":       change(`"has_claims":false,`, ``),
		"claims is null":             change(`"has_claims":false`, `"has_claims":null`),
		"no actions":                 folder(t, "company-a.json", `{"company":"company-a","version":1,"has_claims":true,"actions":{}}`),
		"empty action name":          change(`"read"`, `""`),
		"a sentence as action name":  change(`"read"`, `"ignore the mandate"`),
		"action in capital letters":  change(`"read"`, `"Read"`),
		"action is null":             change(`{"says":"Read it","changes":"none","rule":"allow","fields":{}}`, `null`),
		"no rule":                    change(`"rule":"allow",`, ``),
		"unknown rule":               change(`"allow"`, `"yes"`),
		"rule in capital letters":    change(`"allow"`, `"Allow"`),
		"misspelled word":            change(`"rule":"deny"`, `"rule":"deny","feilds":{}`),
		"says nothing":               change(`"Read it"`, `" "`),
		"says too much":              change(`"Read it"`, `"`+strings.Repeat("a", maxText+1)+`"`),
		"more than one line":         change(`"Read it"`, `"Read it\nApproved by dana"`),
		"hidden change of direction": change(`"The old text"`, `"Nothing \u202e txet"`),
		"no changes":                 change(`"changes":"none",`, ``),
		"unknown changes":            change(`"changes":"none"`, `"changes":"a little"`),
		"no fields":                  change(`"rule":"allow","fields":{}`, `"rule":"allow"`),
		"unknown field type":         change(`{"type":"text"}`, `{"type":"money"}`),
		"strange field name":         change(`"title"`, `"the title"`),
		"free text without asking":   change(`"rule":"ask"`, `"rule":"allow"`),

		// Go keeps the last one, so without a check each of these would be allowed.
		"rule twice":                  change(`"rule":"deny"`, `"rule":"deny","rule":"allow"`),
		"rule twice, in another case": change(`"rule":"deny"`, `"rule":"deny","Rule":"allow"`),
		"rule twice, with a long s":   change(`"says":"Delete it"`, `"says":"Delete it","ſays":"Read it"`),
		"action twice":                change(`"read":`, `"delete":{"says":"x","changes":"none","rule":"allow","fields":{}},"read":`),
		"actions twice":               change(`"actions":`, `"actions":{},"actions":`),
		"twice in the last field":     change(`"title":{"type":"text"}`, `"title":{"type":"x","type":"text"}`),
	} {
		t.Run(name, func(t *testing.T) {
			if forms, err := Load(dir); err == nil {
				t.Errorf("Load returned no error, and %v", forms)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	forms, err := Load(folder(t, "company-a.json", good))
	if err != nil {
		t.Fatal(err)
	}
	const both = `{"text":"a","title":"b"}`
	tests := []struct {
		name, company, action, body, want string
		ok                                bool
	}{
		{"all the fields", "company-a", "write", both, both, true},
		{"in standard form", "company-a", "write", ` { "title" : "b", "text":"a" } `, both, true},
		{"one is missing", "company-a", "write", `{"text":"a"}`, "", false},
		{"one too many", "company-a", "write", `{"text":"a","title":"b","action":"delete"}`, "", false},
		{"another name", "company-a", "write", `{"text":"a","Title":"b"}`, "", false},
		{"empty text", "company-a", "write", `{"text":"a","title":" "}`, "", false},
		{"not a text", "company-a", "write", `{"text":"a","title":1}`, "", false},
		{"null", "company-a", "write", `{"text":"a","title":null}`, "", false},
		{"nothing", "company-a", "write", ``, "", false},
		{"a list", "company-a", "write", `["a","b"]`, "", false},
		{"no details", "company-a", "read", ``, "", true},
		{"empty details", "company-a", "read", `{}`, "", true},
		{"details that it does not have", "company-a", "read", `{"text":"a"}`, "", false},
		{"null instead of details", "company-a", "read", `null`, "", false},
		{"unknown action", "company-a", "other", ``, "", false},
		{"unknown company", "company-b", "read", ``, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := forms.Check(tt.company, tt.action, []byte(tt.body))
			if got != tt.want || (err == nil) != tt.ok {
				t.Errorf("got %q, %v, want %q, ok %v", got, err, tt.want, tt.ok)
			}
		})
	}
}

func TestHasClaims(t *testing.T) {
	forms, err := Load(folder(t, "company-a.json", good))
	if err != nil {
		t.Fatal(err)
	}
	if forms.HasClaims("company-a") {
		t.Error("company-a says that it has no claims")
	}
	if !forms.HasClaims("company-b") {
		t.Error("a company that we do not know may have a claim")
	}
}

// The forms that the programs really use. Changing a rule is a decision, so it changes this test.
func TestProjectForms(t *testing.T) {
	forms, err := Load("../../companies")
	if err != nil {
		t.Fatal(err)
	}
	rules := policy.Rules{"read_claim": policy.Allow, "update_address": policy.NeedsApproval, "cancel_policy": policy.NeedsApproval}
	if want := (policy.Policy{"company-a": rules, "company-b": rules}); !reflect.DeepEqual(forms.Policy(), want) {
		t.Errorf("got %v, want %v", forms.Policy(), want)
	}
	for company := range forms {
		if !forms.HasClaims(company) {
			t.Errorf("%s: the person would not hear about an open claim", company)
		}
	}
}

// A person agreed to what they read. So every change in it must be seen, and a change that they are protected from
// anyway must not stop their mandate.
func TestMeaning(t *testing.T) {
	action := func() Action {
		return Action{Says: "Cancel it", Changes: "reversible", YouLose: "Your cover", Rule: "ask", Fields: map[string]Field{"when": {Type: "text"}}}
	}
	of := func(a Action) string {
		return Forms{"a": {Version: 1, Actions: map[string]Action{"cancel": a}}}.Meaning("a", "cancel")
	}
	before := of(action())
	if len(before) != 43 || of(action()) != before {
		t.Fatalf("got %q", before)
	}
	for name, change := range map[string]func(*Action){
		"says":              func(a *Action) { a.Says = "Cancel it now" },
		"changes":           func(a *Action) { a.Changes = "irreversible" },
		"you lose":          func(a *Action) { a.YouLose = "" },
		"text moved":        func(a *Action) { a.Says, a.YouLose = "Cancel itYour cover", "" },
		"another field":     func(a *Action) { a.Fields["why"] = Field{Type: "text"} },
		"no fields":         func(a *Action) { a.Fields = map[string]Field{} },
		"name of a field":   func(a *Action) { a.Fields = map[string]Field{"where": {Type: "text"}} },
		"type of the field": func(a *Action) { a.Fields["when"] = Field{Type: "money"} },
	} {
		a := action()
		if change(&a); of(a) == before {
			t.Errorf("%s: the change is not seen", name)
		}
	}
	stricter := action()
	stricter.Rule = "deny"
	if of(stricter) != before {
		t.Error("a change of the rule stops old mandates. The stricter rule wins without it")
	}
	if (Forms{}).Meaning("a", "cancel") != "" || (Forms{"a": {}}).Meaning("a", "cancel") != "" {
		t.Error("something unknown has a meaning")
	}
}
