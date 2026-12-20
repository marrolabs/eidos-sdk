package repotest_test

import (
	"os"
	"path/filepath"
	"testing"
)

// repoRoot climbs from the working directory until it finds openapi/SOURCE.json.
// Outside the repository (the module zip only carries go/) the test is skipped,
// unless EIDOS_SDK_REQUIRE_REPO=1 turns that into a failure.
func repoRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "openapi", "SOURCE.json")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if os.Getenv("EIDOS_SDK_REQUIRE_REPO") == "1" {
		t.Fatal("repository root (openapi/SOURCE.json) not found")
	}
	t.Skip("repository root not found; skipping")
	return ""
}
