package eidos_test

import (
	"encoding/json"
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
