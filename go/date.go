package eidos

import (
	"fmt"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/date"
)

// Date is a calendar date (no time of day, no time zone) as the contract
// writes it, "2006-01-02". The generated models use it for every
// `format: date` field. Two Dates are == when they name the same day. The
// zero value is no date: IsZero reports it and it cannot be written as JSON.
type Date = date.Date

// ErrDateSyntax is wrapped by the errors of ParseDate and NewDate (which also
// wrap ErrInvalidArgument) and by those of reading a Date from JSON.
var ErrDateSyntax = date.ErrSyntax

// ParseDate reads exactly "YYYY-MM-DD" naming a day that exists (2026-02-30
// is rejected). Its errors wrap ErrInvalidArgument and ErrDateSyntax.
func ParseDate(s string) (Date, error) {
	d, err := date.Parse(s)
	if err != nil {
		return Date{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	return d, nil
}

// NewDate returns the date, or an error wrapping ErrInvalidArgument and
// ErrDateSyntax if it does not exist or its year is outside 1..9999.
func NewDate(year int, month time.Month, day int) (Date, error) {
	d, err := date.New(year, month, day)
	if err != nil {
		return Date{}, fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}
	return d, nil
}

// DateOf returns the calendar date of t in t's own location (convert t with
// In first to take the date somewhere else, such as Ecuador). The zero
// time.Time is no time, so it is an error and not 0001-01-01 (NewDate(1,
// time.January, 1) gives that day); so is a year outside 1..9999, as with
// NewDate. Its errors wrap ErrInvalidArgument and ErrDateSyntax.
func DateOf(t time.Time) (Date, error) {
	if t.IsZero() {
		return Date{}, fmt.Errorf("%w: %w: la hora cero no es una fecha", ErrInvalidArgument, date.ErrSyntax)
	}
	return NewDate(t.Date())
}
