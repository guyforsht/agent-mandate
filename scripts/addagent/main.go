// Command addagent creates the key pair of one agent. The agent signs its requests with the private
// key, and the person writes the public key in the mandate.
// Run it once for each agent, from the project folder: go run ./scripts/addagent agent-1
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"

	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/mandate"
)

const secretsDir = "secrets"

var safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`) // it becomes a file name

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/addagent <name>")
	}
	private, public, err := addAgent(secretsDir, os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("saved the private key in %s and the public key in %s\n", private, public)
}

func addAgent(dir, name string) (private, public string, err error) {
	if !safeName.MatchString(name) {
		return "", "", fmt.Errorf("the name %q may have only small letters, digits and -", name)
	}
	private, public = filepath.Join(dir, name+".key"), filepath.Join(dir, name+".pub")
	key, err := keyfile.Create(private)
	if err != nil {
		return "", "", err
	}
	// Not a secret, so everyone may read it.
	return private, public, os.WriteFile(public, []byte(mandate.FormatAgentKey(key)+"\n"), 0o644)
}
