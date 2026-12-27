// Command addcompany creates the secret that a company uses to read its alerts.
// Run it once for each company, from the project folder: go run ./scripts/addcompany company-a
// The secret does not let a company do anything else.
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
	companiesPath = "keys/companies.json" // belongs to the broker: names and hashes
	secretsDir    = "secrets"             // the secrets themselves
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/addcompany <name>")
	}
	path, err := addCompany(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("saved the secret in", path)
}

func addCompany(name string) (string, error) {
	for _, dir := range []string{filepath.Dir(companiesPath), secretsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	secret := rand.Text()
	// The list of companies has the same form as the list of people. Add also checks the name.
	if err := person.Add(companiesPath, name, secret); err != nil {
		return "", err
	}
	// A name has no dot, so this can never be the file of a person with the same name.
	path := filepath.Join(secretsDir, name+".alerts.secret")
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
