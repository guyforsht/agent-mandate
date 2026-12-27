package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// MaxDetails is short enough for a person to read all of it before they answer.
const MaxDetails = 1000

// Check accepts only the details that this action needs at this company, and returns them in one standard form.
// Otherwise an agent could hide a second request inside an allowed one, and a company that is less strict than
// ours might carry it out. The broker and the authority both use it, so the person sees the same text that the
// company receives.
func (f Forms) Check(company, action string, body []byte) (string, error) {
	a, known := f[company].Actions[action]
	if !known {
		return "", errors.New("we do not know the details of this action")
	}
	text, err := clean(body)
	if err != nil {
		return "", err
	}
	var details map[string]any
	if text != "" {
		if err := json.Unmarshal([]byte(text), &details); err != nil || details == nil {
			return "", errors.New("the details must be a JSON object")
		}
	}

	if len(a.Fields) == 0 {
		if len(details) != 0 {
			return "", errors.New("this action has no details")
		}
		return "", nil
	}
	// Always the same words, because the search for attacks looks for them in the log, see internal/detect.
	wrong := errors.New("the details are not the fields of this action")
	if len(details) != len(a.Fields) {
		return "", wrong
	}
	for name := range a.Fields {
		// The name must match exactly: a company may treat "Address" as the same field.
		value, ok := details[name].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return "", wrong
		}
	}
	return text, nil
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
	if len(text) > MaxDetails {
		return "", errors.New("the details are too long to approve")
	}
	return text, nil
}
