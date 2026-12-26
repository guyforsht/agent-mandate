// Command genkey creates the private key that the broker signs mandates with.
// Run it once, from the project folder: go run ./scripts/genkey
package main

import (
	"fmt"
	"log"

	"agent-mandate/internal/keyfile"
)

const keyPath = "keys/signing.key"

func main() {
	if _, err := keyfile.Create(keyPath); err != nil {
		log.Fatalf("create key: %v", err)
	}
	fmt.Println("created", keyPath)
}
