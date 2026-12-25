package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteNewKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "signing.key")
	if err := writeNewKey(path); err != nil {
		t.Fatalf("writeNewKey: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("file permissions = %o, want 600", got)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(before)
	if block == nil {
		t.Fatal("file is not PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	if _, ok := key.(ed25519.PrivateKey); !ok {
		t.Errorf("key type = %T, want ed25519.PrivateKey", key)
	}

	// A second run must fail and leave the first key as it was.
	if err := writeNewKey(path); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second run: error = %v, want %v", err, fs.ErrExist)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("second run changed the existing key")
	}
}
