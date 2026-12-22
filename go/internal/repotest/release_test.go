package repotest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	releaseSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	releaseVer = "9.8.7"
)

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"EIDOS_SDK_SKIP_VERIFY=1",
	)
}

func git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, code := run(t, dir, gitEnv(), "git", args...)
	if code != 0 {
		t.Fatalf("git %v: %s", args, out)
	}
	return out
}

func changelog(ver, sha string) []byte {
	return []byte("# Cambios\n\n## " + ver + "\n\n- Primera versión.\n- Generado desde el contrato (SHA-256 `" + sha + "`).\n")
}

func versionGo(ver string) []byte {
	return []byte("package eidos\n\n// Version is the SDK version.\nconst Version = \"" + ver + "\"\n")
}

func sourceJSON(url string) []byte {
	return []byte(`{"contract":{"url":"` + url + `","fetched_at":"2026-12-20T17:20:00-05:00","sha256":"` + releaseSHA + `"},` +
		`"webhook_vectors":{"url":"https://example.invalid/v.json","fetched_at":"2026-12-20T17:20:00-05:00","sha256":"` + releaseSHA + `"}}`)
}

// releaseRepo builds a work clone (branch main, in step with a local bare remote)
// that satisfies every release rule for releaseVer.
func releaseRepo(t testing.TB) string {
	t.Helper()
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	work := filepath.Join(base, "work")
	git(t, base, "init", "-q", "--bare", "-b", "main", remote)
	git(t, base, "init", "-q", "-b", "main", work)
	copyTree(t, filepath.Join(repoRoot(t), "scripts"), filepath.Join(work, "scripts"))
	writeFile(t, filepath.Join(work, "openapi", "SOURCE.json"), sourceJSON("https://api.example.invalid/v1/openapi.json"))
	writeFile(t, filepath.Join(work, "go", "version.go"), versionGo(releaseVer))
	writeFile(t, filepath.Join(work, "go", "CHANGELOG.md"), changelog(releaseVer, releaseSHA))
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "base")
	git(t, work, "remote", "add", "origin", remote)
	git(t, work, "push", "-q", "-u", "origin", "main")
	return work
}

func releaseGo(t testing.TB, work string, args ...string) (string, int) {
	t.Helper()
	return run(t, work, gitEnv(), filepath.Join(work, "scripts", "release-go"), args...)
}

func commitAll(t testing.TB, work, msg string) {
	t.Helper()
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", msg)
}

func TestReleaseGoDryRunPrintsCommandsAndCreatesNothing(t *testing.T) {
	work := releaseRepo(t)
	out, code := releaseGo(t, work, releaseVer, "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{
		"git tag -a go/v" + releaseVer,
		"git push origin go/v" + releaseVer,
		"GOPROXY=https://proxy.golang.org go list -m github.com/marrolabs/eidos-sdk/go@v" + releaseVer,
		"https://pkg.go.dev/github.com/marrolabs/eidos-sdk/go@v" + releaseVer,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if tags := git(t, work, "tag", "-l"); strings.TrimSpace(tags) != "" {
		t.Errorf("dry run created tags: %q", tags)
	}
	if rt := git(t, work, "ls-remote", "--tags", "origin"); strings.TrimSpace(rt) != "" {
		t.Errorf("dry run pushed tags: %q", rt)
	}
}

func TestReleaseGoRefuses(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		setup func(t *testing.T, work string)
		want  string
	}{
		{"malformed version", []string{"1.2", "--dry-run"}, nil, "versión"},
		{"malformed version with v", []string{"v" + releaseVer, "--dry-run"}, nil, "versión"},
		{"local tag exists", nil, func(t *testing.T, w string) {
			git(t, w, "tag", "-a", "go/v"+releaseVer, "-m", "x")
		}, "ya existe"},
		{"remote tag exists", nil, func(t *testing.T, w string) {
			git(t, w, "tag", "-a", "go/v"+releaseVer, "-m", "x")
			git(t, w, "push", "-q", "origin", "go/v"+releaseVer)
			git(t, w, "tag", "-d", "go/v"+releaseVer)
		}, "ya existe"},
		{"not on main", nil, func(t *testing.T, w string) {
			git(t, w, "switch", "-q", "-c", "feat/otra")
		}, "main"},
		{"dirty tree", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "sucio.txt"), []byte("x"))
		}, "sucio"},
		{"head differs from origin/main", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "extra.txt"), []byte("x"))
			commitAll(t, w, "local")
		}, "origin/main"},
		{"source is a local eidos checkout (D4)", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "openapi", "SOURCE.json"), sourceJSON("eidos@0123abc"))
			commitAll(t, w, "src")
			git(t, w, "push", "-q", "origin", "main")
		}, "eidos@"},
		{"version differs", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "go", "version.go"), versionGo("0.0.1-dev"))
			commitAll(t, w, "ver")
			git(t, w, "push", "-q", "origin", "main")
		}, "Version"},
		{"changelog lacks the section", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "go", "CHANGELOG.md"), changelog("1.0.0", releaseSHA))
			commitAll(t, w, "cl")
			git(t, w, "push", "-q", "origin", "main")
		}, "CHANGELOG"},
		{"changelog lacks the contract hash", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "go", "CHANGELOG.md"), changelog(releaseVer, strings.Repeat("f", 64)))
			commitAll(t, w, "cl")
			git(t, w, "push", "-q", "origin", "main")
		}, "SHA-256"},
		{"changelog still has a TODO(coordinador)", nil, func(t *testing.T, w string) {
			writeFile(t, filepath.Join(w, "go", "CHANGELOG.md"), append(changelog(releaseVer, releaseSHA), []byte("TODO(coordinador): reemplazar el SHA-256.\n")...))
			commitAll(t, w, "cl")
			git(t, w, "push", "-q", "origin", "main")
		}, "TODO"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := releaseRepo(t)
			if tc.setup != nil {
				tc.setup(t, work)
			}
			args := tc.args
			if args == nil {
				args = []string{releaseVer, "--dry-run"}
			}
			out, code := releaseGo(t, work, args...)
			if code == 0 {
				t.Fatalf("expected a refusal, got success:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if strings.Contains(out, "git push origin go/v") {
				t.Errorf("printed the publish commands despite refusing:\n%s", out)
			}
		})
	}
}

func TestReleaseGoSkipVerifyOnlyWithDryRun(t *testing.T) {
	work := releaseRepo(t)
	out, code := releaseGo(t, work, releaseVer)
	if code == 0 || !strings.Contains(out, "--dry-run") {
		t.Fatalf("EIDOS_SDK_SKIP_VERIFY without --dry-run must be refused (exit %d):\n%s", code, out)
	}
	if tags := git(t, work, "tag", "-l"); strings.TrimSpace(tags) != "" {
		t.Errorf("created tags: %q", tags)
	}
}
