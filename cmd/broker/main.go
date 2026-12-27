// Command broker is the HTTP service that sits between agents and companies.
// It issues, checks and revokes mandates, asks the person when the policy says so, and logs
// every decision.
// Run it from the project folder, because it reads policy.json and the keys folder.
package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
)

const (
	keyPath     = "keys/signing.key"    // created by scripts/genkey
	peoplePath  = "keys/people.json"    // created by scripts/addperson
	readersPath = "keys/companies.json" // created by scripts/addcompany
	policyPath  = "policy.json"         // the rules of each company
	dbPath      = "data/broker.db"      // created when the broker starts for the first time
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
	mux.HandleFunc("GET /approvals", b.handleWaiting)
	mux.HandleFunc("POST /approvals/{id}/approve", b.handleApprove)
	mux.HandleFunc("POST /approvals/{id}/refuse", b.handleRefuse)
	mux.HandleFunc("GET /alerts", b.handleAlerts)
	mux.HandleFunc("POST /companies/{company}/actions/{action}", b.handleForward)
	return mux
}

// openStore opens the database. A new one knows no revokes, so say it: if this is not the
// first start, the old file is missing and revoked mandates would work again.
func openStore(path string) (*store.Store, error) {
	info, err := os.Stat(path)
	if err == nil && info.Size() == 0 {
		// SQLite would accept it as a new database, and nobody would know that the revokes are gone.
		return nil, fmt.Errorf("the database %s is empty, so its revokes are lost", path)
	}
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("no database at %s: creating a new one, with no revokes and an empty log", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create database folder: %w", err)
	}
	return store.Open(path)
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
	db, err := openStore(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	companies, err := parseCompanies(os.Getenv("COMPANIES"))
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
	log.Fatal(newServer(addr, b.limited(b.routes())).ListenAndServe())
}

// newServer limits how long a request may take and how large its headers may be. Without limits, a
// sender can keep many connections open by sending one letter at a time.
func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second, // headers and body
		WriteTimeout:      30 * time.Second, // more than the broker waits for a company
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 * 1024,
	}
}
