package store

import (
	"os"
	"path/filepath"
	"testing"
)

// An existing database with nothing in it lost its revokes, so the broker must not start with it.
func TestEmptyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := Start(path); err == nil {
		s.Close()
		t.Error("an empty database was accepted")
	}
}
