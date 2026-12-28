// Command bank is a fake bank. Every customer in it is invented, and no money moves: a transfer only changes a number in
// memory. It is here because a transfer goes to someone, and the person should know to whom.
//
//	bank <company file>
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"

	"agent-mandate/internal/money"
)

// maxBodySize is far more than a real request needs.
const maxBodySize = 64 * 1024

// bank is what the company file holds. Changes are kept in memory only, so a restart brings back what is in the file.
type bank struct {
	Name      string              `json:"name"`
	Customers map[string]customer `json:"customers"`

	mu sync.Mutex // the server handles requests at the same time, so protect Customers
}

type customer struct {
	Balance money.Amount `json:"balance"` // in shekels
	Sent    []transfer   `json:"sent,omitempty"`
}

type transfer struct {
	Amount money.Amount `json:"amount"`
	To     string       `json:"to"` // the number of the other account. The bank does not check that it exists
}

func load(path string) (*bank, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open company file: %w", err)
	}
	defer file.Close()
	var b bank
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&b); err != nil {
		return nil, fmt.Errorf("read company file: %w", err)
	}
	if b.Name == "" || len(b.Customers) == 0 {
		return nil, errors.New("company file needs a name and customers")
	}
	return &b, nil
}

// routes lists the actions this bank knows. Any other action gets 404. Like the other companies, it does not check
// mandates, so only the broker may be able to reach it.
func (b *bank) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /customers/{customer}/actions/read_balance", b.handleBalance)
	mux.HandleFunc("POST /customers/{customer}/actions/transfer", b.handleTransfer)
	return mux
}

func (b *bank) handleBalance(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	name := r.PathValue("customer")
	found, ok := b.Customers[name]
	if !ok {
		refuse(w, http.StatusNotFound, "no such customer")
		return
	}
	b.answer(w, name, found)
}

// handleTransfer holds the lock from the check to the change, so two transfers at the same moment cannot use the same money.
func (b *bank) handleTransfer(w http.ResponseWriter, r *http.Request) {
	var t transfer
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&t); err != nil {
		refuse(w, http.StatusBadRequest, "the details are not valid")
		return
	}
	if t.Amount <= 0 || t.To == "" {
		refuse(w, http.StatusBadRequest, "the amount or the account is missing")
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	name := r.PathValue("customer")
	found, ok := b.Customers[name]
	if !ok {
		refuse(w, http.StatusNotFound, "no such customer")
		return
	}
	if t.Amount > found.Balance {
		refuse(w, http.StatusConflict, "there is not enough money")
		return
	}
	found.Balance -= t.Amount
	found.Sent = append(found.Sent, t)
	b.Customers[name] = found
	log.Printf("%s: transfer", b.Name)
	b.answer(w, name, found)
}

// answer returns the customer after the action.
func (b *bank) answer(w http.ResponseWriter, name string, c customer) {
	writeJSON(w, http.StatusOK, struct {
		Company  string `json:"company"`
		Customer string `json:"customer"`
		customer
	}{b.Name, name, c})
}

func refuse(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, map[string]string{"error": text})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: bank <company file>")
	}
	b, err := load(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	// 127.0.0.1 means only this computer can connect. In a container LISTEN is ":8080".
	addr := cmp.Or(os.Getenv("LISTEN"), "127.0.0.1:8084")
	log.Printf("%s listening on %s", b.Name, addr)
	log.Fatal(http.ListenAndServe(addr, b.routes()))
}
