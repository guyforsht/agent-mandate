package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// ParseAddresses reads the address of each company, or of its guard, from JSON, for example
// {"company-a":"http://company-a:8080"}. Empty text means none.
func ParseAddresses(text string) (map[string]string, error) {
	if text == "" {
		return nil, nil
	}
	var addresses map[string]string
	if err := json.Unmarshal([]byte(text), &addresses); err != nil {
		return nil, fmt.Errorf("read addresses: %w", err)
	}
	for name, address := range addresses {
		if err := CheckAddress(address); err != nil {
			return nil, fmt.Errorf("address of %q: %w", name, err)
		}
	}
	return addresses, nil
}

// CheckAddress returns an error if this is not the address of an HTTP service.
func CheckAddress(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return fmt.Errorf("%q must look like http://host:port", address)
	}
	return nil
}

// NewClient returns a client that waits this long for an answer, and does not follow redirects. Otherwise
// one company could send the broker to ask another company for something that the mandate does not allow.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
