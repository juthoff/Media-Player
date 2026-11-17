// Tests for maxReportUnmatched and maxUnmatchedPathRunes (status.go) against
// contracts/openapi.yaml's ScanReport.unmatched.maxItems and
// UnmatchedFile.path.maxLength: two caps, each declared independently in two
// places and kept in sync by convention only until now.
//
// Package scanner, not scanner_test, for the same reason probe_internal_test.go
// and status_internal_test.go are: both constants are unexported, and these
// tests' whole point is to compare them directly against the contract rather than
// against a number restated by hand, which would only move the drift this test
// exists to catch one level out.
//
// Mirrors server/contract_test.go's approach to reading the contract — the
// document parsed into a generic yaml.Node tree rather than a typed struct, so
// a maxItems moved or renamed is a missing node this test reports rather than a
// struct field that silently decodes to its zero value — but that file's
// helpers are not imported: they live in package server_test, a different
// package in a different module-relative directory, and a _test.go file is not
// importable across packages regardless. The handful of them this scenario
// needs (locating the contract, walking a mapping by key, reading a scalar) are
// restated here at the scope this file actually uses.
//
// Scenarios:
//  1. contracts/openapi.yaml's components.schemas.ScanReport.properties.
//     unmatched.maxItems equals maxReportUnmatched — checks: the integer value
//     of that node against the constant, and that the node exists at all.
//  2. contracts/openapi.yaml's components.schemas.UnmatchedFile.properties.
//     path.maxLength equals maxUnmatchedPathRunes — checks: the integer value
//     of that node against the constant, and that the node exists at all.
//  3. contracts/openapi.yaml's components.schemas.Genres.maxItems equals
//     library.MaxGenres — checks: the integer value of that node against the
//     constant, and that the node exists at all. Here rather than in
//     internal/library because this file already reads the contract, and the
//     scanner is what writes the genres the cap bounds.
package scanner

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// contractPath locates the checked-in contract by walking up from the test's
// working directory until it finds testdata/openapi.yaml — server/testdata's
// symlink to contracts/openapi.yaml. The contract is opened through that link
// rather than directly because `go test` leaves files opened outside the module
// root out of its cache key, so a direct read would let an edited contract
// pass from the cache (#33); the link's path lies inside the module, and
// os.Stat follows it to the contract's own mtime and size. `go test
// ./server/...` runs each package from its own directory, so this package sees
// server/internal/scanner rather than the module root. A module checked out or
// vendored without the surrounding repository leaves the link dangling, which
// os.Stat does not find, so the caller skips rather than fails.
func contractPath(t *testing.T) string {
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
			t.Skip("skipping: testdata/openapi.yaml (the link to contracts/openapi.yaml) not found or dangling above this package — " +
				"the server module appears to be checked out without the surrounding repository")
		}
		dir = parent
	}
}

