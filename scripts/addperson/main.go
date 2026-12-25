// Command addperson registers a person with the broker and creates their secret.
// Run it once for each person, from the project folder: go run ./scripts/addperson dana
package main

import (
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"agent-mandate/internal/person"
)

const (
	peoplePath = "keys/people.json" // belongs to the broker: names and hashes
	secretsDir = "secrets"          // belongs to the people: the secrets themselves
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/addperson <name>")
	}
	path, err := addPerson(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("saved the secret in", path)
}

func addPerson(name string) (string, error) {
	for _, dir := range []string{filepath.Dir(peoplePath), secretsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}

	secret := rand.Text()
	// Register first: this also checks that the name is safe to use in a file name.
	if err := person.Add(peoplePath, name, secret); err != nil {
		return "", err
	}
	// The secret is saved and not printed, so it does not stay on the screen or in logs.
	path := filepath.Join(secretsDir, name+".secret")
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
