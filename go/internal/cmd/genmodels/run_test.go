package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWritesTheGeneratedFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"spec.json": toySpec, "source.json": toySource, "gen.go": toyGen}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := func(n string) string { return filepath.Join(dir, n) }
	if err := run(p("spec.json"), p("source.json"), p("gen.go"), dir); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(p("models_gen.go"))
	if err != nil || !strings.Contains(string(out), "type Alpha = gen.Alpha") {
		t.Errorf("models_gen.go: %v\n%s", err, out)
	}
	ev, err := os.ReadFile(p("events_gen.go"))
	if err != nil || !strings.Contains(string(ev), "func (e Event) AsZeta()") {
		t.Errorf("events_gen.go: %v\n%s", err, ev)
	}
	if err := run(p("nope.json"), p("source.json"), p("gen.go"), dir); err == nil {
		t.Error("a missing input was accepted")
	}
	if err := run(p("spec.json"), p("source.json"), p("gen.go"), p("missing-dir")); err == nil {
		t.Error("an unwritable output was accepted")
	}
}
