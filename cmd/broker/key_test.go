package main

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadKey(t *testing.T) {
	_, want, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherKind, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	got, err := loadKey(writeFile(t, toPEM(t, want)))
	if err != nil {
		t.Fatalf("loadKey: %v", err)
	}
	if !got.Equal(want) {
		t.Error("loaded a different key")
	}

	bad := map[string]string{
		"missing file":   filepath.Join(t.TempDir(), "missing.key"),
		"not PEM":        writeFile(t, []byte("hello")),
		"damaged key":    writeFile(t, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})),
		"wrong key type": writeFile(t, toPEM(t, otherKind)),
	}
	for name, path := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := loadKey(path); err == nil {
				t.Error("loadKey returned no error")
			}
		})
	}
}

func toPEM(t *testing.T, key any) []byte {
	t.Helper()
	data, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: data})
}

func writeFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.key")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
