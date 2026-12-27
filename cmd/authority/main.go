// Command authority is the service on the person's side. It signs mandates, revokes them, and asks the person
// when a request needs approval. It has the only key that can sign. Agents never talk to it.
// Run it from the project folder, because it reads the companies and the keys folder.
package main

import (
	"cmp"
	"log"
	"os"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/authority"
	"agent-mandate/internal/form"
	"agent-mandate/internal/keyfile"
	"agent-mandate/internal/person"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

const (
	keyPath    = "keys/signing.key"  // created by scripts/genkey
	peoplePath = "keys/people.json"  // created by scripts/addperson
	formsPath  = "companies"         // the form of each company
	dbPath     = "data/authority.db" // created when the authority starts for the first time
)

func main() {
	key, err := keyfile.Load(keyPath)
	if err != nil {
		log.Fatal(err)
	}
	people, err := person.Load(peoplePath)
	if err != nil {
		log.Fatal(err)
	}
	forms, err := form.Load(formsPath)
	if err != nil {
		log.Fatal(err)
	}
	guards, err := web.ParseAddresses(os.Getenv("GUARDS"))
	if err != nil {
		log.Fatal(err)
	}
	db, err := store.Start(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	a := &authority.Authority{Key: key, People: people, DB: db, Audit: audit.New(os.Stdout, db), Forms: forms, Policy: forms.Policy(), Guards: guards}
	go a.ExpireEveryMinute()

	// 127.0.0.1 means only this computer can connect. In a container these are ":8081" and ":8082".
	forPeople := cmp.Or(os.Getenv("LISTEN"), "127.0.0.1:8081")
	forBrokers := cmp.Or(os.Getenv("LISTEN_BROKERS"), "127.0.0.1:8082")
	go func() { log.Fatal(web.NewServer(forBrokers, a.BrokerHandler()).ListenAndServe()) }()
	log.Printf("authority listening on http://%s for people and http://%s for brokers", forPeople, forBrokers)
	log.Fatal(web.NewServer(forPeople, a.PeopleHandler()).ListenAndServe())
}
