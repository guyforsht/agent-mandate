// Command genkey creates the private key that the broker signs mandates with.
// Run it once, from the project folder: go run ./scripts/genkey
package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const keyPath = "keys/signing.key"

func main() {
	if err := writeNewKey(keyPath); err != nil {
		log.Fatalf("create key: %v", err)
	}
	fmt.Println("created", keyPath)
}

// writeNewKey saves a new private key that only the current user can read.
// It never replaces an existing file: that would break every mandate already signed.
func writeNewKey(path string) error {
	_, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	data, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := pem.Encode(file, &pem.Block{Type: "PRIVATE KEY", Bytes: data}); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
