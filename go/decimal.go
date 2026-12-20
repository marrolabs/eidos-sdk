package eidos

import (
	sdec "github.com/shopspring/decimal"

	"github.com/marrolabs/eidos-sdk/go/internal/decimal"
)

// Decimal is an exact decimal number. It travels as a JSON string and keeps
// the text it was read from: "10.00" is written back as "10.00". It never
// passes through a floating point number. The zero value is 0.
type Decimal = decimal.Decimal

// Money is a Decimal that holds an amount of money.
type Money = Decimal

// ParseDecimal reads a decimal from text. It only accepts -?[0-9]+(\.[0-9]+)?
// (ASCII digits, no sign other than "-", no exponent), a stricter form than the
// one Eidos accepts, so it never sends something Eidos would reject.
func ParseDecimal(s string) (Decimal, error) { return decimal.Parse(s) }

// MustDecimal is ParseDecimal that panics on bad text; for constants and tests.
func MustDecimal(s string) Decimal { return decimal.Must(s) }

// NewDecimal wraps a shopspring decimal. Its text is the one shopspring gives,
// so it depends on that package's global settings; prefer ParseDecimal when
// the exact text matters.
func NewDecimal(d sdec.Decimal) Decimal { return decimal.From(d) }
