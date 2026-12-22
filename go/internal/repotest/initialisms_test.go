package repotest_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// stringList returns the elements of the []string literal assigned to name in a Go file.
func stringList(t *testing.T, path, name string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok || len(vs.Names) != 1 || vs.Names[0].Name != name || len(vs.Values) != 1 {
			return true
		}
		lit, ok := vs.Values[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		found = true
		for _, e := range lit.Elts {
			if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
				s, _ := strconv.Unquote(b.Value)
				out = append(out, s)
			}
		}
		return false
	})
	if !found {
		t.Fatalf("%s: no []string literal %s", path, name)
	}
	return out
}

func requireGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		if os.Getenv("EIDOS_SDK_REQUIRE_REPO") == "1" {
			t.Fatal("no go tool")
		}
		t.Skip("no go tool")
	}
}

// genmodels spells error codes and webhook names with oapi-codegen's default
// initialisms plus the additional ones of oapi-codegen.yaml: its copy of the
// default list must be the one of the pinned oapi-codegen.
func TestGenmodelsCopiesOapiCodegenInitialisms(t *testing.T) {
	root := repoRoot(t)
	requireGo(t)
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/oapi-codegen/oapi-codegen/v2")
	cmd.Dir = filepath.Join(root, "tools")
	dir, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list oapi-codegen: %v", err)
	}
	want := stringList(t, filepath.Join(strings.TrimSpace(string(dir)), "pkg", "codegen", "utils.go"), "initialismsList")
	got := stringList(t, filepath.Join(root, "go", "internal", "cmd", "genmodels", "initialisms.go"), "oapiCodegenInitialisms")
	if !slices.Equal(got, want) {
		t.Errorf("genmodels oapiCodegenInitialisms = %v\nwant oapi-codegen's %v", got, want)
	}
}

// Every error code gets the same casing from genmodels (Code<X> in
// errors_gen.go) as from oapi-codegen (an enum of the codes, with the same
// configuration as gen.go).
func TestErrorCodeNamesMatchOapiCodegen(t *testing.T) {
	root := repoRoot(t)
	requireGo(t)
	raw, err := os.ReadFile(filepath.Join(root, "openapi", "v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas struct {
				Problem struct {
					Properties struct {
						Code struct {
							Codes []struct {
								Code string `json:"code"`
							} `json:"x-eidos-codes"`
						} `json:"code"`
					} `json:"properties"`
				} `json:"Problem"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, c := range doc.Components.Schemas.Problem.Properties.Code.Codes {
		codes = append(codes, c.Code)
	}
	if len(codes) == 0 {
		t.Fatal("the contract has no x-eidos-codes")
	}
	spec, _ := json.Marshal(map[string]any{
		"openapi": "3.1.0", "info": map[string]any{"title": "codes", "version": "1"}, "paths": map[string]any{},
		"components": map[string]any{"schemas": map[string]any{"Codes": map[string]any{"type": "string", "enum": codes}}},
	})
	cfg, err := os.ReadFile(filepath.Join(root, "go", "internal", "gen", "oapi-codegen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	modelsOnly := strings.Replace(string(cfg), "  client: true\n", "", 1)
	for _, f := range []struct{ name, body string }{{"spec.json", string(spec)}, {"cfg.yaml", modelsOnly}} {
		if err := os.WriteFile(filepath.Join(tmp, f.name), []byte(f.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "tool", "-modfile="+filepath.Join(root, "tools", "go.mod"), "oapi-codegen",
		"-config", filepath.Join(tmp, "cfg.yaml"), "-o", filepath.Join(tmp, "out.go"), filepath.Join(tmp, "spec.json"))
	cmd.Dir = filepath.Join(root, "go", "internal", "gen")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("oapi-codegen: %v\n%s", err, out)
	}
	names := func(path, prefix string) map[string]string { // code -> suffix after prefix
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		re := regexp.MustCompile(`(?m)^\s*` + prefix + `(\w+)\s+(?:Codes\s+)?=\s+"([a-z0-9_]+)"`)
		for _, s := range re.FindAllStringSubmatch(string(b), -1) {
			m[s[2]] = s[1]
		}
		return m
	}
	oapi := names(filepath.Join(tmp, "out.go"), "Codes")
	ours := names(filepath.Join(root, "go", "errors_gen.go"), "Code")
	for _, c := range codes {
		if oapi[c] == "" || oapi[c] != ours[c] {
			t.Errorf("code %s: genmodels Code%s, oapi-codegen Codes%s", c, ours[c], oapi[c])
		}
	}
}
