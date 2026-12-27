package form

import (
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

func TestUnknownAction(t *testing.T) {
	if _, err := (Forms{"company-a": {}}).Check("company-a", "new_action", nil); err == nil {
		t.Error("an action that we do not know was accepted")
	}
}
