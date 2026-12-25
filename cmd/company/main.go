// Command company is a fake insurance company. Every customer in it is invented.
// The same program runs twice, with a different file for each company:
//
//	company <company file>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
)

// company is what the company file holds.
type company struct {
	Name      string              `json:"name"`
	Customers map[string]customer `json:"customers"`
}

type customer struct {
	Claim string `json:"claim"` // the status of the customer's claim
}

type claimResponse struct {
	Company  string `json:"company"`
	Customer string `json:"customer"`
	Claim    string `json:"claim"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// load reads a company file. A file with no name or no customers is an error.
func load(path string) (*company, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open company file: %w", err)
	}
	defer file.Close()

	var c company
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return nil, fmt.Errorf("read company file: %w", err)
	}
	if c.Name == "" || len(c.Customers) == 0 {
		return nil, errors.New("company file needs a name and customers")
	}
	return &c, nil
}

// routes lists the actions this company knows. Any other action gets 404.
//
// The company does not check mandates. It trusts whoever can reach it, so only the
// broker may be able to reach it.
func (c *company) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /customers/{customer}/actions/read_claim", c.handleReadClaim)
	return mux
}

func (c *company) handleReadClaim(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("customer")
	found, ok := c.Customers[name]
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{"no such customer"})
		return
	}
	writeJSON(w, http.StatusOK, claimResponse{Company: c.Name, Customer: name, Claim: found.Claim})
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
		log.Fatal("usage: company <company file>")
	}
	c, err := load(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}

	// 127.0.0.1 means only this computer can connect. In a container the broker connects
	// from outside the container, so there LISTEN is ":8080".
	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8081"
	}
	log.Printf("%s listening on %s", c.Name, addr)
	log.Fatal(http.ListenAndServe(addr, c.routes()))
}
