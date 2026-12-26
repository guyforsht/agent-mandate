package main

import (
	"os"
	"strings"
	"testing"

	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/mandate"
)

func TestAddAgent(t *testing.T) {
	dir := t.TempDir()
	private, public, err := addAgent(dir, "agent-1")
	if err != nil {
		t.Fatal(err)
	}
	key, err := keyfile.Load(private)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(public)
	if err != nil {
		t.Fatal(err)
	}
	got, err := mandate.ParseAgentKey(strings.TrimSpace(string(text)))
	if err != nil || !got.Equal(key.Public()) {
		t.Errorf("the two files are not a pair: %v", err)
	}
	if _, _, err := addAgent(dir, "agent-1"); err == nil {
		t.Error("a second run replaced the key")
	}
	for _, name := range []string{"", "../agent", "a/b", "-x"} {
		if _, _, err := addAgent(dir, name); err == nil {
			t.Errorf("accepted the name %q", name)
		}
	}
}
