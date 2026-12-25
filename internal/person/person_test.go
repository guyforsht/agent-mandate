package person

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	danaSecret  = "test-secret-of-dana"
	yossiSecret = "test-secret-of-yossi"
)

func newFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "people.json")
	for name, secret := range map[string]string{"dana": danaSecret, "yossi": yossiSecret} {
		if err := Add(path, name, secret); err != nil {
			t.Fatalf("Add(%q): %v", name, err)
		}
	}
	return path
}

func TestIdentify(t *testing.T) {
	list, err := Load(newFile(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	tests := []struct {
		name, secret, want string // want is empty when nobody should be recognized
	}{
		{"dana", danaSecret, "dana"},
		{"yossi", yossiSecret, "yossi"},
		{"unknown secret", "something-else", ""},
		{"a name is not a secret", "dana", ""},
		{"a stolen hash is not a secret", hash(danaSecret), ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := list.Identify(tt.secret)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("Identify = %q, %v; want %q", got, ok, tt.want)
			}
		})
	}
}

func TestFileDoesNotContainSecrets(t *testing.T) {
	data, err := os.ReadFile(newFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), danaSecret) {
		t.Error("the file contains the secret itself")
	}
}

func TestAddRejects(t *testing.T) {
	path := newFile(t)
	tests := []struct{ name, person, secret string }{
		{"existing person", "dana", "new-secret"},
		{"empty name", "", "new-secret"},
		{"name that is a path", "../dana", "new-secret"},
		{"empty secret", "noa", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Add(path, tt.person, tt.secret); err == nil {
				t.Error("Add returned no error")
			}
		})
	}

	list, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, _ := list.Identify(danaSecret); got != "dana" {
		t.Errorf("dana's first secret stopped working: got %q", got)
	}
}

func TestLoadRejectsBadFile(t *testing.T) {
	h := hash(danaSecret)
	tests := []struct{ name, content string }{
		{"not JSON", "hello"},
		{"null", "null"},
		{"bad hash", `{"dana":"123"}`},
		{"empty name", `{"":"` + h + `"}`},
		{"same secret twice", `{"dana":"` + h + `","yossi":"` + h + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "people.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Error("Load returned no error")
			}
		})
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("Load of a missing file returned no error")
	}
}
