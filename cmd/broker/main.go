// Command broker is the HTTP service that sits between agents and companies.
// It issues, checks and revokes mandates, and logs every decision.
// Run it from the project folder, because it reads the keys folder.
package main

import (
	"crypto/ed25519"
	"fmt"
	"log"
	"net/http"
	"os"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/person"
)

const (
	keyPath    = "keys/signing.key" // created by scripts/genkey
	peoplePath = "keys/people.json" // created by scripts/addperson
)

// handleHello answers GET /hello with a short text.
func handleHello(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "hello")
}

// routes lists every address that the broker answers.
func (b *broker) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", handleHello)
	mux.HandleFunc("POST /mandates", b.handleIssue)
	mux.HandleFunc("POST /mandates/{id}/revoke", b.handleRevoke)
	mux.HandleFunc("POST /verify", b.handleVerify)
	mux.HandleFunc("POST /companies/{company}/actions/{action}", b.handleForward)
	return mux
}

func main() {
	privateKey, err := loadKey(keyPath)
	if err != nil {
		log.Fatal(err)
	}
	people, err := person.Load(peoplePath)
	if err != nil {
		log.Fatal(err)
	}
	companies, err := parseCompanies(os.Getenv("COMPANIES"))
	if err != nil {
		log.Fatal(err)
	}
	b := &broker{
		publicKey:   privateKey.Public().(ed25519.PublicKey),
		privateKey:  privateKey,
		people:      people,
		revocations: mandate.NewRevocationList(),
		audit:       audit.New(os.Stdout),
		companies:   companies,
	}

	// 127.0.0.1 means only this computer can connect. In a container LISTEN is ":8080".
	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	log.Printf("broker listening on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, b.routes()))
}
