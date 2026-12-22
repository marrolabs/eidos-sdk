package repotest_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	liveContractURL = "https://api.eidos.marrolabs.com/v1/openapi.json"
	liveVectorsURL  = "https://docs.eidos.marrolabs.com/webhooks/vectores-firma.json"
)

func readFile(t testing.TB, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func testdata(t testing.TB, name string) []byte {
	t.Helper()
	return readFile(t, filepath.Join("testdata", name))
}

// copyTree copies src into dst keeping file modes.
func copyTree(t testing.TB, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}

// scratchRepo makes a temporary repository layout with the real scripts and a toy pinned contract.
func scratchRepo(t testing.TB) string {
	t.Helper()
	root := repoRoot(t)
	dir := t.TempDir()
	copyTree(t, filepath.Join(root, "scripts"), filepath.Join(dir, "scripts"))
	writeFile(t, filepath.Join(dir, "openapi", "v1.json"), testdata(t, "contract.json"))
	writeFile(t, filepath.Join(dir, "openapi", "webhook-vectors.json"), testdata(t, "vectors.json"))
	return dir
}

// fakeCurlEnv returns an environment where curl is the fake one, serving the named testdata files.
func fakeCurlEnv(t testing.TB, contract, vectors string, fail bool) []string {
	t.Helper()
	bin := t.TempDir()
	abs, err := filepath.Abs(filepath.Join("testdata", "curl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(abs, filepath.Join(bin, "curl")); err != nil {
		t.Fatal(err)
	}
	data, _ := filepath.Abs("testdata")
	env := append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_CURL_DIR="+data,
		"FAKE_CURL_CONTRACT="+contract,
		"FAKE_CURL_VECTORS="+vectors,
	)
	if fail {
		env = append(env, "FAKE_CURL_FAIL=1")
	}
	return env
}

// run executes a command and returns its combined output and exit code.
func run(t testing.TB, dir string, env []string, name string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err == nil {
		return out.String(), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), ee.ExitCode()
	}
	t.Fatalf("running %s: %v", name, err)
	return "", -1
}

func readSource(t testing.TB, dir string) sourceFile {
	t.Helper()
	var s sourceFile
	if err := json.Unmarshal(readFile(t, filepath.Join(dir, "openapi", "SOURCE.json")), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSyncOpenAPIFromLive(t *testing.T) {
	dir := scratchRepo(t)
	env := fakeCurlEnv(t, "contract-changed.json", "vectors.json", false)
	before := time.Now().Add(-time.Minute)
	out, code := run(t, dir, env, filepath.Join(dir, "scripts", "sync-openapi"))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "openapi", "v1.json")), testdata(t, "contract-changed.json")) {
		t.Error("v1.json is not byte for byte the served contract")
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "openapi", "webhook-vectors.json")), testdata(t, "vectors.json")) {
		t.Error("webhook-vectors.json is not byte for byte the served vectors")
	}
	src := readSource(t, dir)
	if src.Contract.URL != liveContractURL || src.WebhookVectors.URL != liveVectorsURL {
		t.Errorf("urls = %q, %q", src.Contract.URL, src.WebhookVectors.URL)
	}
	at, err := time.Parse(time.RFC3339, src.Contract.FetchedAt)
	if err != nil || at.Before(before) {
		t.Errorf("fetched_at = %q (%v)", src.Contract.FetchedAt, err)
	}
	if src.Contract.SHA256 != sha(t, filepath.Join(dir, "openapi", "v1.json")) ||
		src.WebhookVectors.SHA256 != sha(t, filepath.Join(dir, "openapi", "webhook-vectors.json")) {
		t.Error("SOURCE.json hashes do not match the written files")
	}
}

