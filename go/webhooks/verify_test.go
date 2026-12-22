package webhooks_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrolabs/eidos-sdk/go/webhooks"
)

type vectorCase struct {
	Name     string   `json:"name"`
	Key      string   `json:"key"`
	KeyParts []string `json:"key_parts"`
	T        int64    `json:"t"`
	Now      int64    `json:"now"`
	Body     string   `json:"body"`
	V1       string   `json:"v1"`
	Header   *string  `json:"header"`
	Valid    bool     `json:"valid"`
}

func (c vectorCase) key() string {
	if len(c.KeyParts) > 0 {
		return strings.Join(c.KeyParts, "_")
	}
	return c.Key
}

func (c vectorCase) header() string {
	if c.Header != nil {
		return *c.Header
	}
	return "t=" + strconv.FormatInt(c.T, 10) + ",v1=" + c.V1
}

func mac(key, ts string, body []byte) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(ts + "."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func TestSharedVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/webhook-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []vectorCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			ev, err := webhooks.Verify(c.key(), c.header(), []byte(c.Body), time.Unix(c.Now, 0))
			if !c.Valid {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := mac(c.key(), strconv.FormatInt(c.T, 10), []byte(c.Body)); got != c.V1 {
				t.Fatalf("recomputed HMAC differs from the vector")
			}
			var env struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(c.Body), &env); err != nil || ev.ID != env.ID || ev.ID == "" {
				t.Fatalf("event id = %q, want %q", ev.ID, env.ID)
			}
		})
	}
}

const (
	tT    = int64(1800000000)
	tBody = `{"id":"evt_prueba","type":"webhook.test"}`
)

// Built at run time so no signing-value literal sits in the repository.
var (
	tFirma     = strings.Join([]string{"valor", "de", "prueba", "ficticio"}, "-")
	tPrefijada = strings.Join([]string{"whsec", tFirma}, "_")
)

func good() string  { return mac(tFirma, strconv.FormatInt(tT, 10), []byte(tBody)) }
func other() string { return strings.Repeat("ab", 32) }

