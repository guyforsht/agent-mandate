// Package authority is the person's side of the project: it signs mandates, revokes them, and asks the person
// when a request needs approval. It is the only package that signs, and the only program that uses it is
// cmd/authority. A company runs the broker, which can check what was signed here and cannot sign.
package authority

import (
	"crypto/ed25519"
	"log"
	"net/http"

	"agent-mandate/internal/audit"
	"agent-mandate/internal/form"
	"agent-mandate/internal/link"
	"agent-mandate/internal/person"
	"agent-mandate/internal/policy"
	"agent-mandate/internal/store"
	"agent-mandate/internal/web"
)

// Authority holds what the handlers need to answer requests.
type Authority struct {
	Key    ed25519.PrivateKey // signs mandates and approvals, and never leaves this program
	People *person.List
	DB     *store.Store // revokes, questions, reports and the log of the person's side
	Audit  *audit.Log
	Forms  form.Forms        // what each company offers
	Policy policy.Policy     // the rules in the forms. A new mandate may be stricter, and never less strict
	Guards map[string]string // name of a company to the address of the broker in front of it
}

// PeopleHandler answers people. Every address needs the secret of a person. A person is never limited: someone
// else may share an address with them, and must not be able to block a revoke.
func (a *Authority) PeopleHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", web.HandleHello)
	mux.HandleFunc("GET /forms", a.handleForms)
	mux.HandleFunc("POST /mandates", a.handleIssue)
	mux.HandleFunc("POST /mandates/{id}/revoke", a.handleRevoke)
	mux.HandleFunc("GET /approvals", a.handleWaiting)
	mux.HandleFunc("POST /approvals/{id}/approve", a.handleApprove)
	mux.HandleFunc("POST /approvals/{id}/refuse", a.handleRefuse)
	mux.HandleFunc("GET /reports", a.handleReports)
	mux.HandleFunc("POST /reports/close", a.handleCloseReport)
	mux.HandleFunc("POST /reports/revoke", a.handleRevokeReport)

	free := func(r *http.Request) bool {
		_, person := a.identify(r)
		return person || r.URL.Path == "/hello" // /hello writes nothing in the log
	}
	return web.Limited(mux, free, func(reason string) {
		if err := a.Audit.Refused("request", "", reason); err != nil {
			log.Printf("log refusal: %v", err)
		}
	})
}

// BrokerHandler answers brokers. It must listen on another port than PeopleHandler, that only brokers can reach.
// There is no limit, because one broker asks for all its agents, and it limits each of them.
func (a *Authority) BrokerHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+link.RevocationsPath, a.handleRevocation)
	mux.HandleFunc("POST "+link.QuestionsPath, a.handleQuestion)
	mux.HandleFunc("POST "+link.AttemptsPath, a.handleAttempt)
	return mux
}
