// Command broker is the HTTP service that sits between agents and companies.
// It checks every request against the mandate and the rules of the company, and logs every decision. It
// cannot sign a mandate or an approval: only the authority can, see cmd/authority.
// Run it from the project folder, because it reads the companies and the keys folder.
package main

import (
	"cmp"
	"log"
	"net/http"
	"os"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/form"
	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/link"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

const (
	keyPath     = "keys/signing.pub"    // created by scripts/genkey. It can check, and not sign
	readersPath = "keys/companies.json" // created by scripts/addcompany
	formsPath   = "companies"           // the form of each company
	dbPath      = "data/broker.db"      // created when the broker starts for the first time
)

// routes lists every address that the broker answers.
func (b *broker) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", web.HandleHello)
	mux.HandleFunc("POST /verify", b.handleVerify)
	mux.HandleFunc("POST "+link.ApprovalsPath, b.handleApproval)
	mux.HandleFunc("GET /alerts", b.handleAlerts)
	mux.HandleFunc("POST /companies/{company}/actions/{action}", b.handleForward)
	return mux
}

func main() {
	publicKey, err := keyfile.LoadPublic(keyPath)
	if err != nil {
		log.Fatal(err)
	}
	authority, err := link.NewClient(cmp.Or(os.Getenv("AUTHORITY_URL"), "http://127.0.0.1:8082"))
	if err != nil {
		log.Fatal(err)
	}
	readers, err := loadReaders(readersPath)
	if err != nil {
		log.Fatal(err)
	}
	forms, err := form.Load(formsPath)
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
		publicKey: publicKey,
		authority: authority,
		readers:   readers,
		db:        db,
		audit:     audit.New(os.Stdout, db),
		companies: companies,
		forms:     forms,
		policy:    forms.Policy(),
	}

	// 127.0.0.1 means only this computer can connect. In a container LISTEN is ":8080".
	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	log.Printf("broker listening on http://%s", addr)
	log.Fatal(web.NewServer(addr, b.limited()).ListenAndServe())
}

// limited puts a limit in front of every address. A person is not limited, because the broker does not talk to
// people: they revoke at the authority.
func (b *broker) limited() http.Handler {
	free := func(r *http.Request) bool { return r.URL.Path == "/hello" } // it writes nothing in the log
	return web.Limited(b.routes(), free, func(reason string) {
		if err := b.audit.Refused("request", "", reason); err != nil {
			log.Printf("log refusal: %v", err)
		}
	})
}
