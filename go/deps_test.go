package eidos

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// publicPackages are the packages users import: the root and, once it has Go files, webhooks.
func publicPackages() []string {
	pkgs := []string{"."}
	if m, _ := filepath.Glob("webhooks/*.go"); len(m) > 0 {
		pkgs = append(pkgs, "./webhooks")
	}
	return pkgs
}

// TestRuntimeDependencies keeps the closed list of runtime modules for what
// users import: test-only modules (validator, testify) must never reach it.
func TestRuntimeDependencies(t *testing.T) {
	args := append([]string{"list", "-deps", "-f", "{{if .Module}}{{.Module.Path}}{{end}}"}, publicPackages()...)
	out, err := exec.Command("go", args...).Output()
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

// TestTestOnlyModulesStayInFakeAPI: only internal/fakeapi (non-test code) may import the validator or testify.
func TestTestOnlyModulesStayInFakeAPI(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", "./...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	banned := []string{"github.com/pb33f/libopenapi", "github.com/stretchr/testify"}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasSuffix(f[0], "/internal/fakeapi") {
			continue
		}
		for _, imp := range f[1:] {
			for _, b := range banned {
				if strings.HasPrefix(imp, b) {
					t.Errorf("%s imports %s; only internal/fakeapi may", f[0], imp)
				}
			}
		}
	}
}
