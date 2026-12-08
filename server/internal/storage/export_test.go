// export_test.go holds the log-reading helpers and the log-message constant
// both halves of this package's tests use, and exposes them to the external
// storage_test package.
//
// The in-package tests in tighten_unix_test.go call tightenIndexFile and
// tightenDataDir directly; storage_unix_test.go reaches the same functions
// through Open from package storage_test. Both read the level of a record back
// out of a slog.TextHandler, and until this file each side carried its own copy
// of the loop that does it — a _test.go file in package storage_test cannot see
// an unexported helper, and the one that can is the in-package file the
// external one has no access to. Declared here rather than in
// tighten_unix_test.go because that file is build-tagged unix and this one is
// not, and an untagged export of a tagged declaration stops compiling the day
// the package is tested anywhere else.
//
// It also re-exports the id-list chunk size, for the scenarios that seed a
// batch one past it.
//
// The _test.go suffix keeps all of it out of every non-test build.
package storage

import (
	"bytes"
	"log/slog"
	"strings"
)

// dataDirOpenFailed is the warning tightenDataDir logs when it cannot open the
// data directory, matched by every scenario on either side of the package
// boundary that reaches the fallback behind it.
//
// It starts at "the data directory" rather than at the phrase after it, and that
// is the whole reason it is a constant instead of a literal at each site.
// tightenIndexFile warns that "the index could not be opened to check its
// permissions" in otherwise identical words, so a matcher beginning at "could
// not be opened" is satisfied by a line about a different file — and in a
// scenario whose subject is the directory, that is a matcher which can pass
// while the directory was never examined at all.
const dataDirOpenFailed = "the data directory could not be opened"

// DataDirOpenFailed exposes dataDirOpenFailed to the external storage_test
// package, so both halves of the tests match the one copy (#735).
const DataDirOpenFailed = dataDirOpenFailed

// RecordsAt exposes recordsAt to the external storage_test package.
var RecordsAt = recordsAt

// RecordCarrying exposes recordCarrying to the external storage_test package.
var RecordCarrying = recordCarrying

// AnyPresent exposes anyPresent to the external storage_test package, so
// scenario 267 in storage_unix_test.go can reach the cases Open's own scenarios
// 263 to 266 cannot stage through a data directory: a path os.Lstat fails on
// for a reason other than its absence, an empty list, and a present path
// listed after absent ones (#736).
var AnyPresent = anyPresent

// TombstoneManyChunkSize exposes tombstoneManyChunkSize to the external
// storage_test package, so a scenario about a batch one past a chunk of ids
// sizes it from the constant the chunking reads rather than restating its
// value, and keeps straddling the boundary if that value ever moves (#1477).
const TombstoneManyChunkSize = tombstoneManyChunkSize

// recordsAt returns the lines in a text-handler log written at level.
//
// The level is the whole of issue 734: the same repair is right on a fresh
// install and on a restored backup, and what differs is whether it is worth an
// operator's attention. A substring check on the message cannot tell those
// apart, so scenarios 235 to 243 read the level slog.TextHandler writes as
// level=INFO or level=WARN at the front of each record.
func recordsAt(logged *bytes.Buffer, level slog.Level) []string {
	var found []string
	for _, line := range strings.Split(logged.String(), "\n") {
		if strings.Contains(line, "level="+level.String()+" ") {
			found = append(found, line)
		}
	}
	return found
}

// recordCarrying reports whether any of records contains want.
//
// Used with a path-and-mode pair, for scenario 14's reason: the four index
// names share a prefix, so the pair is what makes a record the one about the
// path the scenario staged.
func recordCarrying(records []string, want string) bool {
	for _, record := range records {
		if strings.Contains(record, want) {
			return true
		}
	}
	return false
}
