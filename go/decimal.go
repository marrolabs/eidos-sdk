package eidos

import (
	"fmt"

	sdec "github.com/shopspring/decimal"

	"github.com/marrolabs/eidos-sdk/go/internal/decimal"
)

// Decimal is an exact decimal number, used for every amount of money. It
// travels as a JSON string and keeps the text it was read from: "10.00" is
// written back as "10.00". It never passes through a floating point number.
// The zero value is 0.
//
// It is not comparable with == (that would compare texts: "1.5" and "1.50"
// differ); Equal, Cmp and IsZero compare numbers, and Shopspring returns a
// shopspring/decimal value for arithmetic.
type Decimal = decimal.Decimal

// ErrDecimalSyntax is wrapped by the errors of ParseDecimal and MustDecimal
// (which also wrap ErrInvalidArgument) and by those of reading a Decimal from
// JSON.
var ErrDecimalSyntax = decimal.ErrSyntax

// ParseDecimal reads a decimal from text. It only accepts -?[0-9]+(\.[0-9]+)?
// (ASCII digits, no sign other than "-", no exponent), a stricter form than the
// one Eidos accepts, so it never sends something Eidos would reject. Its errors
// wrap ErrInvalidArgument and ErrDecimalSyntax.
func ParseDecimal(s string) (Decimal, error) {
	d, err := decimal.Parse(s)
	if err != nil {
		return Decimal{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	return d, nil
}

// MustDecimal is ParseDecimal that panics on bad text (with ParseDecimal's
// error); for constants and tests.
func MustDecimal(s string) Decimal {
	d, err := ParseDecimal(s)
	if err != nil {
		panic(err)
	}
	return d
}

// NewDecimal wraps a shopspring decimal. Its text keeps the scale the value
// carries (2.50 stays "2.50") and does not depend on shopspring's globals.
func NewDecimal(d sdec.Decimal) Decimal { return decimal.From(d) }
