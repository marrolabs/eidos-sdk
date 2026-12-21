package eidos_test

import (
	"encoding/json"
	"errors"
	"testing"

	sdec "github.com/shopspring/decimal"

	eidos "github.com/marrolabs/eidos-sdk/go"
)

func TestDecimalFacade(t *testing.T) {
	d, err := eidos.ParseDecimal("10.00")
	if err != nil {
		t.Fatal(err)
	}
	var m eidos.Money = d
	b, _ := json.Marshal(m)
	if string(b) != `"10.00"` {
		t.Errorf("Marshal = %s", b)
	}
	if _, err := eidos.ParseDecimal("1e3"); err == nil {
		t.Error("ParseDecimal accepted an exponent")
	}
	if eidos.MustDecimal("-1.5").String() != "-1.5" {
		t.Error("MustDecimal lost the text")
	}
	if got := eidos.NewDecimal(sdec.RequireFromString("2.5")).String(); got != "2.5" {
		t.Errorf("NewDecimal = %q", got)
	}
}

func TestParseDecimalErrorsCanBeNamed(t *testing.T) {
	for _, s := range []string{"1e3", "", "1,5", "+1", " 1"} {
		_, err := eidos.ParseDecimal(s)
		if !errors.Is(err, eidos.ErrDecimalSyntax) {
			t.Errorf("%q: %v does not wrap ErrDecimalSyntax", s, err)
		}
		if !errors.Is(err, eidos.ErrInvalidArgument) {
			t.Errorf("%q: %v does not wrap ErrInvalidArgument (a local error)", s, err)
		}
	}
	defer func() {
		err, _ := recover().(error)
		if !errors.Is(err, eidos.ErrDecimalSyntax) || !errors.Is(err, eidos.ErrInvalidArgument) {
			t.Errorf("MustDecimal panicked with %v", err)
		}
	}()
	eidos.MustDecimal("1e3")
}
