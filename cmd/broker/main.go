// Command broker is the HTTP service that sits between agents and companies.
// It issues, checks and revokes mandates, asks the person when the policy says so, and logs
// every decision.
// Run it from the project folder, because it reads policy.json and the keys folder.
package main

import (
	"crypto/ed25519"
	"log"
	"net/http"
	"os"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

const (
	keyPath     = "keys/signing.key"    // created by scripts/genkey
	peoplePath  = "keys/people.json"    // created by scripts/addperson
	readersPath = "keys/companies.json" // created by scripts/addcompany
	policyPath  = "policy.json"         // the rules of each company
	dbPath      = "data/broker.db"      // created when the broker starts for the first time
)

// routes lists every address that the broker answers.
func (b *broker) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", web.HandleHello)
	mux.HandleFunc("POST /mandates", b.handleIssue)
	mux.HandleFunc("POST /mandates/{id}/revoke", b.handleRevoke)
	mux.HandleFunc("POST /verify", b.handleVerify)
	mux.HandleFunc("GET /approvals", b.handleWaiting)
	mux.HandleFunc("POST /approvals/{id}/approve", b.handleApprove)
	mux.HandleFunc("POST /approvals/{id}/refuse", b.handleRefuse)
	mux.HandleFunc("GET /alerts", b.handleAlerts)
	mux.HandleFunc("POST /companies/{company}/actions/{action}", b.handleForward)
	return mux
}

func main() {
	privateKey, err := keyfile.Load(keyPath)
	if err != nil {
		log.Fatal(err)
	}
	people, err := person.Load(peoplePath)
	if err != nil {
		log.Fatal(err)
	}
	readers, err := loadReaders(readersPath)
	if err != nil {
		log.Fatal(err)
	}
	rules, err := policy.Load(policyPath)
	if err != nil {
		log.Fatal(err)
	}
	db, err := store.Start(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	companies, err := web.ParseAddresses(os.Getenv("COMPANIES"))
	if err != nil {
		log.Fatal(err)
	}
	b := &broker{
		publicKey:  privateKey.Public().(ed25519.PublicKey),
		privateKey: privateKey,
		people:     people,
		readers:    readers,
		db:         db,
		audit:      audit.New(os.Stdout, db),
		companies:  companies,
		policy:     rules,
	}
	go b.expireEveryMinute()

	// 127.0.0.1 means only this computer can connect. In a container LISTEN is ":8080".
	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	log.Printf("broker listening on http://%s", addr)
	log.Fatal(web.NewServer(addr, b.limited()).ListenAndServe())
}

// limited puts a limit in front of every address. A person with a valid secret is never limited: an agent
// may share an address with them, and must not be able to block a revoke.
func (b *broker) limited() http.Handler {
	free := func(r *http.Request) bool {
		_, person := b.identify(r)
		return person || r.URL.Path == "/hello" // /hello writes nothing in the log
	}
	return web.Limited(b.routes(), free, func(reason string) {
		if err := b.audit.Refused("request", "", reason); err != nil {
			log.Printf("log refusal: %v", err)
		}
	})
}
