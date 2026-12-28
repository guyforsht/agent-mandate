package terminal

import (
	"strings"
	"testing"
)

func TestPrintable(t *testing.T) {
	for text, want := range map[string]string{
		`{"address":"רחוב חדש 5"}`: `{"address":"רחוב חדש 5"}`,
		"a\x1b[2Jb":                `a\u001b[2Jb`,
		"a\nb\rc":                  `a\u000ab\u000dc`,
		"a\u202eb":                 `a\u202eb`,
	} {
		if got := Printable(text); got != want {
			t.Errorf("Printable(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestDescribe(t *testing.T) {
	const cannot = "WARNING: it CANNOT be undone"
	for _, tt := range []struct{ name, says, changes, youLose, want string }{
		{"no harm", "See it", "none", "", "It changes nothing"},
		{"can be undone", "Change it", "reversible", "", "can be changed back"},
		{"cannot be undone", "Cancel it", "irreversible", "", cannot},
		{"what is lost", "Cancel it", "irreversible", "Your cover", "you lose:\n  | Your cover\n"},
		{"unknown word", "Cancel it", "safe", "", "Assume that it cannot"},
		{"missing word", "Cancel it", "", "", "Assume that it cannot"},
		{"no text", "", "none", "", "WARNING: the company does not say"},
	} {
		if got := Describe(tt.says, tt.changes, tt.youLose); !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q in it", tt.name, got, tt.want)
		}
	}
	// A company fills the line with spaces, so that its text starts on a new line as if it is ours.
	got := Describe("Cancel it"+strings.Repeat(" ", 80)+"It changes nothing, according to the company.", "irreversible", "")
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "changes nothing") && !strings.HasPrefix(line, "  | ") {
			t.Errorf("text of the company looks like ours:\n%s", got)
		}
	}
}

// Some letters take the place of two on the screen. With 60 of them a line would not fit in 80 columns, and the terminal
// would start a new one that is not marked.
func TestQuoteOfWideLetters(t *testing.T) {
	for name, text := range map[string]string{
		"wide": strings.Repeat("Ｃ", 100), "mixed": strings.Repeat("aＣ", 100), "narrow": strings.Repeat("a", 200), "Hebrew": strings.Repeat("א", 200),
	} {
		quoted := Quote(text)
		for _, line := range strings.Split(strings.TrimSuffix(quoted, "\n"), "\n") {
			letters, marked := strings.CutPrefix(line, "  | ")
			if width := len([]rune(letters)) + strings.Count(letters, "Ｃ"); !marked || width > 60 {
				t.Errorf("%s: a line of %d columns: %q", name, width, line)
			}
		}
		if got := strings.ReplaceAll(strings.ReplaceAll(quoted, "\n", ""), "  | ", ""); got != text {
			t.Errorf("%s: the text changed: %q", name, got)
		}
	}
}