func toyEidos(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "api", "openapi.json"), testdata(t, "contract-changed.json"))
	writeFile(t, filepath.Join(dir, "docs-site", "static", "webhooks", "vectores-firma.json"), testdata(t, "vectors.json"))
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "toy"},
	} {
		if out, code := run(t, dir, nil, "git", args...); code != 0 {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	return dir
}

func TestSyncOpenAPIFromEidos(t *testing.T) {
	eidos := toyEidos(t)
	shaOut, _ := run(t, eidos, nil, "git", "rev-parse", "HEAD")
	sum := strings.TrimSpace(shaOut)

	for _, tc := range []struct {
		name  string
		dirty bool
		want  string
	}{
		{"clean", false, "eidos@" + sum},
		{"dirty", true, "eidos@" + sum + "-dirty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.dirty {
				writeFile(t, filepath.Join(eidos, "notes.txt"), []byte("x"))
			}
			dir := scratchRepo(t)
			out, code := run(t, dir, nil, filepath.Join(dir, "scripts", "sync-openapi"), "--from", eidos)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out)
			}
			if !bytes.Equal(readFile(t, filepath.Join(dir, "openapi", "v1.json")), testdata(t, "contract-changed.json")) {
				t.Error("contract not copied")
			}
			if !bytes.Equal(readFile(t, filepath.Join(dir, "openapi", "webhook-vectors.json")), testdata(t, "vectors.json")) {
				t.Error("vectors not copied")
			}
			src := readSource(t, dir)
			if src.Contract.URL != tc.want || src.WebhookVectors.URL != tc.want {
				t.Errorf("urls = %q, %q; want %q", src.Contract.URL, src.WebhookVectors.URL, tc.want)
			}
		})
	}
}

func TestSyncOpenAPIRejectsBadPayloads(t *testing.T) {
	for _, tc := range []struct{ name, contract, vectors string }{
		{"not json", "contract-bad.json", "vectors.json"},
		{"openapi 3.0", "contract-v30.json", "vectors.json"},
		{"vectors v2", "contract-changed.json", "vectors-v2.json"},
		{"hostile webhook name", "contract-badwebhook.json", "vectors.json"},
		{"webhook name with a trailing newline", "contract-badwebhook-nl.json", "vectors.json"},
		{"hostile schema name", "contract-badschema.json", "vectors.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := scratchRepo(t)
			env := fakeCurlEnv(t, tc.contract, tc.vectors, false)
			v1 := readFile(t, filepath.Join(dir, "openapi", "v1.json"))
			vec := readFile(t, filepath.Join(dir, "openapi", "webhook-vectors.json"))
			out, code := run(t, dir, env, filepath.Join(dir, "scripts", "sync-openapi"))
			if code == 0 {
				t.Fatalf("exit 0, want failure: %s", out)
			}
			if !bytes.Equal(v1, readFile(t, filepath.Join(dir, "openapi", "v1.json"))) ||
				!bytes.Equal(vec, readFile(t, filepath.Join(dir, "openapi", "webhook-vectors.json"))) {
				t.Error("pinned files were modified")
			}
			if _, err := os.Stat(filepath.Join(dir, "openapi", "SOURCE.json")); err == nil {
				t.Error("SOURCE.json was written")
			}
		})
	}
}

