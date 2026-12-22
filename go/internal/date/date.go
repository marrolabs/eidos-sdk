// Package date holds the SDK's calendar date: a year, month and day with no
// time of day and no time zone, written in JSON as "YYYY-MM-DD".
package date

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrSyntax is wrapped by the errors of Parse, New, the JSON and text
// decoders and of writing the zero value.
var ErrSyntax = errors.New("fecha: inválida")

// Date is a calendar date between 0001-01-01 and 9999-12-31. It is
// comparable: two Dates are == when they name the same day. The zero value
// is no date (IsZero); it cannot be written as JSON or text.
type Date struct {
	year  int
	month time.Month
	day   int
}

// New returns the date or an error wrapping ErrSyntax if it does not exist
// (2026-02-30) or its year is outside 1..9999.
func New(year int, month time.Month, day int) (Date, error) {
	if year < 1 || year > 9999 || month < time.January || month > time.December || day < 1 {
		return Date{}, fmt.Errorf("%w: año, mes o día fuera de rango", ErrSyntax)
	}
	// time.Date normalizes 02-30 into 03-02; a date that does not round-trip does not exist.
	if t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC); t.Day() != day {
		return Date{}, fmt.Errorf("%w: el día no existe en ese mes", ErrSyntax)
	}
	return Date{year: year, month: month, day: day}, nil
}

// Of returns the calendar date of t in t's own location.
func Of(t time.Time) Date {
	y, m, d := t.Date()
	return Date{year: y, month: m, day: d}
}

// Parse accepts exactly "YYYY-MM-DD" (ten ASCII characters) naming a day
// that exists. The error does not repeat the input.
func Parse(s string) (Date, error) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return Date{}, fmt.Errorf("%w: se esperaba AAAA-MM-DD", ErrSyntax)
	}
	num := func(part string) (int, bool) {
		n := 0
		for i := 0; i < len(part); i++ {
			c := part[i]
			if c < '0' || c > '9' {
				return 0, false
			}
			n = n*10 + int(c-'0')
		}
		return n, true
	}
	y, okY := num(s[0:4])
	m, okM := num(s[5:7])
	d, okD := num(s[8:10])
	if !okY || !okM || !okD {
		return Date{}, fmt.Errorf("%w: se esperaba AAAA-MM-DD", ErrSyntax)
	}
	return New(y, time.Month(m), d)
}

// Must is Parse that panics; for constants and tests.
func Must(s string) Date {
	d, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return d
}

// Year returns the year (0 for the zero value).
func (d Date) Year() int { return d.year }

// Month returns the month (0 for the zero value).
func (d Date) Month() time.Month { return d.month }

// Day returns the day of the month (0 for the zero value).
func (d Date) Day() int { return d.day }

// IsZero reports whether d is the zero value, which is no date.
func (d Date) IsZero() bool { return d == Date{} }

// Time returns midnight UTC of the date.
func (d Date) Time() time.Time { return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC) }

// Before reports whether d is an earlier day than e.
func (d Date) Before(e Date) bool {
	if d.year != e.year {
		return d.year < e.year
	}
	if d.month != e.month {
		return d.month < e.month
	}
	return d.day < e.day
}

// After reports whether d is a later day than e.
func (d Date) After(e Date) bool { return e.Before(d) }

// String returns "YYYY-MM-DD", or "" for the zero value.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.year, int(d.month), d.day)
}

// MarshalText writes "YYYY-MM-DD"; the zero value is an error.
func (d Date) MarshalText() ([]byte, error) {
	if d.IsZero() {
		return nil, fmt.Errorf("%w: la fecha está vacía", ErrSyntax)
	}
	return []byte(d.String()), nil
}

// UnmarshalText accepts what Parse accepts.
func (d *Date) UnmarshalText(text []byte) error {
	p, err := Parse(string(text))
	if err != nil {
		return err
	}
	*d = p
	return nil
}

// MarshalJSON writes the date as a JSON string; the zero value is an error.
func (d Date) MarshalJSON() ([]byte, error) {
	text, err := d.MarshalText()
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(text))
}

// UnmarshalJSON accepts only a JSON string that Parse accepts (not null; an
// optional date is a *Date, which JSON null leaves nil).
func (d *Date) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '"' {
		return fmt.Errorf("%w: la fecha debe ser una cadena JSON", ErrSyntax)
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("%w: cadena JSON inválida", ErrSyntax)
	}
	return d.UnmarshalText([]byte(s))
}
