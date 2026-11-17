// Tests that contract_internal_test.go opens contracts/openapi.yaml through a
// path inside the server module (issue #33).
//
// Why it matters: `go test` records every file a test opens in the key it
// caches the result under, but only files inside the module root. A file
// opened outside it is invisible to the cache, so after an edit to
// contracts/openapi.yaml a bare `go test ./...` reports the previous run's
// cached pass instead of re-comparing the caps against the contract. The
// committed symlink server/testdata/openapi.yaml puts the contract inside the
// module, and contractPath has to go through it.
//
// Package scanner, not scanner_test, because contractPath is declared in
// contract_internal_test.go in this package.
//
// Scenarios:
//  1. contractPath lies inside the module root — checks: filepath.Rel from the
//     module root (the nearest directory above the package holding go.mod) to
//     the absolute contractPath, which must not climb out with `..`
//  2. contractPath is the repository's contract — checks: os.SameFile between
//     the file at contractPath and the contracts/openapi.yaml found by walking
//     up from the module root
package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

// TestContractPathIsInsideModule pins scenarios 1 and 2. go test's cache key
// ignores files opened outside the module root, so a contract read from
// outside it lets a stale cached pass survive an edit to the contract.
func TestContractPathIsInsideModule(t *testing.T) {
	t.Parallel()

	module := moduleRoot(t)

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
		// Attributes checked: os.SameFile between contractPath and the
		// repository's contracts/openapi.yaml.
		t.Parallel()

		want := repositoryContract(t, module)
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
			t.Errorf("contractPath %s is not the same file as %s; the cap comparisons would "+
				"be checking a copy rather than the committed contract", path, want)
		}
	})
}

// moduleRoot walks up from the test's working directory to the nearest
// directory holding go.mod: the root of the server module, whose files are the
// only ones go test's cache key covers.
func moduleRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod found above the test's working directory")
		}
		dir = parent
	}
}

// repositoryContract walks up from the module root to the repository's
// contracts/openapi.yaml, the file contractPath must resolve to. A module
// checked out without the surrounding repository has no contract to compare
// against, so the caller skips, as contractPath itself does.
func repositoryContract(t *testing.T, module string) string {
	t.Helper()

	dir := module
	for {
		path := filepath.Join(dir, "contracts", "openapi.yaml")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Skip("skipping: contracts/openapi.yaml not found above the module root — " +
				"the server module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}