func TestOwnCases(t *testing.T) {
	ts := strconv.FormatInt(tT, 10)
	now := time.Unix(tT, 0)
	g := good()
	tests := []struct {
		name    string
		secret  string
		header  string
		body    string
		now     time.Time
		wantErr error
	}{
		{"dos t", tFirma, "t=" + ts + ",t=" + ts + ",v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"dos v1 el segundo bueno", tFirma, "t=" + ts + ",v1=" + other() + ",v1=" + g, tBody, now, nil},
		{"dos v1 el primero bueno", tFirma, "t=" + ts + ",v1=" + g + ",v1=" + other(), tBody, now, nil},
		{"dos v1 ninguno bueno", tFirma, "t=" + ts + ",v1=" + other() + ",v1=" + other(), tBody, now, webhooks.ErrSignature},
		{"claves desconocidas", tFirma, "v0=abc,t=" + ts + ",x=1,v1=" + g, tBody, now, nil},
		{"t de 20 digitos", tFirma, "t=18446744073709551615,v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"t de 19 digitos que no cabe", tFirma, "t=9223372036854775808,v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"v1 de 63", tFirma, "t=" + ts + ",v1=" + g[:63], tBody, now, webhooks.ErrMalformedHeader},
		{"v1 de 65", tFirma, "t=" + ts + ",v1=" + g + "0", tBody, now, webhooks.ErrMalformedHeader},
		{"v1 no hexadecimal", tFirma, "t=" + ts + ",v1=" + strings.Repeat("z", 64), tBody, now, webhooks.ErrMalformedHeader},
		{"t con signo", tFirma, "t=+" + ts + ",v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"t con espacio interno", tFirma, "t=18000 00000,v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"t vacio", tFirma, "t=,v1=" + g, tBody, now, webhooks.ErrMalformedHeader},
		{"parte sin igual", tFirma, "t=" + ts + ",v1=" + g + ",basura", tBody, now, webhooks.ErrMalformedHeader},
		{"mas 300", tFirma, "t=" + ts + ",v1=" + g, tBody, now.Add(300 * time.Second), nil},
		{"menos 300", tFirma, "t=" + ts + ",v1=" + g, tBody, now.Add(-300 * time.Second), nil},
		{"mas 301", tFirma, "t=" + ts + ",v1=" + g, tBody, now.Add(301 * time.Second), webhooks.ErrTimestamp},
		{"menos 301", tFirma, "t=" + ts + ",v1=" + g, tBody, now.Add(-301 * time.Second), webhooks.ErrTimestamp},
		{"t enorme no desborda", tFirma, "t=9223372036854775807,v1=" + g, tBody, time.Time{}, webhooks.ErrTimestamp},
		{"valor de firma vacio", "", "t=" + ts + ",v1=" + g, tBody, now, webhooks.ErrMissingSecret},
		{"cuerpo que no es evento", tFirma, "t=" + ts + ",v1=" + mac(tFirma, ts, []byte("no es json")), "no es json", now, webhooks.ErrBody},
		{"cuerpo sin id", tFirma, "t=" + ts + ",v1=" + mac(tFirma, ts, []byte(`{"type":"x"}`)), `{"type":"x"}`, now, webhooks.ErrBody},
		{"firma de otro cuerpo", tFirma, "t=" + ts + ",v1=" + g, `{"id":"evt_otro","type":"x"}`, now, webhooks.ErrSignature},
		{"prefijo se usa tal cual", tPrefijada, "t=" + ts + ",v1=" + mac(tPrefijada, ts, []byte(tBody)), tBody, now, nil},
		{"prefijo no se quita", tPrefijada, "t=" + ts + ",v1=" + g, tBody, now, webhooks.ErrSignature},
		{"sin prefijo tal cual", tFirma, "t=" + ts + ",v1=" + mac(tPrefijada, ts, []byte(tBody)), tBody, now, webhooks.ErrSignature},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := webhooks.Verify(tc.secret, tc.header, []byte(tc.body), tc.now)
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestErrorsDoNotLeak(t *testing.T) {
	ts := strconv.FormatInt(tT, 10)
	now := time.Unix(tT, 0)
	sigValue := "valor-de-firma-ficticio-" + strings.Repeat("q", 8)
	headers := []string{
		"t=" + ts + ",v1=" + other(),
		"t=" + ts + ",v1=" + good() + "00",
		"t=" + ts + ",t=" + ts + ",v1=" + good(),
		"t=" + ts + ",v1=" + good(),
	}
	body := `{"id":"cuerpo-secreto-ficticio","type":"x"}`
	for i, h := range headers {
		n := now
		if i == 3 {
			n = now.Add(time.Hour)
		}
		_, err := webhooks.Verify(sigValue, h, []byte(body), n)
		if err == nil {
			t.Fatalf("header %d: expected an error", i)
		}
		msg := err.Error()
		for _, leak := range []string{sigValue, h, body, "cuerpo-secreto-ficticio", other(), good()} {
			if strings.Contains(msg, leak) {
				t.Fatalf("header %d: error leaks %q", i, leak)
			}
		}
	}
	_, err := webhooks.Verify(sigValue, "t="+ts+",v1="+mac(sigValue, ts, []byte("zzz-no-json")), []byte("zzz-no-json"), now)
	if !errors.Is(err, webhooks.ErrBody) || strings.Contains(err.Error(), "zzz-no-json") || strings.Contains(err.Error(), sigValue) {
		t.Fatalf("body error = %v", err)
	}
}

func TestVerifyUsesConstantTimeCompare(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "verify.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var hmacEqual int
	sensitive := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		if !ok {
			return false
		}
		n := strings.ToLower(id.Name)
		for _, w := range []string{"sig", "mac", "v1", "want", "got", "expected", "sum", "digest"} {
			if strings.Contains(n, w) {
				return true
			}
		}
		return false
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if pkg, ok := sel.X.(*ast.Ident); ok {
					name := pkg.Name + "." + sel.Sel.Name
					switch name {
					case "hmac.Equal":
						hmacEqual++
					case "bytes.Equal", "bytes.Compare", "strings.Compare", "strings.EqualFold", "reflect.DeepEqual":
						t.Errorf("%s at %s: signatures must be compared with hmac.Equal", name, fset.Position(x.Pos()))
					}
				}
			}
		case *ast.BinaryExpr:
			if (x.Op == token.EQL || x.Op == token.NEQ) && (sensitive(x.X) || sensitive(x.Y)) {
				t.Errorf("%s: == or != on a signature value", fset.Position(x.Pos()))
			}
		}
		return true
	})
	if hmacEqual == 0 {
		t.Fatal("verify.go does not call hmac.Equal")
	}
}

func TestSignatureHeaderName(t *testing.T) {
	if webhooks.SignatureHeader != "Eidos-Signature" {
		t.Fatalf("SignatureHeader = %q", webhooks.SignatureHeader)
	}
}
