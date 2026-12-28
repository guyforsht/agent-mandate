// Command phone is a fake phone company. Every customer in it is invented, and no money moves: paying a bill only
// changes a number in memory. It is here to show that a company of another kind needs a form and no change in the broker.
//
//	phone <company file>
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

// company is what the company file holds. Changes are kept in memory only, so a restart
// brings back what is in the file.
type company struct {
	Name      string              `json:"name"`
	Customers map[string]customer `json:"customers"`

	mu sync.Mutex // the server handles requests at the same time, so protect Customers
}

type customer struct {
	Bill     money.Amount `json:"bill"` // what the customer still owes, in shekels
	Plan     string       `json:"plan"`
	PlanFrom string       `json:"plan_from,omitempty"`    // the day when the plan starts, if it was changed
	Line     string       `json:"line"`                   // "open" or "closed"
	SentTo   string       `json:"bill_sent_to,omitempty"` // the last address that got a copy of the bill. No real email is sent
}

// answer is what every action returns: the customer after the action.
type answer struct {
	Company  string `json:"company"`
	Customer string `json:"customer"`
	customer
}

// problem is a request that the company does not carry out.
type problem struct {
	status int
	text   string
}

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

// routes lists the actions this company knows. Any other action gets 404. Like the insurance companies, it does not
// check mandates, so only the broker may be able to reach it.
func (c *company) routes() http.Handler {
	mux := http.NewServeMux()
	action := func(name string, do http.HandlerFunc) {
		mux.HandleFunc("POST /customers/{customer}/actions/"+name, do)
	}
	action("read_bill", func(w http.ResponseWriter, r *http.Request) {
		c.change(w, r, nil, func(*customer) *problem { return nil })
	})
	action("pay_bill", func(w http.ResponseWriter, r *http.Request) {
		var details struct{ Amount money.Amount }
		c.change(w, r, &details, func(found *customer) *problem {
			if details.Amount <= 0 {
				return &problem{http.StatusBadRequest, "the amount is missing"}
			}
			if details.Amount > found.Bill {
				return &problem{http.StatusConflict, "this is more than the bill"}
			}
			found.Bill -= details.Amount
			return nil
		})
	})
	action("send_bill", func(w http.ResponseWriter, r *http.Request) {
		var details struct{ To string }
		c.change(w, r, &details, func(found *customer) *problem {
			if details.To == "" {
				return &problem{http.StatusBadRequest, "the address is missing"}
			}
			found.SentTo = details.To
			return nil
		})
	})
	action("change_plan", func(w http.ResponseWriter, r *http.Request) {
		var details struct{ Plan, From string }
		c.change(w, r, &details, func(found *customer) *problem {
			if details.Plan == "" || details.From == "" {
				return &problem{http.StatusBadRequest, "the plan or the day is missing"}
			}
			found.Plan, found.PlanFrom = details.Plan, details.From
			return nil
		})
	})
	action("cancel_line", func(w http.ResponseWriter, r *http.Request) {
		c.change(w, r, nil, func(found *customer) *problem {
			found.Line = "closed"
			return nil
		})
	})
	return mux
}

// change reads the details, carries out one action and answers. It holds the lock from the check to the change, so
// two payments at the same moment cannot pay the same bill twice. After a problem nothing changes.
func (c *company) change(w http.ResponseWriter, r *http.Request, details any, do func(*customer) *problem) {
	if details != nil {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(details); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the details are not valid"})
			return
		}
	}
	name := r.PathValue("customer")
	c.mu.Lock()
	defer c.mu.Unlock()
	found, ok := c.Customers[name]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such customer"})
		return
	}
	if p := do(&found); p != nil {
		writeJSON(w, p.status, map[string]string{"error": p.text})
		return
	}
	c.Customers[name] = found
	log.Printf("%s: %s", c.Name, r.URL.Path)
	writeJSON(w, http.StatusOK, answer{c.Name, name, found})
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
		log.Fatal("usage: phone <company file>")
	}
	c, err := load(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	// 127.0.0.1 means only this computer can connect. In a container LISTEN is ":8080".
	addr := cmp.Or(os.Getenv("LISTEN"), "127.0.0.1:8083")
	log.Printf("%s listening on %s", c.Name, addr)
	log.Fatal(http.ListenAndServe(addr, c.routes()))
}
