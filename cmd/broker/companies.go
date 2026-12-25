package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// parseCompanies reads the address of each company from JSON, for example
// {"company-a":"http://company-a:8080"}. Empty text means no companies.
func parseCompanies(text string) (map[string]string, error) {
	if text == "" {
		return nil, nil
	}
	var companies map[string]string
	if err := json.Unmarshal([]byte(text), &companies); err != nil {
		return nil, fmt.Errorf("read company addresses: %w", err)
	}
	for name, address := range companies {
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "http" || u.Host == "" {
			return nil, fmt.Errorf("address of %q must look like http://host:port", name)
		}
	}
	return companies, nil
}

// companyClient sends requests to companies.
var companyClient = &http.Client{
	Timeout: 5 * time.Second,
	// Do not follow redirects. Otherwise one company could send the broker to ask
	// another company for something that the mandate does not allow.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}
