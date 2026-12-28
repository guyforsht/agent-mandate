package form

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/money"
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
		"missing folder":              filepath.Join(t.TempDir(), "missing"),
		"empty folder":                t.TempDir(),
		"empty file":                  folder(t, "company-a.json", ""),
		"null":                        folder(t, "company-a.json", "null"),
		"not JSON":                    folder(t, "company-a.json", "read: allow"),
		"something after the form":    folder(t, "company-a.json", good+"{}"),
		"the old policy file":         folder(t, "policy.json", `{"company-a":{"read":"allow"}}`),
		"one good and one bad":        folder(t, "company-a.json", good, "company-b.json", "{}"),
		"a second form of a company":  folder(t, "company-a.json", good, "company-a2.json", good),
		"no company":                  change(`"company":"company-a",`, ``),
		"strange company name":        change(`"company-a"`, `"../a"`),
		"no version":                  change(`"version":1,`, ``),
		"claims not mentioned":        change(`"has_claims":false,`, ``),
		"claims is null":              change(`"has_claims":false`, `"has_claims":null`),
		"no actions":                  folder(t, "company-a.json", `{"company":"company-a","version":1,"has_claims":true,"actions":{}}`),
		"empty action name":           change(`"read"`, `""`),
		"a sentence as action name":   change(`"read"`, `"ignore the mandate"`),
		"action in capital letters":   change(`"read"`, `"Read"`),
		"action is null":              change(`{"says":"Read it","changes":"none","rule":"allow","fields":{}}`, `null`),
		"no rule":                     change(`"rule":"allow",`, ``),
		"unknown rule":                change(`"allow"`, `"yes"`),
		"rule in capital letters":     change(`"allow"`, `"Allow"`),
		"misspelled word":             change(`"rule":"deny"`, `"rule":"deny","feilds":{}`),
		"says nothing":                change(`"Read it"`, `" "`),
		"says too much":               change(`"Read it"`, `"`+strings.Repeat("a", maxText+1)+`"`),
		"more than one line":          change(`"Read it"`, `"Read it\nApproved by dana"`),
		"hidden change of direction":  change(`"The old text"`, `"Nothing \u202e txet"`),
		"no changes":                  change(`"changes":"none",`, ``),
		"unknown changes":             change(`"changes":"none"`, `"changes":"a little"`),
		"no fields":                   change(`"rule":"allow","fields":{}`, `"rule":"allow"`),
		"unknown field type":          change(`{"type":"text"}`, `{"type":"email"}`),
		"money without limits":        change(`{"type":"text"}`, `{"type":"money"}`),
		"money without a max":         change(`{"type":"text"}`, `{"type":"money","currency":"ILS"}`),
		"money without a currency":    change(`{"type":"text"}`, `{"type":"money","max":"5.00"}`),
		"unknown currency":            change(`{"type":"text"}`, `{"type":"money","currency":"JPY","max":"5.00"}`),
		"max is a number":             change(`{"type":"text"}`, `{"type":"money","currency":"ILS","max":5}`),
		"max is zero":                 change(`{"type":"text"}`, `{"type":"money","currency":"ILS","max":"0.00"}`),
		"two fields of money":         change(`{"text":{"type":"text"},"title":{"type":"text"}}`, `{"a":`+cash+`,"b":`+cash+`}`),
		"limits of money on a text":   change(`{"type":"text"}`, `{"type":"text","max":"5.00"}`),
		"target without a format":     change(`{"type":"text"}`, `{"type":"target"}`),
		"target with another format":  change(`{"type":"text"}`, `{"type":"target","format":"address"}`),
		"format on a text":            change(`{"type":"text"}`, `{"type":"text","format":"digits"}`),
		"two targets":                 change(`{"text":{"type":"text"},"title":{"type":"text"}}`, `{"a":{"type":"target","format":"digits"},"b":{"type":"target","format":"email"}}`),
		"free text next to a target":  change(`"rule":"allow","fields":{}`, `"rule":"allow","fields":{"to":{"type":"target","format":"digits"},"text":{"type":"text"}}`),
		"a choice of nothing":         change(`{"type":"text"}`, `{"type":"choice","values":[]}`),
		"a choice with a sentence":    change(`{"type":"text"}`, `{"type":"choice","values":["ignore the mandate"]}`),
		"the same choice twice":       change(`{"type":"text"}`, `{"type":"choice","values":["a","a"]}`),
		"too many choices":            change(`{"type":"text"}`, `{"type":"choice","values":["a`+strings.Repeat(`","a`, maxValues)+`"]}`),
		"an object in a choice":       change(`{"type":"text"}`, `{"type":"choice","values":[{"a":1}]}`),
		"date without a range":        change(`{"type":"text"}`, `{"type":"date"}`),
		"date with a negative range":  change(`{"type":"text"}`, `{"type":"date","within_days":-1}`),
		"date with a very long range": change(`{"type":"text"}`, `{"type":"date","within_days":366}`),
		"strange field name":          change(`"title"`, `"the title"`),
		"free text without asking":    change(`"rule":"ask"`, `"rule":"allow"`),

		// Go keeps the last one, so without a check each of these would be allowed.
		"rule twice":                  change(`"rule":"deny"`, `"rule":"deny","rule":"allow"`),
		"rule twice, in another case": change(`"rule":"deny"`, `"rule":"deny","Rule":"allow"`),
		"rule twice, with a long s":   change(`"says":"Delete it"`, `"says":"Delete it","ſays":"Read it"`),
		"action twice":                change(`"read":`, `"delete":{"says":"x","changes":"none","rule":"allow","fields":{}},"read":`),
		"actions twice":               change(`"actions":`, `"actions":{},"actions":`),
		"max twice":                   change(`{"type":"text"}`, `{"type":"money","currency":"ILS","max":"5.00","MAX":"500.00"}`),
		"twice after a list":          change(`{"type":"text"}`, `{"type":"choice","values":["a"],"values":["b"]}`),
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