// loadContract parses the contract into a generic node tree and returns its
// root mapping. A missing or unparseable contract is a hard failure rather than
// a skip: contractPath has already established that the file exists, so at
// this point it is expected to parse.
func loadContract(t *testing.T) *yaml.Node {
	t.Helper()

	path := contractPath(t)
	body, err := os.ReadFile(path)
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

// field returns the value stored under one key of a mapping, or nil if the
// node is not a mapping or has no such key. Returning nil rather than a zero
// node keeps the caller's "is it there at all?" check readable.
func field(n *yaml.Node, key string) *yaml.Node {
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

// TestMaxReportUnmatchedMatchesContract asserts that maxReportUnmatched and the
// contract's ScanReport.unmatched.maxItems express the same cap.
//
// Flagged during review of #27: both numbers already carry a comment pointing
// at the other (status.go's on maxReportUnmatched, the contract's own `# Kept
// in step with maxReportUnmatched...` beside maxItems), but a comment is not
// enforced by anything — a future edit to either without the matching edit to
// the other would drift silently, caught by neither `make generate` (the
// generated server validates no response body against maxItems) nor any other
// test. This is the check that makes the drift a build failure instead.
func TestMaxReportUnmatchedMatchesContract(t *testing.T) {
	root := loadContract(t)

	const path = "components.schemas.ScanReport.properties.unmatched.maxItems"

	schemas := field(field(root, "components"), "schemas")
	scanReport := field(schemas, "ScanReport")
	unmatched := field(field(scanReport, "properties"), "unmatched")
	maxItems := field(unmatched, "maxItems")
	if maxItems == nil {
		t.Fatalf("contracts/openapi.yaml: %s not found — either the schema was renamed or the "+
			"cap was dropped, and this test can no longer compare it against maxReportUnmatched", path)
	}

	got, err := strconv.Atoi(maxItems.Value)
	if err != nil {
		t.Fatalf("contracts/openapi.yaml:%d: %s is %q, not an integer: %v",
			maxItems.Line, path, maxItems.Value, err)
	}

	if got != maxReportUnmatched {
		t.Errorf("contracts/openapi.yaml:%d: %s is %d, but maxReportUnmatched (status.go) is %d — "+
			"the two express the same cap on ScanReport.unmatched and must be changed together",
			maxItems.Line, path, got, maxReportUnmatched)
	}
}

// TestMaxUnmatchedPathRunesMatchesContract asserts that maxUnmatchedPathRunes
// and the contract's UnmatchedFile.path.maxLength express the same cap.
//
// Added with #495, when the contract first declared the cut it had so far
// only described in prose: the maxLength carries a `# Kept in step with
// maxUnmatchedPathRunes...` comment, and status.go's constant is what actually
// cuts the value, but nothing ties the two together — the generated server
// validates no response body against maxLength, so an edit to either alone
// would leave clients reading a bound the server does not apply. Both count
// the same unit (JSON Schema's maxLength counts code points, the constant
// counts runes), so the comparison is a plain equality.
func TestMaxUnmatchedPathRunesMatchesContract(t *testing.T) {
	// Attributes checked: the presence of UnmatchedFile.path.maxLength, and its
	// integer value against maxUnmatchedPathRunes.
	root := loadContract(t)

	const path = "components.schemas.UnmatchedFile.properties.path.maxLength"

	schemas := field(field(root, "components"), "schemas")
	unmatchedFile := field(schemas, "UnmatchedFile")
	pathProp := field(field(unmatchedFile, "properties"), "path")
	maxLength := field(pathProp, "maxLength")
	if maxLength == nil {
		t.Fatalf("contracts/openapi.yaml: %s not found — either the schema was renamed or the "+
			"cap was dropped, and this test can no longer compare it against maxUnmatchedPathRunes", path)
	}

	got, err := strconv.Atoi(maxLength.Value)
	if err != nil {
		t.Fatalf("contracts/openapi.yaml:%d: %s is %q, not an integer: %v",
			maxLength.Line, path, maxLength.Value, err)
	}

	if got != maxUnmatchedPathRunes {
		t.Errorf("contracts/openapi.yaml:%d: %s is %d, but maxUnmatchedPathRunes (status.go) is %d — "+
			"the two express the same cap on UnmatchedFile.path and must be changed together",
			maxLength.Line, path, got, maxUnmatchedPathRunes)
	}
}

// TestMaxGenresMatchesContract asserts that library.MaxGenres and the
// contract's Genres.maxItems express the same cap — scenario 3.
//
// Added with #600 for the reason the two tests above exist: the generated
// server validates no response body against maxItems, so a cap raised in the
// contract alone would promise clients a bound the server does not apply, and
// one raised in Go alone would send arrays the contract forbids.
func TestMaxGenresMatchesContract(t *testing.T) {
	// Attributes checked: the presence of Genres.maxItems, and its integer value
	// against library.MaxGenres.
	root := loadContract(t)

	const path = "components.schemas.Genres.maxItems"

	maxItems := field(field(field(field(root, "components"), "schemas"), "Genres"), "maxItems")
	if maxItems == nil {
		t.Fatalf("contracts/openapi.yaml: %s not found — either the schema was renamed or the "+
			"cap was dropped, and this test can no longer compare it against library.MaxGenres", path)
	}

	got, err := strconv.Atoi(maxItems.Value)
	if err != nil {
		t.Fatalf("contracts/openapi.yaml:%d: %s is %q, not an integer: %v",
			maxItems.Line, path, maxItems.Value, err)
	}

	if got != library.MaxGenres {
		t.Errorf("contracts/openapi.yaml:%d: %s is %d, but library.MaxGenres is %d — "+
			"the two express the same cap on a title's genres and must be changed together",
			maxItems.Line, path, got, library.MaxGenres)
	}
}
