// Package money holds amounts exactly. An amount is always a text with two digits after the dot, such as "49.90", and
// never a number with a fraction: a computer cannot keep 49.90 exactly, and two programs could round it in two ways.
package money

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Currencies are the ones that we know. Each has 100 small units, like the agorot in a shekel.
var Currencies = []string{"ILS", "EUR", "USD"}

// Amount is a number of small units: 4990 is 49.90. Zero means that there is no amount.
type Amount int64

// Largest is the largest amount that Parse accepts.
const Largest Amount = 9_999_999_99

var pattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,6})\.[0-9]{2}$`)

// Parse reads an amount. Every amount has exactly one way to write it, and it is more than zero.
func Parse(text string) (Amount, error) {
	if !pattern.MatchString(text) {
		return 0, errors.New(`an amount must look like "49.90"`)
	}
	units, err := strconv.ParseInt(strings.Replace(text, ".", "", 1), 10, 64)
	if err != nil {
		return 0, err
	}
	if units == 0 {
		return 0, errors.New("an amount must be more than zero")
	}
	return Amount(units), nil
}

func (a Amount) String() string { return fmt.Sprintf("%d.%02d", a/100, a%100) }

// MarshalText and UnmarshalText make JSON use the same text.
func (a Amount) MarshalText() ([]byte, error) { return []byte(a.String()), nil }

func (a *Amount) UnmarshalText(text []byte) (err error) {
	*a, err = Parse(string(text))
	return err
}
