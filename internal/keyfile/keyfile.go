// Package keyfile keeps an Ed25519 key in a file: the key that signs mandates, the public half of it, or
// the key of one agent.
package keyfile

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Load reads a private key that Create saved.
func Load(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("load key: file is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("load key: %w", err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("load key: not an Ed25519 key")
	}
	return key, nil
}

// Create saves a new private key that only the current user can read, and returns its public half.
// It never replaces an existing file: that would break every mandate that depends on the old key.
func Create(path string) (ed25519.PublicKey, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	data, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if err := pem.Encode(file, &pem.Block{Type: "PRIVATE KEY", Bytes: data}); err != nil {
		file.Close()
		return nil, err
	}
	return publicKey, file.Close()
}

// SavePublic saves the public half of a key. It is not a secret, so everyone may read the file. An old file
// is replaced, because it belongs to a key that is not used any more.
func SavePublic(path string, key ed25519.PublicKey) error {
	data, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return err
	}
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: data}), 0o644)
}

// LoadPublic reads a public key that SavePublic saved. A private key is an error: a program that only
// checks signatures must not have one.
func LoadPublic(path string) (ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load public key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("load public key: file is not PEM")
	}
	if block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("load public key: the file has a %q", block.Type)
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("load public key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("load public key: not an Ed25519 key")
	}
	return key, nil
}
