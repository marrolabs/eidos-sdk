package eidos_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	eidos "github.com/marrolabs/eidos-sdk/go"
)

func TestDateFacade(t *testing.T) {
	d, err := eidos.ParseDate("2026-12-21")
	if err != nil || d.String() != "2026-12-21" {
		t.Fatalf("ParseDate = %v, %v", d, err)
	}
	n, err := eidos.NewDate(2026, time.December, 21)
	if err != nil || n != d {
		t.Errorf("NewDate = %v, %v", n, err)
	}
	if of, err := eidos.DateOf(time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)); err != nil || of != d {
		t.Errorf("DateOf = %v, %v", of, err)
	}
	// The day is the one of t's own location.
	ecuador := time.FixedZone("ECT", -5*3600)
	if of, err := eidos.DateOf(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC).In(ecuador)); err != nil || of != d {
		t.Errorf("DateOf in Ecuador = %v, %v", of, err)
	}
	// The zero time is no time, not 0001-01-01; years outside 1..9999 are
	// rejected like NewDate rejects them.
	for _, bad := range []time.Time{
		{}, time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC), time.Time{}.In(ecuador),
		time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC), time.Date(0, time.December, 31, 12, 0, 0, 0, time.UTC),
	} {
		of, err := eidos.DateOf(bad)
		if !errors.Is(err, eidos.ErrInvalidArgument) || !errors.Is(err, eidos.ErrDateSyntax) || !of.IsZero() {
			t.Errorf("DateOf(%v) = %v, %v; want the zero Date and an error", bad, of, err)
		}
	}
	if first, err := eidos.DateOf(time.Date(1, time.January, 1, 12, 0, 0, 0, time.UTC)); err != nil || first.String() != "0001-01-01" {
		t.Errorf("DateOf(0001-01-01 noon) = %v, %v", first, err)
	}
	if !d.Time().Equal(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Time = %v", d.Time())
	}
	for _, bad := range []string{"2026-02-30", "21/12/2026", "2026-12-21T00:00:00Z"} {
		_, err := eidos.ParseDate(bad)
		if !errors.Is(err, eidos.ErrInvalidArgument) || !errors.Is(err, eidos.ErrDateSyntax) {
			t.Errorf("ParseDate(%q): %v", bad, err)
		}
	}
	if _, err := eidos.NewDate(2026, time.February, 30); !errors.Is(err, eidos.ErrInvalidArgument) || !errors.Is(err, eidos.ErrDateSyntax) {
		t.Errorf("NewDate(2026-02-30): %v", err)
	}
	// A decoded receipt carries the date as the SDK's Date.
	var r eidos.Receipt
	if err := json.Unmarshal([]byte(`{"issue_date": "2026-12-21"}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.IssueDate == nil || *r.IssueDate != d {
		t.Errorf("Receipt.IssueDate = %v", r.IssueDate)
	}
	if err := json.Unmarshal([]byte(`{"issue_date": "2026-12-21T05:00:00Z"}`), &r); err == nil {
		t.Error("a timestamp was accepted as a date")
	}
}
