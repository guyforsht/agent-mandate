package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/proof"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	key, mandateFile, empty := filepath.Join(dir, "agent.key"), filepath.Join(dir, "mandate.json"), filepath.Join(dir, "empty.json")
	public, err := keyfile.Create(key)
	if err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{mandateFile: `{"id":"m-1","mandate":"the-mandate"}`, empty: `{"error":"no"}`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out bytes.Buffer
	if err := run([]string{key, mandateFile, "POST", "/x"}, strings.NewReader("{}"), &out); err != nil {
		t.Fatal(err)
	}
	want := proof.Request{Method: "POST", URI: "/x", Body: []byte("{}"), Mandate: "the-mandate"}
	if _, _, err := proof.Verify(strings.TrimSpace(out.String()), want, public, time.Now()); err != nil {
		t.Errorf("Verify: %v", err)
	}

	for name, args := range map[string][]string{
		"no arguments": nil,
		"no key":       {filepath.Join(dir, "none"), mandateFile, "POST", "/x"},
		"not a key":    {mandateFile, mandateFile, "POST", "/x"},
		"no file":      {key, filepath.Join(dir, "none"), "POST", "/x"},
		"no mandate":   {key, empty, "POST", "/x"},
	} {
		out.Reset()
		if err := run(args, strings.NewReader(""), &out); err == nil || out.Len() != 0 {
			t.Errorf("%s: error = %v, printed %q", name, err, &out)
		}
	}
}
