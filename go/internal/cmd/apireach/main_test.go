package main

import (
	"slices"
	"strings"
	"testing"
)

func TestReachOfTheRealModule(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks the whole module from source")
	}
	names, err := reach("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(names, "ReceiptEvent") {
		t.Error("a type the facade re-exports with an alias is reachable")
	}
	for _, n := range names {
		if strings.HasSuffix(n, "Params") || n == "ClientInterface" {
			t.Errorf("%s is not shown by the public API", n)
		}
	}
}

func TestReachFailsClosed(t *testing.T) {
	if _, err := reach(t.TempDir()); err == nil {
		t.Error("a directory without go.mod must fail")
	}
	if _, err := parseModule(strings.NewReader("go 1.26\n")); err == nil {
		t.Error("go.mod without a module line must fail")
	}
}
