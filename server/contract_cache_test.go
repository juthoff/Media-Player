// Tests that the contract tests in this package open contracts/openapi.yaml
// through a path inside the server module (issue #33).
//
// Why it matters: `go test` records every file a test opens in the key it
// caches the result under, but only files inside the module root. A file
// opened outside it is invisible to the cache, so after an edit to
// contracts/openapi.yaml a bare `go test ./...` reports the previous run's
// cached pass instead of re-running the contract checks. The committed
// symlink server/testdata/openapi.yaml -> ../../contracts/openapi.yaml puts
// the contract inside the module, and contractPath has to go through it.
//
// Scenarios:
//  1. contractPath lies inside the module root — checks: filepath.Rel from the
//     module root (the test's working directory, which holds go.mod) to the
//     absolute contractPath, which must not climb out with `..`
//  2. contractPath is the repository's contract — checks: os.SameFile between
//     the file at contractPath and contracts/openapi.yaml under repoRoot
//  3. testdata/openapi.yaml in the module root is a symlink — checks: the
//     os.ModeSymlink bit of os.Lstat on it, failing (not skipping) when the
//     link is missing
package server_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestContractPathIsInsideModule pins scenarios 1 to 3. go test's cache key
// ignores files opened outside the module root, so a contract read from
// outside it lets a stale cached pass survive an edit to the contract.
func TestContractPathIsInsideModule(t *testing.T) {
	t.Parallel()

	// The package directory is the module root here: go test runs each package
	// from its own directory, and this package sits next to go.mod.
	module, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	if _, err := os.Stat(filepath.Join(module, "go.mod")); err != nil {
		t.Fatalf("expected go.mod in the test's working directory %s: %v", module, err)
	}

	t.Run("contractPath lies inside the module root", func(t *testing.T) {
		// Attributes checked: the relative path from the module root to the
		// absolute contractPath.
		t.Parallel()

		path, err := filepath.Abs(contractPath(t))
		if err != nil {
			t.Fatalf("filepath.Abs: %v", err)
		}
		rel, err := filepath.Rel(module, path)
		if err != nil {
			t.Fatalf("filepath.Rel(%s, %s): %v", module, path, err)
		}
		if !filepath.IsLocal(rel) {
			t.Errorf("contractPath is %s, outside the module root %s (relative path %s); "+
				"go test leaves files opened outside the module out of its cache key, so an edit "+
				"to the contract would be answered with a stale cached pass — open it through "+
				"testdata/openapi.yaml instead", path, module, rel)
		}
	})

	t.Run("contractPath is the repository's contract", func(t *testing.T) {
		// Attributes checked: os.SameFile between contractPath and
		// contracts/openapi.yaml under the repository root.
		t.Parallel()

		want := filepath.Join(repoRoot(t), "contracts", "openapi.yaml")
		wantInfo, err := os.Stat(want)
		if err != nil {
			t.Fatalf("stat the repository's contract: %v", err)
		}
		path := contractPath(t)
		gotInfo, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat contractPath %s: %v", path, err)
		}
		if !os.SameFile(gotInfo, wantInfo) {
			t.Errorf("contractPath %s is not the same file as %s; the contract tests would be "+
				"checking a copy rather than the committed contract", path, want)
		}
	})

	t.Run("testdata/openapi.yaml is a symlink to the contract", func(t *testing.T) {
		// Attributes checked: the os.ModeSymlink bit of os.Lstat on
		// testdata/openapi.yaml in the module root.
		t.Parallel()

		link := filepath.Join(module, "testdata", "openapi.yaml")
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("lstat %s: %v — the committed symlink to ../../contracts/openapi.yaml is "+
				"missing, so the contract has no path inside the module that go test's cache "+
				"key would cover", link, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s has mode %v, want a symlink to ../../contracts/openapi.yaml; a copy "+
				"would drift from the contract it stands in for", link, info.Mode())
		}
	})
}
