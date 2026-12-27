package keyfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublic(t *testing.T) {
	dir := t.TempDir()
	private, public := filepath.Join(dir, "signing.key"), filepath.Join(dir, "signing.pub")
	want, err := Create(private)
	if err != nil {
		t.Fatal(err)
	}
	if err := SavePublic(public, want); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadPublic(public); err != nil || !got.Equal(want) {
		t.Errorf("got %v, %v", got, err)
	}

	bad := filepath.Join(dir, "bad.pub")
	if err := os.WriteFile(bad, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"missing": public + "x", "not PEM": bad, "the private key": private} {
		if _, err := LoadPublic(path); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := Load(public); err == nil {
		t.Error("a public key was accepted as a private key")
	}
}
