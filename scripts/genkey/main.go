// Command genkey creates the key pair of the mandates: the private key signs them, and the public key checks them.
// Run it once, from the project folder: go run ./scripts/genkey
package main

import (
	"fmt"
	"log"

	"agent-mandate/internal/keyfile"
)

const (
	keyPath    = "keys/signing.key"
	publicPath = "keys/signing.pub"
)

func main() {
	public, err := keyfile.Create(keyPath)
	if err != nil {
		log.Fatalf("create key: %v", err)
	}
	if err := keyfile.SavePublic(publicPath, public); err != nil {
		log.Fatalf("save public key: %v", err)
	}
	fmt.Println("created", keyPath, "and", publicPath)
}
