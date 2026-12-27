// Package web has the parts of an HTTP service that the broker and the authority share.
package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

// MaxBodySize is far more than a real request needs.
const MaxBodySize = 64 * 1024

// Error is the answer to a request that was not accepted.
type Error struct {
	Error string `json:"error"`
}

// WriteJSON answers with this status and value.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}

// WriteError answers with this status and an Error.
func WriteError(w http.ResponseWriter, status int, reason string) {
	WriteJSON(w, status, Error{reason})
}

// HandleHello answers GET /hello with a short text.
func HandleHello(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, "hello")
}

// NewServer limits how long a request may take and how large its headers may be. Without limits, a
// sender can keep many connections open by sending one letter at a time.
func NewServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second, // headers and body
		WriteTimeout:      30 * time.Second, // more than we wait for another service
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 * 1024,
	}
}
