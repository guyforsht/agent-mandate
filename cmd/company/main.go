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
	"strings"
	"sync"
)

// maxBodySize is far more than a real request needs.
const maxBodySize = 64 * 1024

// company is what the company file holds. Changes are kept in memory only, so a restart
// brings back what is in the file.
type company struct {
	Name      string              `json:"name"`
	Customers map[string]customer `json:"customers"`

	mu sync.Mutex // the server handles requests at the same time, so protect Customers
}

type customer struct {
	Claim   string `json:"claim"` // the status of the customer's claim
	Address string `json:"address"`
	Policy  string `json:"policy"` // "active" or "cancelled"
}

type claimResponse struct {
	Company  string `json:"company"`
	Customer string `json:"customer"`
	Claim    string `json:"claim"`
}

type addressRequest struct {
	Address string `json:"address"`
}

type addressResponse struct {
	Company  string `json:"company"`
	Customer string `json:"customer"`
	Address  string `json:"address"`
}

type policyResponse struct {
	Company  string `json:"company"`
	Customer string `json:"customer"`
	Policy   string `json:"policy"`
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
	// The broker asks this for the person before they approve an action. It is not an action, so
	// no agent can ask for it through the broker.
	mux.HandleFunc("GET /customers/{customer}/facts", c.handleReadClaim)
	mux.HandleFunc("POST /customers/{customer}/actions/read_claim", c.handleReadClaim)
	mux.HandleFunc("POST /customers/{customer}/actions/update_address", c.handleUpdateAddress)
	mux.HandleFunc("POST /customers/{customer}/actions/cancel_policy", c.handleCancelPolicy)
	return mux
}

func (c *company) handleReadClaim(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("customer")
	c.mu.Lock()
	found, ok := c.Customers[name]
	c.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{"no such customer"})
		return
	}
	writeJSON(w, http.StatusOK, claimResponse{Company: c.Name, Customer: name, Claim: found.Claim})
}

func (c *company) handleUpdateAddress(w http.ResponseWriter, r *http.Request) {
	var req addressRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || strings.TrimSpace(req.Address) == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{`the request must be {"address": "the new address"}`})
		return
	}

	name := r.PathValue("customer")
	updated, ok := c.update(name, func(cust *customer) { cust.Address = req.Address })
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{"no such customer"})
		return
	}
	log.Printf("%s: address of %s changed", c.Name, name)
	writeJSON(w, http.StatusOK, addressResponse{Company: c.Name, Customer: name, Address: updated.Address})
}

// handleCancelPolicy cancels the policy. Doing it again changes nothing.
func (c *company) handleCancelPolicy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("customer")
	updated, ok := c.update(name, func(cust *customer) { cust.Policy = "cancelled" })
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{"no such customer"})
		return
	}
	log.Printf("%s: policy of %s cancelled", c.Name, name)
	writeJSON(w, http.StatusOK, policyResponse{Company: c.Name, Customer: name, Policy: updated.Policy})
}

// update changes one customer and returns the result. It reports false if there is no such
// customer.
func (c *company) update(name string, change func(*customer)) (customer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	found, ok := c.Customers[name]
	if !ok {
		return customer{}, false
	}
	change(&found)
	c.Customers[name] = found
	return found, true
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
