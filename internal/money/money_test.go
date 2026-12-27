package money

import (
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	for text, want := range map[string]Amount{"0.01": 1, "0.10": 10, "49.90": 4990, "100.00": 10000, "9999999.99": 999999999} {
		got, err := Parse(text)
		if err != nil || got != want || got.String() != text {
			t.Errorf("Parse(%q) = %d (%s), %v, want %d", text, got, got, err, want)
		}
	}
	for _, text := range []string{
		"", "0.00", "-5.00", "+5.00", "5", "5.0", "5.000", "5.001", ".50", "05.00", "00.50", "1,000.00", "1e3", "1e3.00",
		" 5.00", "5.00 ", "5.00\n", "5.00 ILS", "0x5.00", "٥.٠٠", "NaN", "10000000.00", "99999999999999999999.00",
	} {
		if got, err := Parse(text); err == nil || got != 0 {
			t.Errorf("Parse(%q) = %d, want an error", text, got)
		}
	}
}

func TestJSON(t *testing.T) {
	type box struct {
		Most Amount `json:"most,omitempty"`
	}
	if text, err := json.Marshal(box{4990}); err != nil || string(text) != `{"most":"49.90"}` {
		t.Errorf("got %s, %v", text, err)
	}
	var b box
	if err := json.Unmarshal([]byte(`{"most":"49.90"}`), &b); err != nil || b.Most != 4990 {
		t.Errorf("got %d, %v", b.Most, err)
	}
	for _, text := range []string{`{"most":49.90}`, `{"most":50}`, `{"most":"50"}`, `{"most":""}`} {
		if err := json.Unmarshal([]byte(text), &b); err == nil {
			t.Errorf("%s was accepted", text)
		}
	}
}
