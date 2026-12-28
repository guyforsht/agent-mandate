package form

import (
	"encoding/json"
	"testing"
)

// Whatever the agent writes, dana sees exactly what the company will receive.
func TestClean(t *testing.T) {
	for body, want := range map[string]string{
		"":                                       "",
		" \n ":                                   "",
		`{}`:                                     `{}`,
		`{"address":"good","address":"b"}`:       `{"address":"b"}`,
		`{"address":"\u05d7\u05d9\u05e4\u05d4"}`: `{"address":"חיפה"}`,
		`{"n":12345678901234567890}`:             `{"n":12345678901234567890}`,
	} {
		if got, err := clean([]byte(body)); err != nil || got != want {
			t.Errorf("clean(%s) = %s, %v, want %s", body, got, err, want)
		}
	}
}

// There is only one way to write each target. Otherwise the same one could look new, or a new one could look the same.
func TestTarget(t *testing.T) {
	formsWith := func(format string) Forms {
		return Forms{"company-a": {Actions: map[string]Action{
			"send": {Fields: map[string]Field{"to": {Type: "target", Format: format}}},
			"read": {Fields: map[string]Field{"text": {Type: "text"}}},
		}}}
	}
	for format, values := range map[string]struct{ good, bad []string }{
		"digits": {[]string{"1111", "01111", "12345678901234567890"},
			[]string{"", "111", " 1111", "1111 ", "1111\n", "11-11", "١١١١", "１１１１", "123456789012345678901", "1111a"}},
		"email": {[]string{"office@accountant.example", "a.b+c_d-e@mail.co.example"},
			[]string{"", "Office@accountant.example", "office@accountant", "office accountant.example", "office@аccountant.example", // the last one has a Cyrillic letter
				"office@accountant.example,x@evil.example", "Dana <a@b.example>", ".a@b.example", "a@-b.example", "a@b..example", "a@b.example\n"}},
		"phone": {[]string{"+972500000000"}, []string{"", "0500000000", "972500000000", "+972-50-0000000", "+0972500000000", "+972 500000000", "+123"}},
	} {
		forms := formsWith(format)
		for _, value := range values.good {
			body := toBody(t, "to", value)
			if _, err := forms.Check("company-a", "send", body); err != nil || forms.Target("company-a", "send", body) != value {
				t.Errorf("%s %q was refused: %v", format, value, err)
			}
		}
		for _, value := range values.bad {
			body := toBody(t, "to", value)
			if _, err := forms.Check("company-a", "send", body); err == nil || forms.Target("company-a", "send", body) != "" {
				t.Errorf("%s %q was accepted", format, value)
			}
		}
	}

	forms := formsWith("digits")
	for body, want := range map[string]string{
		`{"to":"1111","to":"9999"}`: "9999", // what the company receives
		`{"to":["1111"]}`:           "", `{"to":1111}`: "", `{"To":"1111"}`: "", ``: "", `{`: "",
	} {
		if got := forms.Target("company-a", "send", []byte(body)); got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
	if forms.Target("company-a", "read", []byte(`{"text":"1111"}`)) != "" || forms.Target("company-b", "send", []byte(`{"to":"1111"}`)) != "" {
		t.Error("a target where there is no field for it")
	}
	if formsWith("unknown").Target("company-a", "send", []byte(`{"to":"1111"}`)) != "" {
		t.Error("a format that we do not know accepted a value")
	}
}

func toBody(t *testing.T, field, value string) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]string{field: value})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestUnknownAction(t *testing.T) {
	if _, err := (Forms{"company-a": {}}).Check("company-a", "new_action", nil); err == nil {
		t.Error("an action that we do not know was accepted")
	}
}
