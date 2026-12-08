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
// helpers are not imported: they live in package server_test, and a _test.go
// file is not importable across packages. Locating the contract, parsing it and
// walking a mapping by key come from internal/contracttest instead, which
// internal/api's contract test shares.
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
//  4. the contract is read through a path inside the server module (#33) —
//     checks, through contracttest.CheckPath run from this package's
//     directory: that contracttest.Path does not climb out of the module root
//     with `..`, and that it names the same file as the repository's
//     contracts/openapi.yaml.
package scanner

import (
	"strconv"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/contracttest"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestContractPathIsInsideModule checks that this package reads the contract
// through a path inside the server module — scenario 4. go test's cache key
// ignores files opened outside the module root, so a contract read from
// outside it lets a stale cached pass survive an edit to the contract.
// contracttest.Path walks up from the working directory, which under go test
// is this package's own, so the check runs from here as well as from
// contracttest's own tests.
func TestContractPathIsInsideModule(t *testing.T) {
	t.Parallel()

	contracttest.CheckPath(t, "the cap comparisons")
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
	root := contracttest.Load(t)

	const path = "components.schemas.ScanReport.properties.unmatched.maxItems"

	schemas := contracttest.Field(contracttest.Field(root, "components"), "schemas")
	scanReport := contracttest.Field(schemas, "ScanReport")
	unmatched := contracttest.Field(contracttest.Field(scanReport, "properties"), "unmatched")
	maxItems := contracttest.Field(unmatched, "maxItems")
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
	root := contracttest.Load(t)

	const path = "components.schemas.UnmatchedFile.properties.path.maxLength"

	schemas := contracttest.Field(contracttest.Field(root, "components"), "schemas")
	unmatchedFile := contracttest.Field(schemas, "UnmatchedFile")
	pathProp := contracttest.Field(contracttest.Field(unmatchedFile, "properties"), "path")
	maxLength := contracttest.Field(pathProp, "maxLength")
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
	root := contracttest.Load(t)

	const path = "components.schemas.Genres.maxItems"

	schemas := contracttest.Field(contracttest.Field(root, "components"), "schemas")
	maxItems := contracttest.Field(contracttest.Field(schemas, "Genres"), "maxItems")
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
