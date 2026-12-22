package repotest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const toyBase = `package toy

import "example.invalid/toy/go/internal/gen"

type T struct{ A string }

// R is an alias of a generated type: its fields are public API.
type R = gen.R

func Gone() {}

const Version = "1.0.0"

const ContractSHA256 = "aaaa"
`

const toyGenBase = `package gen

type Named string

type R struct{ A string }

type ClientInterface interface {
	X()
	Z()
}
`

// toyAPIRepo builds a repository with the real scripts and tools, a toy module
// at go/ (a public package with an alias to internal/gen) and, if tag is set,
// the tag go/v1.0.0 on that state. The working tree is left clean.
func toyAPIRepo(t testing.TB, tag bool) string {
	t.Helper()
	root := repoRoot(t)
	work := t.TempDir()
	git(t, work, "init", "-q", "-b", "main")
	copyTree(t, filepath.Join(root, "scripts"), filepath.Join(work, "scripts"))
	copyTree(t, filepath.Join(root, "tools"), filepath.Join(work, "tools"))
	writeFile(t, filepath.Join(work, "go", "go.mod"), []byte("module example.invalid/toy/go\n\ngo 1.26\n"))
	writeFile(t, filepath.Join(work, "go", "toy.go"), []byte(toyBase))
	writeFile(t, filepath.Join(work, "go", "internal", "gen", "gen.go"), []byte(toyGenBase))
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	if tag {
		git(t, work, "tag", "-a", "go/v1.0.0", "-m", "x")
	}
	return work
}

func apicheck(t testing.TB, work string, env ...string) (string, int) {
	t.Helper()
	return run(t, work, append(gitEnv(), env...), filepath.Join(work, "scripts", "apicheck"))
}

func TestAPICheck(t *testing.T) {
	rep := strings.Replace
	cases := []struct {
		name   string
		tag    bool
		toy    string // public package
		gen    string // internal/gen
		wantOK bool
		want   string
	}{
		{"nothing to compare", false, toyBase, toyGenBase, true, "sin versión 1.x publicada: nada que comparar"},
		{"unchanged", true, toyBase, toyGenBase, true, ""},
		{"added field", true, rep(toyBase, "A string }", "A string; B int }", 1), toyGenBase, true, ""},
		{"field T to *T", true, rep(toyBase, "A string", "A *string", 1), toyGenBase, false, "T.A"},
		{"removed exported func", true, rep(toyBase, "func Gone() {}", "", 1), toyGenBase, false, "Gone"},
		{"aliased generated type: added field", true, toyBase, rep(toyGenBase, "R struct{ A string }", "R struct{ A string; B int }", 1), true, ""},
		{"aliased generated type: A to *A", true, toyBase, rep(toyGenBase, "R struct{ A string }", "R struct{ A *string }", 1), false, "internal/gen.R.A"},
		{"aliased generated type: string to named type", true, toyBase, rep(toyGenBase, "R struct{ A string }", "R struct{ A Named }", 1), false, "internal/gen.R.A"},
		{"generated client interface: method added and changed", true, toyBase, rep(rep(toyGenBase, "X()", "X(); Y()", 1), "Z()", "Z(int)", 1), true, ""},
		{"generated client interface: method removed", true, toyBase, rep(toyGenBase, "\tZ()\n", "", 1), false, "ClientInterface.Z"},
		{"generated client interface: removed altogether", true, toyBase, rep(toyGenBase, "type ClientInterface interface {\n\tX()\n\tZ()\n}", "", 1), false, "ClientInterface"},
		{"Version and ContractSHA256 values change", true, rep(rep(toyBase, "1.0.0", "1.1.0", 1), "aaaa", "bbbb", 1), toyGenBase, true, ""},
		{"Version retyped", true, rep(toyBase, `const Version = "1.0.0"`, "const Version = 1", 1), toyGenBase, false, "Version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := toyAPIRepo(t, tc.tag)
			writeFile(t, filepath.Join(work, "go", "toy.go"), []byte(tc.toy))
			writeFile(t, filepath.Join(work, "go", "internal", "gen", "gen.go"), []byte(tc.gen))
			out, code := apicheck(t, work)
			if (code == 0) != tc.wantOK {
				t.Fatalf("exit %d, want ok=%v:\n%s", code, tc.wantOK, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestAPICheckPicksTheLatestV1Tag(t *testing.T) {
	work := toyAPIRepo(t, true)
	// v1.0.10 must win over v1.0.2 (version order, not text order); a v0 tag and
	// a pre-release are ignored.
	git(t, work, "tag", "-a", "go/v1.0.2", "-m", "x")
	writeFile(t, filepath.Join(work, "go", "toy.go"), []byte(strings.Replace(toyBase, "func Gone() {}", "", 1)))
	git(t, work, "commit", "-q", "-am", "drop Gone")
	git(t, work, "tag", "-a", "go/v1.0.10", "-m", "x")
	git(t, work, "tag", "-a", "go/v0.9.0", "-m", "x")
	git(t, work, "tag", "-a", "go/v1.9.0-rc1", "-m", "x")
	out, code := apicheck(t, work)
	if code != 0 {
		t.Fatalf("Gone was already gone in the latest tag; exit %d:\n%s", code, out)
	}
}

// fakeBin writes an executable shell script named name in a new directory and
// returns an environment whose PATH starts with it. The script may call the real
// tool at $REAL.
func fakeBin(t testing.TB, name, body string) []string {
	t.Helper()
	real, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nREAL=" + real + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
}

func TestAPICheckFailsClosedWithTheCause(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, work string) []string
		want  string
	}{
		{"git archive fails", func(t *testing.T, work string) []string {
			return fakeBin(t, "git", `if [ "$1" = archive ]; then echo "causa-archive" >&2; exit 1; fi
exec "$REAL" "$@"`)
		}, "causa-archive"},
		{"the apidiff tool is not available", func(t *testing.T, work string) []string {
			if err := os.Remove(filepath.Join(work, "tools", "go.mod")); err != nil {
				t.Fatal(err)
			}
			return nil
		}, "go.mod"},
		{"apidiff writes an empty export", func(t *testing.T, work string) []string {
			return fakeBin(t, "go", `if [ "$1" = tool ]; then
  while [ $# -gt 0 ]; do if [ "$1" = -w ]; then : > "$2"; exit 0; fi; shift; done
fi
exec "$REAL" "$@"`)
		}, "vacío"},
		{"apidiff fails when comparing", func(t *testing.T, work string) []string {
			return fakeBin(t, "go", `if [ "$1" = tool ]; then
  for a in "$@"; do if [ "$a" = -incompatible ]; then echo "causa-apidiff" >&2; exit 3; fi; done
fi
exec "$REAL" "$@"`)
		}, "causa-apidiff"},
		{"apidiff prints an unexpected format", func(t *testing.T, work string) []string {
			return fakeBin(t, "go", `if [ "$1" = tool ]; then
  for a in "$@"; do if [ "$a" = -incompatible ]; then echo "Formato nuevo: algo cambió"; exit 0; fi; done
fi
exec "$REAL" "$@"`)
		}, "formato"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := toyAPIRepo(t, true)
			env := tc.setup(t, work)
			out, code := apicheck(t, work, env...)
			if code == 0 {
				t.Fatalf("expected a failure, got success:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks the cause %q:\n%s", tc.want, out)
			}
		})
	}
}
