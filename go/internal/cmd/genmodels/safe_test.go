package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

const injected = "func init() { panic(\"injected from contract\") }"

func TestEventsRejectsAHostileWebhookName(t *testing.T) {
	for _, name := range []string{
		"zz.x\n" + injected + "\n//",
		"Upper.case",
		"nodot",
		"a.b c",
		"a.b\u2028c",
		"",
	} {
		spec, _ := jsonQuote(name)
		doc := `{"webhooks": {` + spec + `: {"post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/AEvent"}}}}}}}, "components": {"schemas": {"AEvent": {}}}}`
		out, err := GenerateEvents([]byte(doc), []byte(toyEventsGen))
		if err == nil {
			t.Errorf("%q: accepted; output:\n%s", name, out)
		}
	}
}

func TestRejectsHostileSchemaNames(t *testing.T) {
	for _, name := range []string{"Zeta\n" + injected, "Zeta Two", "Zeta.Two", "1Zeta", "Zeta;", ""} {
		q, _ := jsonQuote(name)
		doc := `{"components": {"schemas": {` + q + `: {}}}}`
		if _, err := Generate(Input{Spec: []byte(doc), Source: []byte(toySource), Gen: []byte(toyGen)}); err == nil {
			t.Errorf("Generate accepted schema name %q", name)
		}
		ref, _ := jsonQuote("#/components/schemas/" + name)
		doc = `{"webhooks": {"a.b": {"post": {"requestBody": {"content": {"application/json": {"schema": {"$ref": ` + ref + `}}}}}}}, "components": {"schemas": {` + q + `: {}}}}`
		if _, err := GenerateEvents([]byte(doc), []byte(toyEventsGen)); err == nil {
			t.Errorf("GenerateEvents accepted schema name %q", name)
		}
	}
}

func TestContractTextInCommentsIsInert(t *testing.T) {
	hostile := "Fine.\n" + injected + "\r\n\x00\u202e\u2028" + injected + "\x1b[31m"
	q, _ := jsonQuote(hostile)
	spec := `{"components": {"schemas": {"Zeta": {"description": ` + q + `},
	  "Problem": {"properties": {"code": {"x-eidos-codes": [{"code": "bad_one", "status": 400, "title": ` + q + `}]}}}}}}`
	for name, gen := range map[string]func() ([]byte, error){
		"models": func() ([]byte, error) {
			return Generate(Input{Spec: []byte(spec), Source: []byte(toySource), Gen: []byte(toyGen)})
		},
		"errors": func() ([]byte, error) { return GenerateErrors([]byte(spec)) },
	} {
		out, err := gen()
		if err != nil {
			t.Fatalf("%s: hostile comment text must never make generation fail: %v", name, err)
		}
		f, perr := parser.ParseFile(token.NewFileSet(), name+".go", out, parser.ParseComments)
		if perr != nil {
			t.Fatalf("%s: output does not parse: %v", name, perr)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == "init" {
				t.Errorf("%s: injected init function", name)
			}
		}
		for _, r := range string(out) {
			if r == '\u202e' || r == '\u2028' || r == 0 || r == 0x1b || r == '\r' {
				t.Errorf("%s: control character %U in output", name, r)
			}
		}
	}
}

func jsonQuote(s string) (string, error) {
	b, err := json.Marshal(s)
	return string(b), err
}
