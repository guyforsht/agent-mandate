package main

import (
	"encoding/json"
	"errors"
	"strings"
)

// checkDetails accepts only the details that this action needs, and returns them in one standard
// form. Otherwise an agent could hide a second request inside an allowed one, and a company that is
// less strict than ours might carry it out.
func checkDetails(action string, body []byte) (string, error) {
	text, err := cleanDetails(body)
	if err != nil {
		return "", err
	}
	var fields map[string]any
	if text != "" {
		if err := json.Unmarshal([]byte(text), &fields); err != nil || fields == nil {
			return "", errors.New("the details must be a JSON object")
		}
	}

	switch action {
	case "read_claim", "cancel_policy":
		if len(fields) != 0 {
			return "", errors.New("this action has no details")
		}
		return "", nil
	case "update_address":
		// The name must match exactly: a company may treat "Address" as the same field.
		address, ok := fields["address"].(string)
		if !ok || strings.TrimSpace(address) == "" || len(fields) != 1 {
			return "", errors.New(`the details must be {"address": "the new address"}`)
		}
		return text, nil
	default:
		return "", errors.New("the broker does not know the details of this action")
	}
}
