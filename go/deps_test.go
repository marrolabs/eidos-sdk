package eidos

import (
	"os/exec"
	"strings"
	"testing"
)

// TestRuntimeDependencies keeps the closed list of runtime modules: test-only
// modules (validator, testify) must never reach a non-test package.
func TestRuntimeDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if .Module}}{{.Module.Path}}{{end}}", "./...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	allowed := map[string]bool{
		"github.com/marrolabs/eidos-sdk/go":  true,
		"github.com/shopspring/decimal":      true,
		"github.com/oapi-codegen/runtime":    true,
		"github.com/google/uuid":             true,
		"github.com/apapsch/go-jsonmerge/v2": true,
	}
	for _, m := range strings.Fields(string(out)) {
		if !allowed[m] {
			t.Errorf("runtime dependency outside the closed list: %s", m)
		}
	}
}