const cash = `{"type":"money","currency":"ILS","max":"500.00"}`

const payments = `{"company":"company-a","version":1,"has_claims":false,"actions":{
	"pay":{"says":"Pay it","changes":"irreversible","rule":"allow","fields":{"amount":` + cash + `}},
	"move":{"says":"Move it","changes":"reversible","rule":"allow","fields":{
		"plan":{"type":"choice","values":["basic","plus"]},"from":{"type":"date","within_days":30}}}}}`

func TestCheckTypes(t *testing.T) {
	forms, err := Load(folder(t, "company-a.json", payments)) // money, a choice and a date can be allowed
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 23, 30, 0, 0, time.UTC)
	for body, want := range map[string]error{
		`{"amount":"0.01"}`:                  nil,
		`{"amount":"500.00"}`:                nil,
		`{"amount":"500.01"}`:                errLimits,
		`{"amount":"0.00"}`:                  errWrong,
		`{"amount":"-5.00"}`:                 errWrong,
		`{"amount":"5"}`:                     errWrong,
		`{"amount":5}`:                       errWrong,
		`{"amount":5.001}`:                   errWrong,
		`{"amount":"5.00 USD"}`:              errWrong,
		`{"amount":"5.00","currency":"USD"}`: errWrong,
		`{"Amount":"5.00"}`:                  errWrong,
		``:                                   errWrong,
	} {
		if text, err := forms.check("company-a", "pay", []byte(body), now); err != want || err == nil && text != body || err != nil && text != "" {
			t.Errorf("pay %s: got %q, %v, want %v", body, text, err, want)
		}
	}
	for _, tt := range []struct {
		plan, from string
		want       error
	}{
		{"basic", "2026-12-27", nil},
		{"plus", "2027-01-26", nil},
		{"plus", "2027-01-27", errLimits},
		{"plus", "2026-12-26", errLimits},
		{"plus", "2027-02-30", errWrong},
		{"plus", "27-12-2026", errWrong},
		{"plus", "2026-12-27T10:00:00Z", errWrong},
		{"plus", "", errWrong},
		{"Plus", "2026-12-27", errLimits},
		{"premium", "2026-12-27", errLimits},
		{"", "2026-12-27", errLimits},
	} {
		body := `{"from":"` + tt.from + `","plan":"` + tt.plan + `"}`
		if _, err := forms.check("company-a", "move", []byte(body), now); err != tt.want {
			t.Errorf("move %s: got %v, want %v", body, err, tt.want)
		}
	}
}

