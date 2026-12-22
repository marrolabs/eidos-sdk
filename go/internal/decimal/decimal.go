// Package decimal holds the SDK's money type: a decimal that keeps the exact
// text it was read from and never goes through a floating point number.
package decimal

import (
	"encoding/json"
	"errors"
	"fmt"

	sdec "github.com/shopspring/decimal"
)

// ErrSyntax is wrapped by the errors of Parse and UnmarshalJSON.
var ErrSyntax = errors.New("decimal: sintaxis inválida")

// Decimal is a decimal number. It remembers the text it was parsed from, so
// "10.00" is written back as "10.00". The zero value is 0.
//
// It does not depend on the global settings of shopspring/decimal
// (TrimTrailingZeros, MarshalJSONWithoutQuotes).
//
// It is not comparable with ==, which would compare the texts ("1.5" and
// "1.50" differ): use Equal or Cmp, which compare the numbers.
type Decimal struct {
	_     [0]func() // makes Decimal non-comparable; first, so it adds no padding
	text  string    // accepted text or, for values made by From, their StringFixed form; empty only for the zero value
	value sdec.Decimal
}

// Parse accepts only -?[0-9]+(\.[0-9]+)? in ASCII. The error does not repeat the input.
func Parse(s string) (Decimal, error) {
	if !validSyntax(s) {
		return Decimal{}, fmt.Errorf("%w: se esperaba -?dígitos[.dígitos]", ErrSyntax)
	}
	v, err := sdec.NewFromString(s)
	if err != nil {
		return Decimal{}, fmt.Errorf("%w: valor fuera de rango", ErrSyntax)
	}
	return Decimal{text: s, value: v}, nil
}

func validSyntax(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	digits := func() int {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i - start
	}
	if digits() == 0 {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != '.' {
		return false
	}
	i++
	return digits() > 0 && i == len(s)
}

// Must is Parse that panics; for constants and tests.
func Must(s string) Decimal {
	d, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return d
}

// From wraps a shopspring decimal. Its text keeps the scale the value carries
// (2.50 stays "2.50") and does not depend on shopspring's global settings.
func From(d sdec.Decimal) Decimal {
	return Decimal{text: d.StringFixed(max(0, -d.Exponent())), value: d}
}

// Shopspring returns the value as a shopspring decimal, for arithmetic.
func (d Decimal) Shopspring() sdec.Decimal { return d.value }

// Equal reports whether d and e are the same number, whatever their texts
// ("1.5" equals "1.50").
func (d Decimal) Equal(e Decimal) bool { return d.value.Equal(e.value) }

// Cmp compares the numbers: -1 if d < e, 0 if they are equal, +1 if d > e.
func (d Decimal) Cmp(e Decimal) int { return d.value.Cmp(e.value) }

// IsZero reports whether the number is zero ("0", "0.00", "-0.0" and the zero value).
func (d Decimal) IsZero() bool { return d.value.IsZero() }

// String returns the text the value was parsed from (or the fixed-scale text of a From value); "0" for the zero value.
func (d Decimal) String() string {
	if d.text != "" {
		return d.text
	}
	return d.value.String()
}

// MarshalJSON writes the value as a JSON string.
func (d Decimal) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

// UnmarshalJSON accepts only a JSON string with the syntax of Parse.
func (d *Decimal) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' {
		return fmt.Errorf("%w: el decimal debe ser una cadena JSON", ErrSyntax)
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("%w: cadena JSON inválida", ErrSyntax)
	}
	p, err := Parse(s)
	if err != nil {
		return err
	}
	*d = p
	return nil
}
