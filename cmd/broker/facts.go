package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"time"

	"agent-mandate/internal/web"
)

// factsTimeout is short, because the agent or the person waits for it.
const factsTimeout = 3 * time.Second

// What the broker says about a claim when it has no known status to show.
const (
	claimUnknown    = "unknown"     // the company answered something that the broker does not know
	claimNotChecked = "not checked" // there was no usable answer
)

// claimStatuses are the only words from a company that reach the person.
var claimStatuses = []string{"in review", "approved", "rejected"}

// readClaim asks the company for the status of the person's claim, so that the person sees it
// before they approve something. The code does this, not the agent, and the agent is never told
// the answer: its mandate may not allow reading claims.
//
// The company is not trusted. Its text is only compared with the known words, and never passed on.
// A company can still lie with a known word.
func (b *broker) readClaim(ctx context.Context, person, company string) string {
	ctx, cancel := context.WithTimeout(ctx, factsTimeout)
	defer cancel()
	target := b.companies[company] + "/customers/" + url.PathEscape(person) + "/facts"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		log.Printf("read facts from %s: %v", company, err)
		return claimNotChecked
	}
	resp, err := companyClient.Do(req)
	if err != nil {
		log.Printf("read facts from %s: %v", company, err)
		return claimNotChecked
	}
	defer resp.Body.Close()

	var facts struct{ Company, Customer, Claim string }
	err = json.NewDecoder(io.LimitReader(resp.Body, web.MaxBodySize)).Decode(&facts)
	if resp.StatusCode != http.StatusOK || err != nil || facts.Company != company || facts.Customer != person {
		log.Printf("read facts from %s: no usable answer, status %d", company, resp.StatusCode)
		return claimNotChecked
	}
	if !slices.Contains(claimStatuses, facts.Claim) {
		return claimUnknown
	}
	return facts.Claim
}
