// Package contracttest finds and parses contracts/openapi.yaml for the tests
// that hold the server to it: the open-route comparison in internal/api, the
// cap comparisons in internal/scanner and the contract checks at the module
// root.
//
// It is test support in the way net/http/httptest is, and in the way
// internal/fakeexec is here: an ordinary package so that tests in several
// packages can share it, imported only from _test.go files and never from code
// the server ships.
//
// # Why the contract is opened through a link
//
// `go test` records every file a test opens in the key it caches the result
// under, but only files inside the module root. A file opened outside it is
// invisible to the cache, so after an edit to contracts/openapi.yaml a bare
// `go test ./...` reports the previous run's cached pass instead of re-running
// the comparison (#33). The committed symlink server/testdata/openapi.yaml ->
// ../../contracts/openapi.yaml puts the contract inside the module: the link's
// path is one the cache key covers, and the cache stats it through to the
// contract's own mtime and size.
//
// # Why the search starts at the working directory
//
// `go test` runs each package's test binary from that package's own directory,
// and what it records are the paths that binary stats and opens while it runs,
// whichever package the code doing so was compiled from. Path starts at
// os.Getwd and walks up, so a run of internal/api's tests records
// server/testdata/openapi.yaml as an input of internal/api, and a run of
// internal/scanner's tests records it as one of internal/scanner: a contract
// edit invalidates each package's cached result on its own.
//
// Which file the walk finds depends on where it starts — a
// testdata/openapi.yaml nearer a package is found first — so the two
// properties the walk has to keep are checked from each calling package's own
// directory, by CheckPath.
package contracttest

import (
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Path locates the checked-in contract by walking up from the test's working
// directory until it finds testdata/openapi.yaml — server/testdata's symlink to
// contracts/openapi.yaml — and returns the link's absolute path. The contract
// is opened through that link rather than directly because `go test` leaves
// files opened outside the module root out of its cache key, so a direct read
// would let an edited contract pass from the cache (#33); the link's path lies
// inside the module, and os.Stat follows it to the contract's own mtime and
// size. The walk starts at the working directory because `go test` runs each
// package from its own directory, so a caller sees server/internal/api or
// server/internal/scanner rather than the module root. A module checked out or
// vendored without the surrounding repository leaves the link dangling, which
// os.Stat does not find, so the calling test skips rather than fails.
func Path(t testing.TB) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	for {
		path := filepath.Join(dir, "testdata", "openapi.yaml")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Skip("skipping: testdata/openapi.yaml (the link to contracts/openapi.yaml) " +
				"not found or dangling above this package — " +
				"the server module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}

// Load parses the contract into a generic node tree and returns its root
// mapping. A missing or unparseable contract is a hard failure rather than a
// skip: Path has already established that the file exists, so at this point it
// is expected to parse.
func Load(t testing.TB) *yaml.Node {
	t.Helper()

	return LoadFile(t, Path(t))
}

// LoadFile parses the YAML document at path into a generic node tree and
// returns its root mapping. It is Load for a caller that names the contract's
// path itself, as the module root's tests do, and every failure — a file that
// cannot be read or does not parse, anything but a single document, a root
// that is not a mapping — ends the test through t.Fatalf with path spelled as
// the caller gave it.
func LoadFile(t testing.TB, path string) *yaml.Node {
	t.Helper()

	body, err := os.ReadFile(path) //nolint:gosec // test support only: a path the calling test chose
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		t.Fatalf("%s: expected a single YAML document, got %d", path, len(doc.Content))
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		t.Fatalf("%s: expected the document root to be a mapping", path)
	}
	return root
}

// Field returns the value stored under one key of a mapping, or nil if the
// node is not a mapping or has no such key. Returning nil rather than a zero
// node keeps the caller's "is it there at all?" check readable.
func Field(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// CheckPath holds the path Path resolves from the calling test's working
// directory to the two properties the contract tests rest on, each in a
// subtest of t:
//
//  1. Path lies inside the module root — checks: filepath.Rel from the module
//     root (the nearest directory above the package holding go.mod) to the
//     absolute Path, which must not climb out with `..`
//  2. Path is the repository's contract — checks: os.SameFile between the file
//     at Path and the contracts/openapi.yaml found by walking up from the
//     module root
//
// go test's cache key ignores files opened outside the module root, so a
// contract read from outside it lets a stale cached pass survive an edit to the
// contract, and a path that names a copy holds the server to something other
// than the committed contract. Both depend on the directory the walk starts
// in, so each package that reads the contract through Path calls CheckPath
// from a test of its own. reader names what that package compares against the
// contract and completes the second property's failure message, "<reader>
// would be checking a copy rather than the committed contract".
func CheckPath(t *testing.T, reader string) {
	t.Helper()

	module := moduleRoot(t)

	t.Run("Path lies inside the module root", func(t *testing.T) {
		// Attributes checked: the relative path from the module root to the
		// absolute Path.
		t.Parallel()

		path, err := filepath.Abs(Path(t))
		if err != nil {
			t.Fatalf("filepath.Abs: %v", err)
		}
		rel, err := filepath.Rel(module, path)
		if err != nil {
			t.Fatalf("filepath.Rel(%s, %s): %v", module, path, err)
		}
		if !filepath.IsLocal(rel) {
			t.Errorf("contracttest.Path is %s, outside the module root %s (relative path %s); "+
				"go test leaves files opened outside the module out of its cache key, so an edit "+
				"to the contract would be answered with a stale cached pass — open it through "+
				"testdata/openapi.yaml instead", path, module, rel)
		}
	})

	t.Run("Path is the repository's contract", func(t *testing.T) {
		// Attributes checked: os.SameFile between Path and the repository's
		// contracts/openapi.yaml.
		t.Parallel()

		want := repositoryContract(t, module)
		wantInfo, err := os.Stat(want)
		if err != nil {
			t.Fatalf("stat the repository's contract: %v", err)
		}
		path := Path(t)
		gotInfo, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat contracttest.Path %s: %v", path, err)
		}
		if !os.SameFile(gotInfo, wantInfo) {
			t.Errorf("contracttest.Path %s is not the same file as %s; %s "+
				"would be checking a copy rather than the committed contract", path, want, reader)
		}
	})
}

// moduleRoot walks up from the test's working directory to the nearest
// directory holding go.mod: the root of the server module, whose files are the
// only ones go test's cache key covers.
func moduleRoot(t testing.TB) string {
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
// contracts/openapi.yaml, the file Path must resolve to. A module checked out
// without the surrounding repository has no contract to compare against, so
// the caller skips, as Path itself does.
func repositoryContract(t testing.TB, module string) string {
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
