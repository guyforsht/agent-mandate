package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"agent-mandate/internal/money"
)

// MaxDetails is short enough for a person to read all of it before they answer.
const MaxDetails = 1000

// Both have always the same words, because the search for attacks looks for them in the log, see internal/detect.
var (
	errWrong  = errors.New("the details are not the fields of this action")
	errLimits = errors.New("the details are outside the limits of this action")
)

// Check accepts only the details that this action needs at this company, and returns them in one standard form.
// Otherwise an agent could hide a second request inside an allowed one, and a company that is less strict than
// ours might carry it out. The broker and the authority both use it, so the person sees the same text that the
// company receives.
func (f Forms) Check(company, action string, body []byte) (string, error) {
	return f.check(company, action, body, time.Now())
}

func (f Forms) check(company, action string, body []byte, now time.Time) (string, error) {
	a, known := f[company].Actions[action]
	if !known {
		return "", errors.New("we do not know the details of this action")
	}
	text, details, err := readDetails(body)
	if err != nil {
		return "", err
	}

	if len(a.Fields) == 0 {
		if len(details) != 0 {
			return "", errors.New("this action has no details")
		}
		return "", nil
	}
	if len(details) != len(a.Fields) {
		return "", errWrong
	}
	for name, field := range a.Fields {
		// The name must match exactly: a company may treat "Address" as the same field.
		value, ok := details[name].(string) // every type is a text in JSON, also money
		if !ok {
			return "", errWrong
		}
		if err := field.check(value, now); err != nil {
			return "", err
		}
	}
	return text, nil
}

// check compares one value with its type and with the limits of the company.
func (f Field) check(value string, now time.Time) error {
	switch f.Type {
	case "text":
		if strings.TrimSpace(value) == "" {
			return errWrong
		}
	case "money":
		amount, err := money.Parse(value)
		if err != nil {
			return errWrong
		}
		if amount > f.Max {
			return errLimits
		}
	case "choice":
		if !slices.Contains(f.Values, value) {
			return errLimits
		}
	case "date":
		day, err := time.Parse(time.DateOnly, value)
		if err != nil {
			return errWrong
		}
		today := now.UTC().Truncate(24 * time.Hour) // both programs count days in the same time zone
		if day.Before(today) || day.After(today.AddDate(0, 0, f.WithinDays)) {
			return errLimits
		}
	case "target":
		if !f.IsTarget(value) {
			return errWrong
		}
	default: // a type that Load accepts and we forgot here
		return errWrong
	}
	return nil
}

// Amount returns the money in a request, to compare it with the limits in the mandate. It is nil if the action has no
// money, and also if the amount is not valid. It reads the same standard form that the company receives, so an amount that is written twice
// cannot be checked as one number and sent as another.
func (f Forms) Amount(company, action string, body []byte) *money.Amount {
	name, _, found := f.MoneyField(company, action)
	if !found {
		return nil
	}
	_, details, err := readDetails(body)
	if err != nil {
		return nil
	}
	value, _ := details[name].(string)
	amount, err := money.Parse(value)
	if err != nil {
		return nil
	}
	return &amount
}

// MoneyField returns the field of an action that holds money, if there is one. There is never more than one.
func (f Forms) MoneyField(company, action string) (name string, field Field, found bool) {
	return f.fieldOf(company, action, "money")
}

// IsTarget tells whether a value is written in the format of this target.
func (f Field) IsTarget(value string) bool {
	format := formats[f.Format]
	return f.Type == "target" && format != nil && format.MatchString(value)
}

// Target returns to whom or to where a request goes, to compare it with the list in the mandate. It is "" if the action has no
// target, and also if the target is not valid. Like Amount, it reads the text that the company receives.
func (f Forms) Target(company, action string, body []byte) string {
	name, field, found := f.TargetField(company, action)
	if !found {
		return ""
	}
	_, details, err := readDetails(body)
	if err != nil {
		return ""
	}
	value, _ := details[name].(string)
	if !field.IsTarget(value) {
		return ""
	}
	return value
}

// TargetField returns the field of an action that holds a target, if there is one. There is never more than one.
func (f Forms) TargetField(company, action string) (name string, field Field, found bool) {
	return f.fieldOf(company, action, "target")
}

func (f Forms) fieldOf(company, action, kind string) (name string, field Field, found bool) {
	for name, field := range f[company].Actions[action].Fields {
		if field.Type == kind {
			return name, field, true
		}
	}
	return "", Field{}, false
}

// readDetails returns the details in one standard form, and what is in them.
func readDetails(body []byte) (text string, details map[string]any, err error) {
	text, err = clean(body)
	if err != nil || text == "" {
		return "", nil, err
	}
	if err := json.Unmarshal([]byte(text), &details); err != nil || details == nil {
		return "", nil, errors.New("the details must be a JSON object")
	}
	return text, details, nil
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
