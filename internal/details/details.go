// Package details knows which details each action needs. The broker and the authority both use it, so the
// person sees the same text that the company receives.
package details

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Max is short enough for a person to read all of it before they answer.
const Max = 1000

// Check accepts only the details that this action needs, and returns them in one standard
// form. Otherwise an agent could hide a second request inside an allowed one, and a company that is
// less strict than ours might carry it out.
func Check(action string, body []byte) (string, error) {
	text, err := clean(body)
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
		return "", errors.New("we do not know the details of this action")
	}
}

// clean writes the details again in one standard form. The person sees this text and the
// company receives this text, so nothing can be hidden from the person, such as a name that
// appears twice with two values. An empty body stays empty.
func clean(body []byte) (string, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return "", nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber() // keep long numbers exactly
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", errors.New("the details are not valid JSON")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return "", errors.New("the details are not valid JSON")
	}
	var clean bytes.Buffer
	encoder := json.NewEncoder(&clean)
	encoder.SetEscapeHTML(false) // easier to read, and this text is never put in a web page
	if err := encoder.Encode(value); err != nil {
		return "", errors.New("the details are not valid JSON")
	}
	text := string(bytes.TrimSpace(clean.Bytes()))
	if len(text) > Max {
		return "", errors.New("the details are too long to approve")
	}
	return text, nil
}