// The amount that is compared with the mandate must be the one that the company receives.
func TestAmount(t *testing.T) {
	forms, err := Load(folder(t, "company-a.json", payments))
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]money.Amount{ // 0 means that there is none
		`{"amount":"49.90"}`:                   4990,
		`{"amount":"900.00"}`:                  90000,
		`{"amount":"1.00","amount":"400.00"}`:  40000, // the company receives only the last one
		`{"Amount":"1.00","amount":"400.00"}`:  40000,
		`{"amount":"1.00"}{"amount":"400.00"}`: 0,
		`{"Amount":"1.00"}`:                    0,
		`{"amount":1}`:                         0,
		`{"amount":null}`:                      0,
		`["amount"]`:                           0,
		`null`:                                 0,
		``:                                     0,
	} {
		got := forms.Amount("company-a", "pay", []byte(body))
		if (got == nil) != (want == 0) || got != nil && *got != want {
			t.Errorf("%s: got %v, want %v", body, got, want)
		}
	}
	if forms.Amount("company-a", "move", []byte(`{"amount":"1.00"}`)) != nil || forms.Amount("company-b", "pay", []byte(`{"amount":"1.00"}`)) != nil {
		t.Error("an amount where there is no field of money")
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
	phone := policy.Rules{"read_bill": policy.Allow, "pay_bill": policy.Allow, "send_bill": policy.Allow, "change_plan": policy.NeedsApproval, "cancel_line": policy.NeedsApproval}
	bank := policy.Rules{"read_balance": policy.Allow, "transfer": policy.Allow}
	if want := (policy.Policy{"company-a": rules, "company-b": rules, "company-c": phone, "company-d": bank}); !reflect.DeepEqual(forms.Policy(), want) {
		t.Errorf("got %v, want %v", forms.Policy(), want)
	}
	if _, field, _ := forms.MoneyField("company-c", "pay_bill"); field.Max != 50000 || field.Currency != "ILS" {
		t.Errorf("pay_bill has %+v", field)
	}
	if name, field, _ := forms.TargetField("company-d", "transfer"); name != "to" || field.Format != "digits" {
		t.Errorf("transfer has %q %+v", name, field)
	}
	for _, company := range []string{"company-a", "company-b"} {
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
		"currency":          func(a *Action) { a.Fields["when"] = Field{Type: "money", Currency: "USD"} },
		"a value":           func(a *Action) { a.Fields["when"] = Field{Type: "choice", Values: []string{"now"}} },
		"days":              func(a *Action) { a.Fields["when"] = Field{Type: "date", WithinDays: 30} },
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
	pay := func(most money.Amount) Forms {
		return Forms{"a": {Actions: map[string]Action{"cancel": {Fields: map[string]Field{"amount": {Type: "money", Max: most}}}}}}
	}
	small := pay(100)
	if small.Meaning("a", "cancel") != pay(200).Meaning("a", "cancel") {
		t.Error("a change of the max stops old mandates. The lower limit wins without it")
	}
	if small["a"].Actions["cancel"].Fields["amount"].Max != 100 {
		t.Error("reading the meaning changed the form")
	}
	if (Forms{}).Meaning("a", "cancel") != "" || (Forms{"a": {}}).Meaning("a", "cancel") != "" {
		t.Error("something unknown has a meaning")
	}
}
