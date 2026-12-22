package date_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/internal/date"
)

func TestParseAcceptsCalendarDates(t *testing.T) {
	for _, s := range []string{"2026-12-21", "2024-02-29", "2000-02-29", "0001-01-01", "9999-12-31"} {
		d, err := date.Parse(s)
		if err != nil {
			t.Errorf("Parse(%q): %v", s, err)
			continue
		}
		if d.String() != s {
			t.Errorf("Parse(%q).String() = %q", s, d.String())
		}
	}
	d := date.Must("2026-03-04")
	if d.Year() != 2026 || d.Month() != time.March || d.Day() != 4 {
		t.Errorf("parts = %d %v %d", d.Year(), d.Month(), d.Day())
	}
}

func TestParseIsStrict(t *testing.T) {
	for _, s := range []string{
		"", "2026-1-02", "2026-01-2", "26-01-02", "2026/01/02", "2026-01-02T00:00:00Z", " 2026-01-02",
		"2026-01-02 ", "2026-02-30", "2026-02-29", "1900-02-29", "2026-13-01", "2026-00-10", "2026-04-31",
		"2026-01-00", "0000-01-01", "+026-01-02", "2026-0a-02", "２０２６-01-02", "2026-01-02\n",
	} {
		_, err := date.Parse(s)
		if !errors.Is(err, date.ErrSyntax) {
			t.Errorf("Parse(%q): error %v does not wrap ErrSyntax", s, err)
			continue
		}
		if strings.TrimSpace(s) != "" && strings.Contains(err.Error(), strings.TrimSpace(s)) {
			t.Errorf("Parse(%q): error repeats the input: %v", s, err)
		}
	}
}

func TestNewAndOf(t *testing.T) {
	d, err := date.New(2026, time.December, 21)
	if err != nil || d.String() != "2026-12-21" {
		t.Errorf("New = %v, %v", d, err)
	}
	for _, bad := range [][3]int{{2026, 2, 30}, {2026, 13, 1}, {2026, 0, 1}, {2026, 1, 0}, {0, 1, 1}, {10000, 1, 1}} {
		if _, err := date.New(bad[0], time.Month(bad[1]), bad[2]); !errors.Is(err, date.ErrSyntax) {
			t.Errorf("New(%v): error %v", bad, err)
		}
	}
	// Of takes the calendar date of t in t's location, not in UTC.
	gye := time.FixedZone("ECT", -5*3600)
	late := time.Date(2026, 12, 21, 23, 30, 0, 0, gye) // 2026-12-22 04:30 UTC
	if got := date.Of(late).String(); got != "2026-12-21" {
		t.Errorf("Of = %q", got)
	}
	if got := date.Must("2026-12-21").Time(); !got.Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)) || got.Location() != time.UTC {
		t.Errorf("Time = %v", got)
	}
}

func TestComparableByValue(t *testing.T) {
	if !reflect.TypeFor[date.Date]().Comparable() {
		t.Fatal("Date is not comparable")
	}
	a, b := date.Must("2026-12-21"), date.Of(time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC))
	if a != b {
		t.Error("the same date is not ==")
	}
	if !a.Before(date.Must("2026-12-22")) || a.Before(b) || !date.Must("2027-01-01").After(a) {
		t.Error("Before/After is wrong")
	}
}

func TestJSONRoundTrip(t *testing.T) {
	type wrap struct {
		D date.Date  `json:"d"`
		P *date.Date `json:"p"`
	}
	var w wrap
	if err := json.Unmarshal([]byte(`{"d": "2024-02-29", "p": null}`), &w); err != nil {
		t.Fatal(err)
	}
	if w.D.String() != "2024-02-29" || w.P != nil {
		t.Errorf("decoded %v %v", w.D, w.P)
	}
	b, err := json.Marshal(w)
	if err != nil || string(b) != `{"d":"2024-02-29","p":null}` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
	text, err := w.D.MarshalText()
	if err != nil || string(text) != "2024-02-29" {
		t.Errorf("MarshalText = %s, %v", text, err)
	}
	var back date.Date
	if err := back.UnmarshalText(text); err != nil || back != w.D {
		t.Errorf("UnmarshalText = %v, %v", back, err)
	}
}

func TestJSONRejects(t *testing.T) {
	for _, in := range []string{`null`, `20261221`, `"2026-02-30"`, `"2026-12-21T00:00:00Z"`, `"2026-12-1"`, `true`, `[]`, `"`, `""`} {
		var d date.Date
		if err := json.Unmarshal([]byte(in), &d); err == nil {
			t.Errorf("Unmarshal(%s) accepted", in)
		}
		if err := d.UnmarshalJSON([]byte(in)); !errors.Is(err, date.ErrSyntax) {
			t.Errorf("UnmarshalJSON(%s): %v", in, err)
		}
	}
	if err := new(date.Date).UnmarshalText([]byte("2026-02-30")); !errors.Is(err, date.ErrSyntax) {
		t.Errorf("UnmarshalText accepted an invalid date: %v", err)
	}
}

func TestZeroValue(t *testing.T) {
	var d date.Date
	if !d.IsZero() || date.Must("2026-12-21").IsZero() {
		t.Error("IsZero is wrong")
	}
	if d.String() != "" {
		t.Errorf("String = %q", d.String())
	}
	// The zero value is no date: writing it would send something Eidos never wrote.
	if _, err := json.Marshal(d); err == nil {
		t.Error("the zero value was marshaled")
	}
	if _, err := d.MarshalText(); !errors.Is(err, date.ErrSyntax) {
		t.Errorf("MarshalText of the zero value: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("Must did not panic")
		}
	}()
	date.Must("2026-02-30")
}
