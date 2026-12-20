package repotest_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type sourceEntry struct {
	URL       string `json:"url"`
	FetchedAt string `json:"fetched_at"`
	SHA256    string `json:"sha256"`
}

type sourceFile struct {
	Contract       sourceEntry `json:"contract"`
	WebhookVectors sourceEntry `json:"webhook_vectors"`
}

func sha(t testing.TB, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestSourceIntegrity(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "openapi", "SOURCE.json"))
	if err != nil {
		t.Fatal(err)
	}
	var src sourceFile
	if err := json.Unmarshal(raw, &src); err != nil {
		t.Fatalf("SOURCE.json: %v", err)
	}
	cases := []struct {
		name  string
		entry sourceEntry
		file  string
	}{
		{"contract", src.Contract, "v1.json"},
		{"webhook_vectors", src.WebhookVectors, "webhook-vectors.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sha(t, filepath.Join(root, "openapi", c.file)); got != c.entry.SHA256 {
				t.Errorf("sha256 of %s = %s, SOURCE.json says %s", c.file, got, c.entry.SHA256)
			}
			if _, err := time.Parse(time.RFC3339, c.entry.FetchedAt); err != nil {
				t.Errorf("fetched_at %q is not RFC 3339 with zone: %v", c.entry.FetchedAt, err)
			}
			if !strings.HasPrefix(c.entry.URL, "https://") && !strings.HasPrefix(c.entry.URL, "eidos@") {
				t.Errorf("url %q must start with https:// or eidos@", c.entry.URL)
			}
		})
	}
}

func TestLicenseCopies(t *testing.T) {
	root := repoRoot(t)
	a, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "go", "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("go/LICENSE differs from LICENSE")
	}
}

func TestContractSHAConstant(t *testing.T) {
	root := repoRoot(t)
	var src sourceFile
	if err := json.Unmarshal(readFile(t, filepath.Join(root, "openapi", "SOURCE.json")), &src); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^const ContractSHA256 = "([0-9a-f]+)"$`).FindSubmatch(readFile(t, filepath.Join(root, "go", "models_gen.go")))
	if m == nil {
		t.Fatal("go/models_gen.go has no ContractSHA256 constant")
	}
	if string(m[1]) != src.Contract.SHA256 {
		t.Errorf("ContractSHA256 = %s, SOURCE.json says %s", m[1], src.Contract.SHA256)
	}
}
