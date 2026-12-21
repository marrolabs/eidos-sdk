// Command genmodels writes go/models_gen.go, go/errors_gen.go and go/events_gen.go: a public alias in package eidos
// for every schema of the contract (and the types and constants they use),
// because package internal/gen cannot be imported by users of the SDK.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	spec := flag.String("spec", "", "path of the OpenAPI contract")
	source := flag.String("source", "", "path of SOURCE.json")
	genFile := flag.String("gen", "", "path of the generated internal/gen/gen.go")
	out := flag.String("out", "", "directory where models_gen.go, errors_gen.go and events_gen.go are written")
	flag.Parse()
	if err := run(*spec, *source, *genFile, *out); err != nil {
		fmt.Fprintln(os.Stderr, "genmodels:", err)
		os.Exit(1)
	}
}

func run(spec, source, genFile, out string) error {
	var in Input
	for _, f := range []struct {
		path string
		dst  *[]byte
	}{{spec, &in.Spec}, {source, &in.Source}, {genFile, &in.Gen}} {
		b, err := os.ReadFile(f.path)
		if err != nil {
			return err
		}
		*f.dst = b
	}
	b, err := Generate(in)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "models_gen.go"), b, 0o644); err != nil {
		return err
	}
	e, err := GenerateErrors(in.Spec)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "errors_gen.go"), e, 0o644); err != nil {
		return err
	}
	ev, err := GenerateEvents(in.Spec, in.Gen)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "events_gen.go"), ev, 0o644)
}
