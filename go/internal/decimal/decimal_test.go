package decimal_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdec "github.com/shopspring/decimal"

	"github.com/marrolabs/eidos-sdk/go/internal/decimal"
)

func TestParse(t *testing.T) {
	accept := []string{"0", "10.00", "-1.5", "123456789012345678901234567890.123456"}
	for _, s := range accept {
		d, err := decimal.Parse(s)
		if err != nil {
			t.Errorf("Parse(%q): unexpected error %v", s, err)
			continue
		}
		if d.String() != s {
			t.Errorf("Parse(%q).String() = %q", s, d.String())
		}
	}
	reject := []string{"", " 1", "1 ", "+1", "1e3", ".5", "5.", "1,00", "−1", "１", "NaN"}
	for _, s := range reject {
		_, err := decimal.Parse(s)
		if !errors.Is(err, decimal.ErrSyntax) {
			t.Errorf("Parse(%q): error %v does not wrap ErrSyntax", s, err)
			continue
		}
		if s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("Parse(%q): error repeats the input: %v", s, err)
		}
	}
}

func TestMust(t *testing.T) {
	if decimal.Must("1.20").String() != "1.20" {
		t.Error("Must lost the text")
	}
	defer func() {
		if recover() == nil {
			t.Error("Must(\"x\") did not panic")
		}
	}()
	decimal.Must("x")
}

func TestKeepsTheText(t *testing.T) {
	d := decimal.Must("10.00")
	if d.String() != "10.00" {
		t.Errorf("String = %q", d.String())
	}
	b, err := json.Marshal(d)
	if err != nil || string(b) != `"10.00"` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
	var back decimal.Decimal
	if err := json.Unmarshal([]byte(`"0.00"`), &back); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(back)
	if string(b) != `"0.00"` {
		t.Errorf("round trip = %s", b)
	}
	want := sdec.RequireFromString("2.50")
	if got := decimal.From(want).String(); got != "2.50" {
		t.Errorf("From(...).String() = %q, want 2.50", got)
	}
	if got := decimal.From(sdec.New(1, 3)).String(); got != "1000" {
		t.Errorf("From(New(1,3)).String() = %q, want 1000", got)
	}
	b, _ = json.Marshal(decimal.From(want))
	if string(b) != `"2.50"` {
		t.Errorf("From marshal = %s", b)
	}
	if !decimal.Must("1.50").Decimal().Equal(sdec.RequireFromString("1.5")) {
		t.Error("Decimal() lost the value")
	}
}

func TestRejectsJSONNumbersAndNull(t *testing.T) {
	for _, in := range []string{`10.5`, `null`, `true`, `"1e3"`, `[]`, `"`} {
		var d decimal.Decimal
		if err := json.Unmarshal([]byte(in), &d); err == nil {
			t.Errorf("Unmarshal(%s) accepted", in)
		}
		if err := d.UnmarshalJSON([]byte(in)); err == nil {
			t.Errorf("UnmarshalJSON(%s) accepted", in)
		}
	}
}

func TestZeroValue(t *testing.T) {
	var d decimal.Decimal
	if !d.Decimal().IsZero() {
		t.Error("zero value is not zero")
	}
	if d.String() != "0" {
		t.Errorf("String = %q", d.String())
	}
	b, err := json.Marshal(d)
	if err != nil || string(b) != `"0"` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
}

func TestDoesNotTouchShopspringGlobals(t *testing.T) {
	trim, quoteless := sdec.TrimTrailingZeros, sdec.MarshalJSONWithoutQuotes
	defer func() { sdec.TrimTrailingZeros, sdec.MarshalJSONWithoutQuotes = trim, quoteless }()
	sdec.TrimTrailingZeros = true
	sdec.MarshalJSONWithoutQuotes = true
	b, err := json.Marshal(decimal.Must("2.00"))
	if err != nil || string(b) != `"2.00"` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
	sdec.TrimTrailingZeros = false
	sdec.MarshalJSONWithoutQuotes = false
	b, _ = json.Marshal(decimal.Must("2.00"))
	if string(b) != `"2.00"` {
		t.Errorf("Marshal = %s", b)
	}
	for _, trimFlag := range []bool{true, false} {
		sdec.TrimTrailingZeros = trimFlag
		sdec.MarshalJSONWithoutQuotes = trimFlag
		f := decimal.From(sdec.RequireFromString("2.50"))
		b, _ := json.Marshal(f)
		if string(b) != `"2.50"` || f.String() != "2.50" {
			t.Errorf("From value with global %v: %s / %s", trimFlag, b, f.String())
		}
	}
	sdec.TrimTrailingZeros, sdec.MarshalJSONWithoutQuotes = false, false
	if sdec.TrimTrailingZeros || sdec.MarshalJSONWithoutQuotes {
		t.Error("the package changed a shopspring global")
	}
}