func TestCheckContract(t *testing.T) {
	script := func(dir string) string { return filepath.Join(dir, "scripts", "check-contract") }

	t.Run("up to date", func(t *testing.T) {
		dir := scratchRepo(t)
		out, code := run(t, dir, fakeCurlEnv(t, "contract.json", "vectors.json", false), script(dir))
		if code != 0 || !strings.Contains(out, "al día") {
			t.Fatalf("exit %d: %s", code, out)
		}
	})
	t.Run("changed", func(t *testing.T) {
		dir := scratchRepo(t)
		out, code := run(t, dir, fakeCurlEnv(t, "contract-changed.json", "vectors.json", false), script(dir))
		if code != 1 {
			t.Fatalf("exit %d: %s", code, out)
		}
		for _, want := range []string{
			"Eidos cambió el contrato: corra scripts/sync-openapi",
			"+ ruta POST /v1/widgets",
			"+ esquema Widget",
			"+ código widget_missing",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
	})
	t.Run("no network", func(t *testing.T) {
		dir := scratchRepo(t)
		out, code := run(t, dir, fakeCurlEnv(t, "contract.json", "vectors.json", true), script(dir))
		if code != 2 {
			t.Fatalf("exit %d: %s", code, out)
		}
	})
}

func TestGenerateCheckDetectsDrift(t *testing.T) {
	dir := scratchRepo(t)
	// generate also runs oapi-codegen (tools/) and genmodels (go/) over the toy contract.
	copyTree(t, filepath.Join(repoRoot(t), "go"), filepath.Join(dir, "go"))
	copyTree(t, filepath.Join(repoRoot(t), "tools"), filepath.Join(dir, "tools"))
	writeFile(t, filepath.Join(dir, "openapi", "SOURCE.json"),
		[]byte(`{"contract": {"url": "https://example.invalid/x", "fetched_at": "2026-01-01T00:00:00Z", "sha256": "0123abcd"}}`))
	gen := filepath.Join(dir, "scripts", "generate")
	if out, code := run(t, dir, nil, gen); code != 0 {
		t.Fatalf("generate: exit %d: %s", code, out)
	}
	if out, code := run(t, dir, nil, gen, "--check"); code != 0 {
		t.Fatalf("--check after generate: exit %d: %s", code, out)
	}
	for _, rel := range []string{
		"go/internal/fakeapi/openapi.json",
		"go/webhooks/testdata/webhook-vectors.json",
		"go/internal/gen/gen.go",
		"go/models_gen.go",
		"go/errors_gen.go",
		"go/events_gen.go",
	} {
		t.Run(rel, func(t *testing.T) {
			path := filepath.Join(dir, rel)
			orig := readFile(t, path)
			writeFile(t, path, append(orig, ' '))
			out, code := run(t, dir, nil, gen, "--check")
			if code != 1 || !strings.Contains(out, rel) {
				t.Errorf("exit %d, want 1 naming %s: %s", code, rel, out)
			}
			writeFile(t, path, orig)
		})
	}
}

// TestVerifyLeaksCatchesASecret runs gitleaks through scripts/verify, which
// fetches it via the Go module proxy on a cold cache. To keep plain `go test`
// offline and fast it only runs under scripts/verify (EIDOS_SDK_REQUIRE_REPO=1).
func TestVerifyLeaksCatchesASecret(t *testing.T) {
	if os.Getenv("EIDOS_SDK_REQUIRE_REPO") != "1" {
		t.Skip("necesita gitleaks vía el proxy de módulos; corre bajo scripts/verify / needs gitleaks via the module proxy; runs under scripts/verify")
	}
	dir := scratchRepo(t)
	copyTree(t, filepath.Join(repoRoot(t), "scripts"), filepath.Join(dir, "scripts"))
	writeFile(t, filepath.Join(dir, ".gitleaks.toml"), readFile(t, filepath.Join(repoRoot(t), ".gitleaks.toml")))

	// A credential-shaped value built at run time: never written in the repository.
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	raw := make([]byte, 36)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	for i, b := range raw {
		raw[i] = alphabet[int(b)%len(alphabet)]
	}
	value := "gh" + "p_" + string(raw)
	writeFile(t, filepath.Join(dir, "leak.txt"), []byte("export GITHUB_PAT="+value+"\n"))

	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "toy"},
	} {
		if out, code := run(t, dir, nil, "git", args...); code != 0 {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	out, code := run(t, dir, nil, filepath.Join(dir, "scripts", "verify"), "--leaks")
	if code == 0 {
		t.Fatalf("exit 0, want failure: %s", out)
	}
	if strings.Contains(out, value) || strings.Contains(out, string(raw)) {
		t.Error("the secret value was printed; --redact is missing")
	}
	if !strings.Contains(out, "leak.txt") {
		t.Errorf("finding not reported:\n%s", out)
	}
}
