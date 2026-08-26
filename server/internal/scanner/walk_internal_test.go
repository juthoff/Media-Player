// Tests for the three bounds walkRoot spends on one library root, and for the
// batched traversal that makes them enforceable: which entries cost a slot
// against maxWalkedFiles, which of their paths cost bytes against
// maxWalkedBytes, how deep the walk will hold directories open against
// maxWalkDepth, which entries cost nothing at all, and what the walk reports
// when any of the three runs out.
//
// Package scanner, not scanner_test, and for the reason status_internal_test.go
// and series_internal_test.go give about theirs. walkRoot, walkResult.truncated,
// maxWalkedFiles and maxWalkDepth are all unexported, and from outside the
// package the bounds are reachable only through a full scan. status_test.go's
// scenario 9 does drive exactly that, because the end-to-end claim — the run
// completes, the removal pass is skipped, the report says so — is worth making
// against the real thing. What a scan cannot state is which kinds of entry the
// budget counts. Its fixture is one flat directory of ordinary files, so it
// would pass unchanged against a counter that still exempted directories from
// the budget, or hidden entries, or that descended into a hidden directory
// before counting anything inside it. Each of those is an unbounded tree the cap
// exists to stop, and each of them regresses silently.
//
// Ordering, and what it costs these tests. walkRoot no longer promises one: it
// reads a directory in readDirBatchSize-sized batches through
// (*os.File).ReadDir, which — unlike the os.ReadDir filepath.WalkDir used
// internally — sorts nothing, because sorting a batch would mean buffering the
// whole directory again and that is the cost the batching exists to avoid. See
// walkRoot's own doc comment for the full reasoning. Two consequences run
// through everything below. Nothing here may name the entry a truncation landed
// on: which entry is last is the filesystem's business, not this file's. And a
// scenario that wants an exact count past a cut has to be built out of entries
// that are all the same shape, so that it does not matter which of them was cut.
// Where that is not possible — the mixed tree below is deliberately not all one
// shape — the count is stated as the two values it can take, with each arm
// carrying the reason it is reachable.
//
// One arithmetic fact makes that pair of values exhaustive rather than a guess,
// and it is worth stating once here because three scenarios lean on it. The
// walk truncates when visited exceeds maxWalkedFiles, so a tree holding exactly
// maxWalkedFiles+1 counted entries can only truncate once every one of its
// entries has been encountered — which means the tripping entry is the last one
// encountered. An ordinary subdirectory can therefore never be the tripping
// entry: its children are counted entries too, and they can only be encountered
// after it. The entry past the cut is always a leaf of the traversal — a regular
// file, or the hidden directory the walk counts but never descends into.
//
// Each budget gets one fixture, built to sit exactly at its boundary and then
// given one entry more. That pairing is what makes the scenarios falsifiable in
// both directions at once: at the boundary the walk must run to the end, and one
// entry later it must stop.
//
// TestWalkBudgetCountsEveryEntryVisited holds exactly maxWalkedFiles counted
// entries, made of every shape that has to cost a slot: the root itself,
// ordinary subdirectories, dot-named files carrying an indexed extension, one
// hidden directory, and ordinary files with an extension this server does not
// index. A counter that skipped any one of those shapes would leave the second
// walk thousands of entries short of the bound and never truncate at all, and
// one that walked into the hidden directory would blow the first walk's budget
// before it ever reached the end. It holds no indexed file whatsoever, which is
// what lets both scenarios state len(walkResult.files) exactly: the fifty inside
// the hidden directory are the only ones in the tree, so zero walked files is
// the claim that the walk turned back at its name.
//
// TestWalkBudgetBoundsPathBytes holds the shape entry count cannot see: a few
// tens of thousands of entries — a fraction of maxWalkedFiles — whose names are
// long and whose directories are nested, so that the paths alone cross
// maxWalkedBytes. A relative path is built from whatever names are on the mount,
// and a share is written to by whoever can write to it, so this is the root
// somebody builds on purpose. Nesting is the mechanism rather than decoration:
// at the 255 bytes a filesystem allows one name, a flat tree would need more
// than 260,000 files to cross the byte bound and the entry bound would stop it
// first.
//
// TestWalkBoundsDirectoryDepth holds what neither of the other two can reach: a
// chain of directories. maxWalkedFiles counts a directory once however deep it
// sits, so a chain of many small directories spends the same slot per level a
// chain of ten spends, while the walk holds one open handle and one in-flight
// batch per level on the way down. Its fixture is deliberately multi-batch at
// both ends of the stack — the root and the deepest level each hold more than
// readDirBatchSize entries — so that a frame deep in the stack has to go back
// for a second batch while sixty-three ancestors are still open. That is the
// shape #229 exists for, and the one thing a test cannot state about it is the
// memory: what is asserted instead is the behaviour the bound buys, which is
// that such a tree completes, that every entry at every level is reported
// exactly once, and that no descriptor is left open when it does.
//
// Each large tree is built once and mutated between scenarios, so they run in
// order and none of them is parallel. Fixtures at the first two bounds' scale
// are the cheapest that can state either boundary at all — both bounds are
// constants, so a smaller tree cannot reach them — and it is why nothing here is
// probed: walkRoot forks no child process, and the Scanner it needs has neither
// an index nor a prober behind it. Nothing here needs a real MP4 either, for the
// same reason: an indexed file is a name with an extension and a few bytes
// behind it, because the walk stats what it might index and opens nothing.
//
// Scenarios, four on the entry budget, three on the byte budget, four on the
// depth bound, one on the batching underneath all three, and one table over the
// ways a walk can fail:
//  1. a tree of exactly the walk's budget is walked to the end — checks:
//     walkResult.truncated, the absence of any ReasonWalkTruncated finding,
//     len(walkResult.files), len(walkResult.findings), len(walkResult.retained),
//     that no path under the hidden directory and no dot-named path reached
//     either list, and that the tree spends far less than maxWalkedBytes, so
//     that the two budgets are being tested apart
//  2. one entry past the budget stops the walk and reports it — checks:
//     walkResult.truncated, the number of ReasonWalkTruncated findings and the
//     path the one of them carries, len(walkResult.files),
//     len(walkResult.retained), and len(walkResult.findings) against the two
//     values the tree's own shape allows it
//  3. the truncation is announced once, naming the library and the entry budget
//     — checks: the number of records carrying the truncation message, their
//     Level, library, cause, limit and visited attributes, and that no record
//     anywhere in the run renders the root's own path
//  4. a truncated root reports the same set of entries on a second walk —
//     checks: the number of walked files of both walks, and the path and reason
//     of every finding of the second walk against the first, compared as sorted
//     sets
//  5. a tree just under the byte budget is walked to the end — checks:
//     walkResult.truncated, the absence of any ReasonWalkTruncated finding, and
//     len(walkResult.findings)
//  6. a tree of few entries under long names truncates on path bytes alone —
//     checks: walkResult.truncated, the number of ReasonWalkTruncated findings
//     and the path the one of them carries, len(walkResult.findings), and the
//     entries the walk visited against maxWalkedFiles
//  7. the truncation is announced once, naming the library and the byte budget —
//     checks: the same attributes as scenario 3, with cause and limit reporting
//     the other bound
//  8. a chain exactly maxWalkDepth directories deep is walked to the end —
//     checks: walkResult.truncated, len(walkResult.files) with the relPath and
//     size of the one file at the deepest level, len(walkResult.findings), the
//     reason every one of them carries, that no two of them name the same path,
//     len(walkResult.retained), and the tree's entry count and path bytes
//     against the other two bounds
//  9. a hidden directory one level past the depth limit is pruned rather than
//     tripping the bound — checks: walkResult.truncated, len(walkResult.files),
//     and that no reported path lies under the hidden directory
//  10. one directory past the depth limit truncates and names the depth bound —
//     checks: walkResult.truncated, len(walkResult.findings) and the reason and
//     path of the one of them, len(walkResult.files), len(walkResult.retained),
//     and the announcement's Level, library, cause, limit and visited
//  11. a walk that stops at the depth bound leaves no directory open — checks:
//     the number of descriptors this process holds open before and after both a
//     completing and a truncating walk of a deep tree
//  12. a directory's listing is read to its end across every batch boundary —
//     checks: len(walkResult.findings) and the number of distinct paths among
//     them for directories of readDirBatchSize-1, readDirBatchSize and
//     readDirBatchSize+1 entries, the reason each carries, the two non-ASCII
//     paths byte for byte, that an empty directory earns no finding,
//     walkResult.truncated, and every field of the result for an empty root
//  13. a walk that cannot finish returns nothing rather than part of a root —
//     checks, for each of five ways to fail: the error against errRootUnreadable
//     or context.Canceled, every field of the returned walkResult against the
//     zero value, the number of log records and the message they carry, and that
//     none of them renders the path that failed
//
// Scenarios 3, 7 and 10 are a set, and none is worth much alone: a truncation
// that always blamed the entry count would pass 3 and fail the other two, and it
// would send an operator counting files under a root whose file count was never
// the problem.
//
// Out of scope:
//   - Determinism on the byte and depth bounds. Scenario 4 makes that claim on
//     the entry budget, and all three bounds stop the walk through one shared
//     closure, so a second copy of it would restate the mechanism rather than
//     test it.
//   - A root that trips two budgets at once. There is one truncated flag, one
//     reason and one finding whichever bound fires, and scenarios 2, 6 and 10
//     assert that shape independently; which of them got there first is the
//     log's business, and that is scenarios 3, 7 and 10.
//   - What a scan then does with a truncated walk — the removal pass it skips,
//     the rows that survive, the report it commits. status_test.go's scenario 9
//     drives all of it end to end, and its flat fixture of one shape is also
//     where the exact count of what a walk keeps past a cut is stated.
//   - That dot-named entries are skipped rather than reported, and that a
//     hidden directory is not descended into. Those are #50's claims and
//     status_test.go's scenario 8 covers them; what is asserted here is only
//     that being skipped is not the same as being free.
//   - A symbolic link, a device node or a named pipe under the root, and the
//     order the walk's classification asks its questions in.
//     substitution_unix_test.go owns those: they need syscall.Mkfifo and a full
//     scan. A symbolic link standing where the root itself should be is a
//     different claim and is scenario 14, in walk_unix_internal_test.go.
//   - The memory the depth bound saves. It is not observable from a Go test
//     without instrumenting the allocator; scenario 8 asserts the behaviour it
//     buys instead.
//   - entry.Info failing for a file the walk would index, which is the only way
//     walkResult.retained is ever written. Reproducing it means deleting a file
//     between the ReadDir that listed it and the Info that stats it — a race,
//     not a scenario. rescan_test.go covers the reason it produces end to end.
//   - relativeTo reporting a path outside the root, which walkRoot's own comment
//     records as unreachable: every path it builds is joined onto the root it
//     opened.
//   - (*os.File).ReadDir failing on a handle that opened cleanly. It is not
//     reproducible portably, and it returns through the same branch, with the
//     same message and the same zero result, as scenario 13's unopenable
//     subdirectory.
package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// The fixture's shape. Every count here is spent against maxWalkedFiles, and
// budgetRootJunk is what is left once the others have taken their share — so
// the tree holds exactly the budget however the bound is later retuned, and the
// scenarios keep stating a boundary rather than an arbitrary size.
//
// The subdirectory and dot-file counts are deliberately a small fraction of the
// whole: they only have to be large enough that a counter exempting either
// shape would miss the bound by thousands of entries, and every one of them
// past that is fixture-building time spent for nothing.
const (
	// budgetSubdirs is how many ordinary subdirectories lie under the root.
	budgetSubdirs = 2_000
	// budgetJunkPerDir is how many unindexed files each of them holds.
	budgetJunkPerDir = 97
	// budgetDotFiles is how many dot-named files lie at the root. They carry an
	// indexed extension, the way a "._" resource fork carries its real
	// sibling's, so a walk that stopped skipping them would index them rather
	// than merely count them.
	budgetDotFiles = 2_000
	// budgetHiddenFiles is how many files the one hidden directory holds. They
	// carry an indexed extension too, and they are the only files in this whole
	// tree that do — which is what makes "the walk found no files at all" the
	// assertion that it never descended into the directory holding them.
	budgetHiddenFiles = 50
	// budgetRootJunk is the remainder of the budget, spent on unindexed files
	// at the root. The two subtracted at the end are the entries that are one of
	// a kind: the root itself and the hidden directory.
	budgetRootJunk = maxWalkedFiles - budgetSubdirs*budgetJunkPerDir -
		budgetSubdirs - budgetDotFiles - 2
	// budgetFindings is how many entries of the tree become findings: every
	// unindexed file and nothing else. Directories, dot-named files and the
	// contents of the hidden directory all reach neither list, which is what
	// makes this number the assertion that they were still counted.
	budgetFindings = budgetSubdirs*budgetJunkPerDir + budgetRootJunk
)

// budgetOverflowName is the single entry added to push the tree one past the
// budget.
//
// Its name carries no ordering role and cannot: the walk visits a directory's
// entries in whatever order the filesystem returns them, so this file is no
// likelier than any of the two hundred thousand others to be the one that
// overflows the budget. What the scenarios state instead is what holds whichever
// entry it turns out to be — see the arithmetic in the file header, and the two
// arms of scenario 2's own count.
const budgetOverflowName = "one-more.txt"

// buildBudgetTree writes a tree holding exactly maxWalkedFiles counted entries,
// and returns how many path bytes walking it will spend.
//
// Nothing in it carries an extension this server indexes except the files
// inside the hidden directory, which the walk must never reach. That is
// deliberate and it is what keeps both scenarios' counts exact: with no indexed
// file the walk can reach, len(walkResult.files) is zero whatever order the
// entries come back in, and a walk that descended into the hidden directory
// would put fifty files there instead.
//
// The byte total is accumulated the way walkRoot accumulates it — one charge
// per relative path it computes, which is every entry that is not a directory
// and not below the hidden one — so that a scenario can state this tree is a
// boundary on the entry budget alone and nowhere near the byte budget.
func buildBudgetTree(t *testing.T, root string) int {
	t.Helper()

	pathBytes := 0
	// charge records what walking the entry at relPath will spend against
	// maxWalkedBytes. Directories are not charged: walkRoot computes a relative
	// path only once an entry has turned out not to be one.
	charge := func(relPath string) string {
		pathBytes += len(relPath)
		return filepath.Join(root, relPath)
	}

	if budgetRootJunk < 0 {
		t.Fatalf("the fixture's fixed parts spend %d entries against a budget of %d — "+
			"maxWalkedFiles has been retuned below what this tree can express, and the counts "+
			"above have to come down with it", maxWalkedFiles-budgetRootJunk, maxWalkedFiles)
	}

	// Hidden, and holding files this server would index. Every one of them is an
	// entry the walk must never reach: the directory costs one slot and its
	// contents cost nothing, which is the difference between a cap that bounds a
	// ".Trashes" full of media and one that walks into it. Nothing inside it is
	// charged either, for the same reason — the walk turns back before it
	// computes a relative path for any of them.
	hidden := filepath.Join(root, ".Trashes")
	if err := os.Mkdir(hidden, 0o755); err != nil {
		t.Fatalf("creating the hidden directory: %v", err)
	}
	for i := range budgetHiddenFiles {
		writeBudgetEntry(t, filepath.Join(hidden, fmt.Sprintf("%03d.mp4", i)))
	}

	for i := range budgetDotFiles {
		writeBudgetEntry(t, charge(fmt.Sprintf("._%05d.mp4", i)))
	}

	for i := range budgetSubdirs {
		folder := fmt.Sprintf("d-%05d", i)
		if err := os.Mkdir(filepath.Join(root, folder), 0o755); err != nil {
			t.Fatalf("creating subdirectory %d of %d: %v", i, budgetSubdirs, err)
		}
		for j := range budgetJunkPerDir {
			writeBudgetEntry(t, charge(fmt.Sprintf("%s/%05d.txt", folder, j)))
		}
	}

	for i := range budgetRootJunk {
		writeBudgetEntry(t, charge(fmt.Sprintf("q-%05d.txt", i)))
	}

	return pathBytes
}

// writeBudgetEntry writes one empty file. Empty because nothing here is opened:
// the walk reads a directory and stats what it might index, and the size of a
// file it will not index never enters into it.
func writeBudgetEntry(t *testing.T, path string) {
	t.Helper()

	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("writing fixture entry %q: %v", filepath.Base(path), err)
	}
}

// walkFixture builds a Scanner over a root, with the log it wrote available to
// read back.
//
// The Scanner is a struct literal rather than the product of New, because
// walkRoot reads exactly two of its fields: the extension set and the logger.
// New would additionally demand an index and a prober that no scenario here
// would ever reach.
//
// The buffer needs no lock, unlike the recorder scanner_test.go shares: a scan
// logs from its own goroutine, but walkRoot is called directly here and writes
// on the test's own.
func walkFixture(t *testing.T, root string) (*Scanner, library.Library, *bytes.Buffer) {
	t.Helper()

	var written bytes.Buffer
	s := &Scanner{
		extensions: map[string]struct{}{".mp4": {}, ".m4v": {}},
		logger:     slog.New(slog.NewJSONHandler(&written, nil)),
	}
	lib := library.Library{
		ID:   "library-budget",
		Name: "Filme",
		Type: library.TypeMovie,
		Path: root,
	}
	return s, lib, &written
}

// walk runs one walk over the fixture and fails the test if it could not be
// completed. A truncated walk is not an error — it is the subject.
func walk(t *testing.T, s *Scanner, lib library.Library) walkResult {
	t.Helper()

	result, err := s.walkRoot(t.Context(), lib)
	if err != nil {
		t.Fatalf("walking the fixture root: %v", err)
	}
	return result
}

// truncationFindings returns every finding that names the walk's own bound.
func truncationFindings(result walkResult) []finding {
	var truncations []finding
	for _, item := range result.findings {
		if item.reason == ReasonWalkTruncated {
			truncations = append(truncations, item)
		}
	}
	return truncations
}

// distinctPaths counts how many different paths a set of findings names.
//
// It is the assertion behind every batched read: an entry dropped at a batch
// boundary makes this smaller than the fixture, and one handed back twice —
// a frame that re-read a batch it had already drained — makes it smaller than
// len(findings), while the length alone would still look right.
func distinctPaths(findings []finding) int {
	seen := make(map[string]struct{}, len(findings))
	for _, item := range findings {
		seen[item.path] = struct{}{}
	}
	return len(seen)
}

// sortedFindings returns a copy ordered by path and then reason, which is how
// two walks of one tree are compared.
//
// Sorted rather than compared where they lie, and that is the whole point:
// walkRoot promises that the set of entries it keeps before a cut is the same
// across two walks of an unchanged tree, not that it visits them in the same
// sequence. Comparing them in arrival order would assert something the function
// disclaims — and would be testing the filesystem rather than this package.
func sortedFindings(findings []finding) []finding {
	sorted := slices.Clone(findings)
	slices.SortFunc(sorted, func(a, b finding) int {
		if a.path != b.path {
			return strings.Compare(a.path, b.path)
		}
		return strings.Compare(a.reason, b.reason)
	})
	return sorted
}

// budgetLogRecord is one record a walking Scanner wrote. Raw is kept alongside
// the fields because "the record names no mount point" is a claim about the
// whole line rather than about any attribute of it.
type budgetLogRecord struct {
	// Level is slog's own name for the severity.
	Level string `json:"level"`
	// Message is what the record says.
	Message string `json:"msg"`
	// Library is the configured root name the walk attached to it.
	Library string `json:"library"`
	// Cause is which of the three bounds ran out: "entries", "bytes" or "depth".
	Cause string `json:"cause"`
	// Limit is the bound the walk said it had reached, in whichever unit Cause
	// names.
	Limit int `json:"limit"`
	// Visited is how many entries the walk had counted when it stopped, which is
	// always one more than the entry budget allows and is otherwise the only
	// number telling an operator whether a root that ran out of path bytes or
	// depth was large as well as deep.
	Visited int `json:"visited"`
	// Raw is the line the fields above were decoded from.
	Raw string `json:"-"`
}

// announcement returns the one record naming the walk's own truncation, and
// fails the test unless there is exactly one.
//
// The count is the assertion rather than a precondition for it: this line is
// the only signal an operator gets while a run is going, and one per entry past
// the bound would be hundreds of thousands of them.
func announcement(t *testing.T, written *bytes.Buffer, root string) budgetLogRecord {
	t.Helper()

	const message = "a library root holds more than the walk will process in one scan"

	var announcements []budgetLogRecord
	for _, record := range budgetLog(t, written) {
		// Checked across every record rather than only the announcement: the
		// contract's rule is that nothing this server emits about a root carries
		// its mount point, and a root is a mount point.
		if strings.Contains(record.Raw, root) {
			t.Errorf("the log record %q renders the library root's own path — the configured name "+
				"is what identifies a root", record.Raw)
		}
		if record.Message == message {
			announcements = append(announcements, record)
		}
	}

	if len(announcements) != 1 {
		t.Fatalf("the walk logged the truncation %d times, want once — this line is the only "+
			"signal an operator gets while the run is going, and one per entry past the bound "+
			"would be hundreds of thousands of them", len(announcements))
	}
	if announcements[0].Level != "WARN" {
		t.Errorf("the truncation was logged at %q, want WARN — a library that does not fit is not "+
			"ordinary progress", announcements[0].Level)
	}
	return announcements[0]
}

// budgetLog decodes what a walk wrote, in the order it wrote it.
func budgetLog(t *testing.T, written *bytes.Buffer) []budgetLogRecord {
	t.Helper()

	var records []budgetLogRecord
	for _, line := range strings.Split(written.String(), "\n") {
		if line == "" {
			continue
		}
		var record budgetLogRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding the log line %q: %v", line, err)
		}
		record.Raw = line
		records = append(records, record)
	}
	return records
}

// checkNothingWalked fails the test unless the result is the zero walkResult.
//
// Compared field by field rather than against walkResult{} as a whole because
// the struct's fields are unexported and this package deliberately carries no
// assertion library; four fields read more plainly here than the reflection
// would. The claim is the one walkRoot's doc makes about every path that
// returns an error: what it had accumulated before the failure is discarded, so
// that a partial account of a root can never be mistaken for a complete one.
func checkNothingWalked(t *testing.T, result walkResult, why string) {
	t.Helper()

	if len(result.files) != 0 {
		t.Errorf("the failed walk returned %d files, want none — %s", len(result.files), why)
	}
	if len(result.findings) != 0 {
		t.Errorf("the failed walk returned %d findings, want none — %s", len(result.findings), why)
	}
	if len(result.retained) != 0 {
		t.Errorf("the failed walk retained %v, want nothing — %s", result.retained, why)
	}
	if result.truncated {
		t.Errorf("the failed walk returned truncated = true, want false — %s", why)
	}
}

// TestWalkBudgetCountsEveryEntryVisited covers what maxWalkedFiles bounds. See
// the file header for the scenario list.
//
// Not parallel, and neither are the scenarios: they share one two-hundred
// thousand entry tree, and the fixture is mutated between the first and the
// second. The package already carries one fixture of this size in
// status_test.go, and running two of them at once would double the peak inode
// count for nothing.
func TestWalkBudgetCountsEveryEntryVisited(t *testing.T) {
	root := t.TempDir()
	treeBytes := buildBudgetTree(t, root)

	t.Run("a tree of exactly the walk's budget is walked to the end", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.files),
		// len(walkResult.findings), len(walkResult.retained), and the absence of
		// any hidden or dot-named path from either list.
		s, lib, _ := walkFixture(t, root)

		// Stated rather than assumed, because it is what makes every scenario in
		// this test a claim about the entry budget alone: this tree's names are
		// short, so it sits at the boundary of one bound while spending a small
		// fraction of the other. A walk that stopped here on path bytes instead
		// would satisfy several of the assertions below for the wrong reason.
		if treeBytes >= maxWalkedBytes {
			t.Fatalf("the fixture spends %d path bytes against a budget of %d — this tree is "+
				"supposed to be a boundary on the entry count and nowhere near the byte count, "+
				"so the two budgets are no longer being tested apart", treeBytes, maxWalkedBytes)
		}

		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree of exactly %d entries — the bound is "+
				"how many the walk will visit, so the last one it can afford must still be walked",
				maxWalkedFiles)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}

		// The hidden directory holds fifty files this server indexes, and they
		// are the only entries in this tree that carry an extension it indexes
		// at all. If the walk had descended into it they would be here, and the
		// budget would have been blown fifty entries before the end of the tree.
		if len(result.files) != 0 {
			t.Fatalf("the walk found %d files to index, want none — every entry in this tree is a "+
				"directory, a dot-named file or an extension this server does not play, and the "+
				"fifty inside %q are behind a name the walk must not descend into",
				len(result.files), ".Trashes")
		}

		// The count that carries the scenario: every unindexed file becomes a
		// finding, and nothing else does. It is unchanged whether or not the
		// directories, the dot-named files and the hidden directory's contents
		// were counted against the budget — which is exactly why the tree is
		// built to the budget and the next scenario adds one more. Exact rather
		// than approximate however the filesystem orders the entries, because a
		// walk that does not truncate has processed all of them.
		if len(result.findings) != budgetFindings {
			t.Errorf("the walk recorded %d findings, want %d — one per unindexed file, and none for "+
				"a directory, a dot-named file or anything inside the hidden directory",
				len(result.findings), budgetFindings)
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing — every entry in this tree could be read",
				result.retained)
		}

		for _, item := range result.findings {
			if strings.HasPrefix(item.path, ".Trashes/") || strings.HasPrefix(filepath.Base(item.path), ".") {
				t.Fatalf("the finding %q reports a hidden entry — these are skipped without a "+
					"report, which is the flood #50 exists to stop", item.path)
			}
		}
	})

	// One entry more, and the tree is over the bound. Added between the
	// scenarios rather than built as a second tree: the pair is the assertion,
	// and two trees a few entries apart in size would cost twice the fixture
	// for a weaker claim.
	writeBudgetEntry(t, filepath.Join(root, budgetOverflowName))

	t.Run("one entry past the budget stops the walk and reports it", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings and the path of the one of them,
		// len(walkResult.files), len(walkResult.retained), and
		// len(walkResult.findings) against the two values this tree allows it.
		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		// The falsifier for the whole file. This tree is one entry past
		// maxWalkedFiles only if the two thousand directories, the two thousand
		// dot-named files, the hidden directory and the root itself all cost a
		// slot. A counter that exempted any one of those shapes would still be
		// thousands of entries short of the bound here and would walk to the end.
		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a tree of %d entries against a bound of %d "+
				"— the budget has to count every entry the walk visits, or an unbounded tree of "+
				"subdirectories or dot-named files never trips it at all",
				maxWalkedFiles+1, maxWalkedFiles)
		}

		truncations := truncationFindings(result)
		if len(truncations) != 1 {
			t.Fatalf("the walk recorded %d truncation findings, want exactly 1 — two of them carry "+
				"the same empty path and would collide inside ReplaceForLibrary's transaction, "+
				"taking the whole root's report down with them", len(truncations))
		}
		if truncations[0].path != "" {
			t.Errorf("the truncation finding's path = %q, want empty — no single file is "+
				"responsible for a root that was simply too large", truncations[0].path)
		}

		// Exact, and it stays exact under any visiting order: the only files in
		// this tree carrying an extension the server indexes are the fifty
		// behind the hidden directory's name, and the cut cannot put any of them
		// within reach.
		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — nothing in this tree has an "+
				"extension this server indexes except what is inside %q", len(result.files), ".Trashes")
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing — every entry it reached could be read",
				result.retained)
		}

		// Exactly one entry of this tree is past the cut — see the arithmetic in
		// the file header — but which one it is belongs to the filesystem, and
		// two of the shapes here are invisible to the report. So the count lands
		// on one of two values, and both of them say the same thing: everything
		// the walk could afford was reported, and the truncation notice cost the
		// one entry above.
		switch len(result.findings) {
		case budgetFindings + 1:
			// The entry past the cut was one of the unindexed files, so it is
			// missing from the findings and the truncation notice stands in its
			// place.
		case budgetFindings + 2:
			// The entry past the cut was one of the dot-named files or the
			// hidden directory. Neither would have been reported anyway, so
			// every unindexed file is here and the notice is on top.
		default:
			t.Errorf("the walk recorded %d findings, want %d or %d — the tree's own %d unindexed "+
				"files less the one past the cut if it was one of them, plus the entry that names "+
				"the truncation. A count outside that pair means the walk stopped somewhere other "+
				"than on the entry that overflowed the budget",
				len(result.findings), budgetFindings+1, budgetFindings+2, budgetFindings+1)
		}

		for _, item := range result.findings {
			if strings.HasPrefix(item.path, ".Trashes/") ||
				(item.path != "" && strings.HasPrefix(filepath.Base(item.path), ".")) {
				t.Fatalf("the finding %q reports a hidden entry — these are skipped without a "+
					"report, whether or not the walk ran out of budget", item.path)
			}
		}
	})

	t.Run("the truncation is announced once, naming the library and the entry budget", func(t *testing.T) {
		// Attributes checked: the number of records carrying the truncation
		// message, their Level, their library, cause, limit and visited
		// attributes, and that no record renders the root's own path.
		s, lib, written := walkFixture(t, root)
		walk(t, s, lib)

		record := announcement(t, written, lib.Path)
		if record.Library != lib.Name {
			t.Errorf("the truncation names the library %q, want %q", record.Library, lib.Name)
		}

		// The three budgets are independent and an operator's response to them
		// differs — a library that has genuinely outgrown the entry count is a
		// library to split, while one that ran out of path bytes is a naming
		// problem somewhere below the root. A truncation that always blamed the
		// entry count would send them looking in the wrong place, and nothing
		// but this field distinguishes them.
		if record.Cause != "entries" {
			t.Errorf("the truncation reports cause %q, want %q — this tree holds exactly one entry "+
				"more than the entry budget and a few megabytes of path bytes against a bound of "+
				"%d, so the entry count is what ran out", record.Cause, "entries", maxWalkedBytes)
		}
		if record.Limit != maxWalkedFiles {
			t.Errorf("the truncation reports a limit of %d, want %d — the number an operator would "+
				"have to get under, in the unit the cause names", record.Limit, maxWalkedFiles)
		}
		// The one number that says where the walk stopped rather than that it
		// stopped: the entry that trips the bound is the first one past it, so a
		// walk that kept going and cut later would report more than this.
		if record.Visited != maxWalkedFiles+1 {
			t.Errorf("the truncation reports %d entries visited, want %d — the walk stops on the "+
				"entry that takes it past the bound, not on some entry after it",
				record.Visited, maxWalkedFiles+1)
		}
	})

	t.Run("a truncated root reports the same set of entries on a second walk", func(t *testing.T) {
		// Attributes checked: len(walkResult.files) for both walks, and the path
		// and reason of every finding of the second walk against the first,
		// compared as sorted sets.
		s, lib, _ := walkFixture(t, root)

		first := walk(t, s, lib)
		second := walk(t, s, lib)

		if len(first.files) != 0 || len(second.files) != 0 {
			t.Fatalf("the two walks found %d and %d files, want none from either — this tree holds "+
				"no reachable indexed file", len(first.files), len(second.files))
		}

		if len(first.findings) != len(second.findings) {
			t.Fatalf("the two walks recorded %d and %d findings over one unchanged tree — a rescan "+
				"that nothing prompted must not change what the household is told is missing",
				len(first.findings), len(second.findings))
		}

		// Sorted before comparing, and compared element by element rather than
		// with a whole-slice diff: these hold nearly two hundred thousand
		// entries, and a report of a one-entry drift nobody can read is worse
		// than the number of the entry that drifted.
		firstSorted, secondSorted := sortedFindings(first.findings), sortedFindings(second.findings)
		for i := range firstSorted {
			if firstSorted[i] != secondSorted[i] {
				t.Fatalf("finding %d of the sorted report is {%q, %q} on the first walk and "+
					"{%q, %q} on the second — a pathological root has to keep the same entries on "+
					"the near side of its cut every time, or a rescan silently swaps one part of "+
					"the library for another",
					i, firstSorted[i].path, firstSorted[i].reason,
					secondSorted[i].path, secondSorted[i].reason)
			}
		}
	})
}

// The shape of the path-byte fixture: a few directories with long names, nested,
// holding files with long names.
//
// Nesting is not decoration here, it is the whole mechanism. A relative path is
// charged in full for every file, so a name repeated down a chain of
// directories is charged once per directory in the chain for each file at the
// bottom — which is how a tree of well under maxWalkedFiles entries can hold
// more path bytes than this server can spare. Flat names cannot do it: at the
// 255 bytes a filesystem allows one component, crossing 64 MiB would take
// something over 260,000 files, and the entry budget would stop the walk long
// before the byte budget noticed.
//
// The lengths are chosen against PATH_MAX rather than against NAME_MAX. Every
// file is created by its absolute path, so the root's own temporary directory
// counts towards the 1,024 bytes macOS allows; 200-byte components at depth 3
// leave room for it while keeping the fixture to the fewest files that will
// cross the bound.
const (
	// budgetDeepNameLen is how long each nested directory name and each file
	// name below is.
	budgetDeepNameLen = 200
	// budgetDeepDepth is how many nested directories the fixture builds.
	budgetDeepDepth = 3
	// budgetDeepPathMax is the longest absolute path the fixture will risk
	// writing, comfortably inside the 1,024 bytes of the strictest platform the
	// server is built for.
	budgetDeepPathMax = 1_000
)

// deepName pads prefix out to budgetDeepNameLen bytes.
//
// Every name this produces is therefore exactly the same length, which is what
// the byte-budget scenarios are built on rather than any ordering: one file of
// this fixture costs the same against maxWalkedBytes as any other, so the walk
// stops on the nth path it computes whichever file that turns out to be, and
// the counts hold without anything having to know which one it was.
func deepName(t *testing.T, prefix string) string {
	t.Helper()

	if len(prefix) > budgetDeepNameLen {
		t.Fatalf("the fixture name %q is already %d bytes, past the %d it is padded to",
			prefix, len(prefix), budgetDeepNameLen)
	}
	return prefix + strings.Repeat("x", budgetDeepNameLen-len(prefix))
}

// buildDeepTree creates the nested directories the path-byte fixture hangs
// from, and returns the relative path prefix every file below them carries.
func buildDeepTree(t *testing.T, root string) string {
	t.Helper()

	segments := make([]string, 0, budgetDeepDepth)
	for i := range budgetDeepDepth {
		segments = append(segments, deepName(t, fmt.Sprintf("d%d-", i)))
	}
	prefix := strings.Join(segments, "/")

	deepest := filepath.Join(root, filepath.FromSlash(prefix))
	if longest := len(deepest) + 1 + budgetDeepNameLen; longest > budgetDeepPathMax {
		t.Fatalf("the fixture's longest absolute path would be %d bytes, past the %d it holds "+
			"itself to — shorten budgetDeepNameLen or budgetDeepDepth rather than letting the "+
			"platform refuse the write", longest, budgetDeepPathMax)
	}
	if err := os.MkdirAll(deepest, 0o755); err != nil {
		t.Fatalf("creating the nested fixture directories: %v", err)
	}
	return prefix
}

// deepFilePath is where the nth file of the path-byte fixture lies, relative to
// the root. Zero-padded ahead of its padding so that every one of them is the
// same length, which is what deepName's own comment records.
func deepFilePath(t *testing.T, prefix string, n int) string {
	t.Helper()

	return prefix + "/" + deepName(t, fmt.Sprintf("%08d-", n)) + ".txt"
}

// TestWalkBudgetBoundsPathBytes covers maxWalkedBytes: the second, independent
// bound on what one root's walk will accumulate. See the file header for the
// scenario list.
//
// Not parallel, for the reason TestWalkBudgetCountsEveryEntryVisited is not: it
// builds a fixture of tens of thousands of entries and the package already
// carries two larger ones.
func TestWalkBudgetBoundsPathBytes(t *testing.T) {
	root := t.TempDir()
	prefix := buildDeepTree(t, root)

	// What one file of this fixture costs against the byte budget, taken from a
	// path the fixture will really write rather than from arithmetic that could
	// drift from it. Every file costs exactly this, which is what makes the
	// counts below independent of the order the walk meets them in.
	perFile := len(deepFilePath(t, prefix, 0))
	// The file that trips the bound is the one whose charge takes the total
	// past it, so this many files is the smallest number that truncates and one
	// fewer is the largest that does not.
	overflowAt := maxWalkedBytes/perFile + 1

	// The claim that makes this test about the byte budget at all. The bounds
	// are constants chosen independently, against different costs, and a
	// retuning that let the entry count trip first would leave every assertion
	// below passing for the wrong reason — the walk would stop, the finding
	// would be recorded, and only the cause in the log would betray it.
	if entries := overflowAt + budgetDeepDepth + 1; entries >= maxWalkedFiles {
		t.Fatalf("crossing the %d-byte budget at %d bytes a path takes %d entries, which is past "+
			"the %d-entry budget — the entry count would stop this walk first and the byte bound "+
			"would never be reached", maxWalkedBytes, perFile, entries, maxWalkedFiles)
	}

	for i := range overflowAt - 1 {
		writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(deepFilePath(t, prefix, i))))
	}

	t.Run("a tree just under the byte budget is walked to the end", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, and len(walkResult.findings).
		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree spending %d path bytes against a "+
				"budget of %d — the bound is what the walk will accumulate, so the last path it "+
				"can afford must still be walked", (overflowAt-1)*perFile, maxWalkedBytes)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}
		if len(result.findings) != overflowAt-1 {
			t.Errorf("the walk recorded %d findings, want %d — one per file, none for the nested "+
				"directories, and no truncation",
				len(result.findings), overflowAt-1)
		}
	})

	// One file more, and the tree is over the byte bound while still nowhere
	// near the entry bound. Added between the scenarios rather than built as a
	// second tree, for the reason the entry fixture is: the pair is the
	// assertion.
	writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(deepFilePath(t, prefix, overflowAt-1))))

	t.Run("a tree of few entries under long names truncates on path bytes alone", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings and the path of the one of them,
		// len(walkResult.findings), and the entries this walk visited against
		// maxWalkedFiles.
		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		// The claim the whole fixture exists for. Entry count cannot see this
		// root: it holds a fraction of maxWalkedFiles entries, and a walk bounded
		// on count alone would take every one of them and the tens of megabytes
		// of path bytes they carry, which is the shape a share nobody in the
		// household named could be built into deliberately.
		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a tree of %d entries carrying %d path "+
				"bytes against a %d-byte budget — a bound on how many entries a walk visits says "+
				"nothing about how long their names are, and a deep enough tree of long names "+
				"exhausts the memory this server has without ever tripping it",
				overflowAt+budgetDeepDepth+1, overflowAt*perFile, maxWalkedBytes)
		}

		truncations := truncationFindings(result)
		if len(truncations) != 1 {
			t.Fatalf("the walk recorded %d truncation findings, want exactly 1 — any bound has "+
				"to leave the same single pathless entry, or two of them collide inside "+
				"ReplaceForLibrary's transaction and take the root's whole report down",
				len(truncations))
		}
		if truncations[0].path != "" {
			t.Errorf("the truncation finding's path = %q, want empty — no single file is "+
				"responsible for a root that was simply too large", truncations[0].path)
		}

		// Everything before the file that overflowed is reported as it would
		// have been, and that file is not: the truncation entry stands in its
		// place, which is the same shape the entry budget leaves. Exact whichever
		// file it was, because every file of this fixture costs the same.
		if len(result.findings) != overflowAt {
			t.Errorf("the walk recorded %d findings, want %d — the %d files it could afford, plus "+
				"the one that names the truncation",
				len(result.findings), overflowAt, overflowAt-1)
		}

		// Stated as its own assertion because it is what separates this scenario
		// from the entry-budget one: had the walk stopped on count, it would
		// have taken maxWalkedFiles entries to do it.
		if visited := len(result.findings) + budgetDeepDepth; visited >= maxWalkedFiles {
			t.Errorf("the walk visited at least %d entries, which is not fewer than the %d-entry "+
				"budget — this root is supposed to be stopped by its path bytes while its entry "+
				"count is never in question", visited, maxWalkedFiles)
		}
	})

	t.Run("the truncation is announced once, naming the library and the byte budget", func(t *testing.T) {
		// Attributes checked: the number of records carrying the truncation
		// message, their Level, their library, cause and limit attributes, and
		// that no record renders the root's own path.
		s, lib, written := walkFixture(t, root)
		walk(t, s, lib)

		record := announcement(t, written, lib.Path)
		if record.Library != lib.Name {
			t.Errorf("the truncation names the library %q, want %q", record.Library, lib.Name)
		}

		// One of the set the entry-budget and depth scenarios complete. A
		// truncation that reported one cause whatever stopped it would leave an
		// operator counting files under a root whose file count was never the
		// problem.
		if record.Cause != "bytes" {
			t.Errorf("the truncation reports cause %q, want %q — this root holds a fraction of the "+
				"%d entries the count budget allows, and was stopped by the length of its paths",
				record.Cause, "bytes", maxWalkedFiles)
		}
		if record.Limit != maxWalkedBytes {
			t.Errorf("the truncation reports a limit of %d, want %d — the limit is reported in "+
				"whichever unit the cause names, so a byte truncation reporting the entry budget "+
				"would read as a root of %d files", record.Limit, maxWalkedBytes, maxWalkedFiles)
		}
	})
}

// The shape of the depth fixture: one chain of directories exactly as deep as
// the walk will go, wide enough at both ends of the stack to need more than one
// batch per level.
//
// The width is where the mechanism is tested rather than the bound. A level
// holding readDirBatchSize+1 entries is one the walk has to come back to for a
// second batch — and at the deepest level it has to do that while every one of
// its ancestors is still open, which is the arrangement maxWalkDepth exists to
// bound and the one a single ReadDir of a whole directory used to make
// unbounded. The levels between them are deliberately narrow: what they
// contribute is length, and every entry past what proves that is fixture-
// building time spent for nothing.
const (
	// depthWideJunk is how many unindexed files the root and the deepest level
	// hold, chosen to spill past one batch by exactly one entry.
	depthWideJunk = readDirBatchSize + 1
	// depthNarrowJunk is how many each level between them holds.
	depthNarrowJunk = 3
	// depthHiddenFiles is how many indexed files sit inside the hidden directory
	// at the very bottom, which the walk must neither descend into nor trip its
	// depth bound over.
	depthHiddenFiles = 2
)

// depthMediaName is the one file in the depth fixture with an indexed
// extension, and it sits at the deepest level the bound allows. Finding it is
// how a scenario states that the walk really reached that level rather than
// stopping quietly somewhere above it.
const depthMediaName = "Der Tatortreiniger (2011).mp4"

// depthMediaBody is what that file holds. Non-empty so that the size the walk
// reports is a value only entry.Info could have produced.
const depthMediaBody = "0123456789ab"

// depthHiddenDir is the hidden directory at the bottom of the chain. Descending
// into it would be one level past the bound, so it is also the entry that says
// whether the hidden-name check still runs ahead of the depth check.
const depthHiddenDir = ".Trashes"

// depthTree is what buildDepthChain wrote, in the terms the scenarios assert
// against.
type depthTree struct {
	// mediaPath is the relative path of the one indexed file, at the deepest
	// level the bound allows.
	mediaPath string
	// findings is how many unindexed files the tree holds, which is how many
	// findings a complete walk of it must record.
	findings int
	// entries is how many entries the walk will count, the root included and
	// the hidden directory's contents excluded.
	entries int
	// pathBytes is what walking it spends against maxWalkedBytes.
	pathBytes int
}

// buildDepthChain writes a chain of directories exactly maxWalkDepth levels
// deep, counting the root as the first, and returns what it wrote.
//
// The one indexed file goes at the bottom rather than anywhere convenient: a
// walk that stopped early would still report a plausible number of findings
// from the levels it did reach, and this file is what makes the difference
// between "walked the whole chain" and "walked some of it" observable.
func buildDepthChain(t *testing.T, root string) depthTree {
	t.Helper()

	var tree depthTree
	// The root itself is an entry the walk counts, the same as every directory
	// below it.
	tree.entries = 1

	dir := root
	segments := make([]string, 0, maxWalkDepth-1)

	for level := 1; level <= maxWalkDepth; level++ {
		junk := depthNarrowJunk
		if level == 1 || level == maxWalkDepth {
			junk = depthWideJunk
		}
		for i := range junk {
			name := fmt.Sprintf("%04d.txt", i)
			writeBudgetEntry(t, filepath.Join(dir, name))
			tree.pathBytes += len(strings.Join(append(slices.Clone(segments), name), "/"))
		}
		tree.findings += junk
		tree.entries += junk

		if level == maxWalkDepth {
			break
		}
		name := fmt.Sprintf("d%02d", level)
		segments = append(segments, name)
		dir = filepath.Join(dir, name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("creating level %d of the depth fixture: %v", level+1, err)
		}
		tree.entries++
	}

	if err := os.WriteFile(filepath.Join(dir, depthMediaName), []byte(depthMediaBody), 0o644); err != nil {
		t.Fatalf("writing the depth fixture's one indexed file: %v", err)
	}
	tree.mediaPath = strings.Join(append(slices.Clone(segments), depthMediaName), "/")
	tree.pathBytes += len(tree.mediaPath)
	tree.entries++

	// Hidden, and one level past the bound. It costs a slot and its contents
	// cost nothing — but it is also the entry that would trip the depth bound
	// if the hidden-name check had been moved below it, which is the whole
	// reason it sits at exactly this level.
	hidden := filepath.Join(dir, depthHiddenDir)
	if err := os.Mkdir(hidden, 0o755); err != nil {
		t.Fatalf("creating the depth fixture's hidden directory: %v", err)
	}
	tree.entries++
	for i := range depthHiddenFiles {
		writeBudgetEntry(t, filepath.Join(hidden, fmt.Sprintf("%02d.mp4", i)))
	}

	return tree
}

// buildDepthOverflow writes a chain one level deeper than the walk will go,
// holding an indexed file at the bottom that it must therefore never reach.
//
// Deliberately empty of files above that bottom level, and that emptiness is
// load-bearing rather than laziness: the walk returns the moment it trips a
// bound, so any entry still pending on any frame is one the result would or
// would not hold depending on the order the filesystem handed that frame its
// batch. A chain of nothing but directories has no pending entries to be
// uncertain about, so every count below is exact.
func buildDepthOverflow(t *testing.T, root string) {
	t.Helper()

	dir := root
	for level := 1; level <= maxWalkDepth; level++ {
		dir = filepath.Join(dir, fmt.Sprintf("d%02d", level))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("creating level %d of the too-deep fixture: %v", level+1, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, depthMediaName), []byte(depthMediaBody), 0o644); err != nil {
		t.Fatalf("writing the too-deep fixture's indexed file: %v", err)
	}
}

// openDescriptors counts the descriptors this process holds open, and skips the
// scenario on a platform that does not publish them.
//
// Both paths list the calling process's own descriptors, including the one
// opened to read the listing — which is why before and after are taken the same
// way rather than adjusted: the transient descriptor is in both counts.
//
// Readdirnames rather than os.ReadDir, and that is not a preference. os.ReadDir
// stats every entry it lists to fill in its type, and on macOS these entries are
// descriptors rather than files: statting one that has since been closed answers
// EBADF and takes the whole listing down with it. The count is all this needs,
// and names are all a count requires.
func openDescriptors(t *testing.T) int {
	t.Helper()

	var refused []string
	for _, dir := range []string{"/proc/self/fd", "/dev/fd"} {
		published, err := os.Open(dir)
		if err != nil {
			refused = append(refused, fmt.Sprintf("%s: %v", dir, err))
			continue
		}
		names, err := published.Readdirnames(-1)
		published.Close()
		if err != nil {
			refused = append(refused, fmt.Sprintf("%s: %v", dir, err))
			continue
		}
		return len(names)
	}
	// The reason is reported rather than swallowed: a skip that only says "not
	// supported" is indistinguishable from a skip that is hiding a permission
	// problem on a platform that does publish these, and this scenario is the
	// only one covering a leak that never fails a test on its own.
	t.Skipf("this scenario counts the descriptors the process holds open and neither source "+
		"could be read (%s), so the platform does not publish them", strings.Join(refused, "; "))
	return 0
}

// TestWalkBoundsDirectoryDepth covers maxWalkDepth: the third bound, and the
// only one that sees a chain of directories at all. See the file header for the
// scenario list.
//
// Not parallel, and scenario 11 in particular cannot be: it counts the
// descriptors the whole process holds open, which is only a statement about this
// walk while nothing else in the binary is opening files. Go resumes parallel
// tests only once the serial ones have finished, so a serial test has the
// process to itself.
func TestWalkBoundsDirectoryDepth(t *testing.T) {
	atTheBound := t.TempDir()
	tree := buildDepthChain(t, atTheBound)

	pastTheBound := t.TempDir()
	buildDepthOverflow(t, pastTheBound)

	t.Run("a chain exactly maxWalkDepth directories deep is walked to the end", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.files) with the relPath
		// and size of its one entry, len(walkResult.findings), the reason each
		// carries, the number of distinct paths among them,
		// len(walkResult.retained), and the tree's entries and path bytes
		// against the other two bounds.
		s, lib, _ := walkFixture(t, atTheBound)

		// The claim that makes this a scenario about depth alone. This tree is
		// tiny against the other two bounds, so a walk that stopped here would
		// have stopped on the one being tested.
		if tree.entries >= maxWalkedFiles {
			t.Fatalf("the depth fixture holds %d entries against a budget of %d — it is supposed "+
				"to be a boundary on depth and nowhere near the entry count", tree.entries, maxWalkedFiles)
		}
		if tree.pathBytes >= maxWalkedBytes {
			t.Fatalf("the depth fixture spends %d path bytes against a budget of %d — it is "+
				"supposed to be a boundary on depth and nowhere near the byte count",
				tree.pathBytes, maxWalkedBytes)
		}

		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a chain exactly %d levels deep — the root "+
				"counts as the first, so the last level the bound allows must still be walked",
				maxWalkDepth)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}

		// The file at the bottom of the chain, which is the whole difference
		// between a walk that went all the way down and one that stopped quietly
		// somewhere above and reported a plausible number of findings anyway.
		if len(result.files) != 1 {
			t.Fatalf("the walk found %d files to index, want 1 — the one at the deepest level the "+
				"bound allows, which is how this scenario says the walk got there at all",
				len(result.files))
		}
		if result.files[0].relPath != tree.mediaPath {
			t.Errorf("the walked file is %q, want %q — the relative path is built one level at a "+
				"time on the way down and is the key media_file is stored under, so every segment "+
				"and every separator in it has to survive the descent",
				result.files[0].relPath, tree.mediaPath)
		}
		if want := int64(len(depthMediaBody)); result.files[0].size != want {
			t.Errorf("the walked file's size = %d, want %d — the walk stats what it will index and "+
				"nothing else, so this is the value entry.Info produced", result.files[0].size, want)
		}

		// The claim about the batching underneath the bound: two of these levels
		// hold more than one batch, and one of them is the deepest, so a frame
		// had to go back for a second read while sixty-three ancestors were
		// still open. An entry dropped between two batches or handed back twice
		// shows up in one of these two numbers.
		if len(result.findings) != tree.findings {
			t.Errorf("the walk recorded %d findings, want %d — one per unindexed file at every "+
				"level, including the two levels that hold more entries than one batch",
				len(result.findings), tree.findings)
		}
		if got := distinctPaths(result.findings); got != len(result.findings) {
			t.Errorf("the walk recorded %d findings naming only %d different paths — an entry "+
				"reported twice means a frame re-read a batch it had already drained",
				len(result.findings), got)
		}
		for _, item := range result.findings {
			if item.reason != ReasonUnplayableExtension {
				t.Fatalf("the finding for %q reads %q, want %q — every unindexed file in this "+
					"fixture is an ordinary regular file",
					item.path, item.reason, ReasonUnplayableExtension)
			}
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing — every entry in this tree could be read",
				result.retained)
		}
	})

	t.Run("a hidden directory one level past the depth limit is pruned rather than tripping the bound", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.files), and that no
		// reported path lies under the hidden directory.
		s, lib, _ := walkFixture(t, atTheBound)
		result := walk(t, s, lib)

		// maxWalkDepth's own doc promises that a directory pruned by its name
		// never reaches the depth check — the same "one slot, no subtree cost"
		// bargain the other two bounds give it. This directory sits at exactly
		// the level where descending would trip the bound, so swapping those two
		// checks around turns this root from one that fits into one that is cut
		// short, and takes the rest of the level down with it.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree whose only entry past the depth " +
				"limit is a hidden directory — a name the walk will not descend into must not " +
				"cost it the depth it never spends")
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none", len(got))
		}
		if len(result.files) != 1 {
			t.Errorf("the walk found %d files to index, want 1 — the %d inside %q are behind a "+
				"name the walk must not descend into", len(result.files), depthHiddenFiles, depthHiddenDir)
		}
		for _, item := range result.findings {
			if strings.Contains(item.path, "/"+depthHiddenDir+"/") {
				t.Errorf("the finding %q reports an entry inside the hidden directory — its "+
					"contents cost nothing and are reported as nothing", item.path)
			}
		}
	})

	t.Run("one directory past the depth limit truncates and names the depth bound", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, len(walkResult.findings)
		// with the reason and path of the one of them, len(walkResult.files),
		// len(walkResult.retained), and the announcement's Level, library,
		// cause, limit and visited.
		s, lib, written := walkFixture(t, pastTheBound)
		result := walk(t, s, lib)

		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a chain %d levels deep against a bound of "+
				"%d — the walk holds one open handle and one in-flight batch per level, and a "+
				"chain long enough is the one shape the entry count cannot see, since it charges "+
				"a directory once however deep it sits", maxWalkDepth+1, maxWalkDepth)
		}

		// Exact, because a chain of nothing but directories leaves no entry
		// pending on any frame when the walk returns.
		if len(result.findings) != 1 {
			t.Fatalf("the walk recorded %d findings, want exactly 1 — this fixture holds no file "+
				"the walk can reach, so the entry naming the truncation is the only thing to "+
				"report", len(result.findings))
		}
		if result.findings[0].reason != ReasonWalkTruncated {
			t.Errorf("the finding reads %q, want %q", result.findings[0].reason, ReasonWalkTruncated)
		}
		if result.findings[0].path != "" {
			t.Errorf("the truncation finding's path = %q, want empty — no single file is "+
				"responsible for a root that was simply too deep", result.findings[0].path)
		}
		// The file at the bottom of the too-deep directory. Nothing past the cut
		// is walked, statted or reported — stated here without naming which
		// entry was cut, because this fixture has only one candidate.
		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — the only indexed file in this "+
				"fixture lies inside the directory the bound refused to open", len(result.files))
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing", result.retained)
		}

		record := announcement(t, written, lib.Path)
		if record.Library != lib.Name {
			t.Errorf("the truncation names the library %q, want %q", record.Library, lib.Name)
		}
		if record.Cause != "depth" {
			t.Errorf("the truncation reports cause %q, want %q — this root holds a few dozen "+
				"entries and a few kilobytes of path, so neither of the other two bounds was "+
				"anywhere near being reached", record.Cause, "depth")
		}
		if record.Limit != maxWalkDepth {
			t.Errorf("the truncation reports a limit of %d, want %d — the limit is reported in "+
				"whichever unit the cause names, so a depth truncation reporting the entry budget "+
				"would read as a root of %d files", record.Limit, maxWalkDepth, maxWalkedFiles)
		}
		// The root and one entry per level, and nothing else: this is what tells
		// an operator that a root cut short on depth was not also large.
		if record.Visited != maxWalkDepth+1 {
			t.Errorf("the truncation reports %d entries visited, want %d — the root itself and one "+
				"directory per level, up to and including the one that would not fit",
				record.Visited, maxWalkDepth+1)
		}
		if record.Visited >= maxWalkedFiles {
			t.Errorf("the truncation reports %d entries visited against an entry budget of %d — "+
				"this root is supposed to be stopped by its depth while its entry count is never "+
				"in question", record.Visited, maxWalkedFiles)
		}
	})

	t.Run("a walk that stops at the depth bound leaves no directory open", func(t *testing.T) {
		// Attributes checked: the number of descriptors this process holds open
		// before and after a completing walk and a truncating walk of a deep
		// tree.
		//
		// The failure this rules out does not fail: a walk that abandons a stack
		// of open directories on its way out leaks one descriptor per level, and
		// nothing goes wrong until some later scan cannot open a file at all.
		// The truncating arm is the one that matters — a walk that finishes
		// normally has already popped and closed every frame by the time it
		// returns, while a truncation returns with all of them still on the
		// stack and only the deferred sweep to close them.
		before := openDescriptors(t)

		const walks = 3
		for range walks {
			deep, deepLib, _ := walkFixture(t, atTheBound)
			if result := walk(t, deep, deepLib); result.truncated {
				t.Fatalf("the completing arm truncated, so it is no longer the arm it claims to be")
			}
			cut, cutLib, _ := walkFixture(t, pastTheBound)
			if result := walk(t, cut, cutLib); !result.truncated {
				t.Fatalf("the truncating arm completed, so it is no longer the arm it claims to be")
			}
		}

		if after := openDescriptors(t); after != before {
			t.Errorf("the process holds %d descriptors open after %d deep walks and %d before — a "+
				"walk that stops partway down holds one open directory per level, and every one "+
				"of them has to be closed on the way out or the server runs out of descriptors "+
				"after enough scans", after, walks*2, before)
		}
	})
}

// The shape of the batching fixture: sibling directories whose listings sit on
// either side of one batch and exactly on it.
//
// readDirBatchSize is the mechanism the three bounds are enforced through, and
// the boundary it creates is invisible in every other fixture here: a directory
// of a few entries and a directory of two hundred thousand both exercise the
// same "read a batch, drain it, read again" loop, but only a directory whose
// size lands on the boundary exercises what happens when a read comes back
// exactly full and the next one comes back empty.
const (
	// batchUnderFull is a listing that fits in one batch with room to spare.
	batchUnderFull = readDirBatchSize - 1
	// batchExactlyFull is a listing that fills one batch exactly, so the read
	// after it returns nothing at all — the case an implementation reading "a
	// short batch means the end" would get right and this one wrong.
	batchExactlyFull = readDirBatchSize
	// batchOverFull is a listing that spills into a second batch by one entry.
	batchOverFull = readDirBatchSize + 1
)

// batchSeasonDir is a season folder named the way this household names them,
// and batchSeasonFiles are the episodes inside it.
//
// Not decoration: the relative path is built one segment at a time on the way
// down and is the key media_file is stored under, so a name carrying anything
// past ASCII has to survive that descent byte for byte. rescan_test.go already
// asserts paths of this shape end to end, which is why this fixture can state
// the same claim about the walk alone without introducing any platform exposure
// the package does not already carry.
const batchSeasonDir = "Staffel 01 – Übersicht"

var batchSeasonFiles = []string{"01 - Lügen.txt", "02 - Größe.txt"}

// batchEmptyDir is a directory holding nothing, which the walk has to open,
// read to its end and pop without reporting anything about it.
const batchEmptyDir = "leer"

// buildBatchTree writes the sibling directories the batching scenario walks,
// and returns how many findings a complete walk of it must record.
func buildBatchTree(t *testing.T, root string) int {
	t.Helper()

	total := 0
	for name, count := range map[string]int{
		"unter": batchUnderFull,
		"genau": batchExactlyFull,
		"drei":  batchOverFull,
	} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("creating the %q directory: %v", name, err)
		}
		for i := range count {
			writeBudgetEntry(t, filepath.Join(root, name, fmt.Sprintf("%04d.txt", i)))
		}
		total += count
	}

	if err := os.Mkdir(filepath.Join(root, batchEmptyDir), 0o755); err != nil {
		t.Fatalf("creating the empty directory: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, batchSeasonDir), 0o755); err != nil {
		t.Fatalf("creating the season directory: %v", err)
	}
	for _, name := range batchSeasonFiles {
		writeBudgetEntry(t, filepath.Join(root, batchSeasonDir, name))
	}
	return total + len(batchSeasonFiles)
}

// TestWalkReadsEveryEntryOfADirectory covers the batched read the three bounds
// are enforced through. See the file header for the scenario list.
//
// Not parallel, for the reason the rest of this file is not, though this fixture
// is small enough that it would not matter.
func TestWalkReadsEveryEntryOfADirectory(t *testing.T) {
	root := t.TempDir()
	wantFindings := buildBatchTree(t, root)

	t.Run("a directory's listing is read to its end across every batch boundary", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, len(walkResult.findings),
		// the number of distinct paths among them, the reason each carries, the
		// two non-ASCII paths, that the empty directory earns no finding, and
		// len(walkResult.files) and len(walkResult.retained).
		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree of %d entries — nothing here is "+
				"near any of the three bounds", wantFindings)
		}

		// The pair that carries the scenario. The length alone would still look
		// right if a frame handed one entry back twice and dropped another, and
		// the count of distinct paths alone would still look right if it simply
		// dropped one; together they say every entry of every directory was
		// reported exactly once, including the directory that ends exactly on a
		// batch boundary and the one that spills past it by a single entry.
		if len(result.findings) != wantFindings {
			t.Errorf("the walk recorded %d findings, want %d — one per file across directories of "+
				"%d, %d and %d entries against a batch of %d, plus the season folder",
				len(result.findings), wantFindings,
				batchUnderFull, batchExactlyFull, batchOverFull, readDirBatchSize)
		}
		if got := distinctPaths(result.findings); got != len(result.findings) {
			t.Errorf("the walk recorded %d findings naming only %d different paths — an entry "+
				"reported twice means a batch was drained and then read again",
				len(result.findings), got)
		}

		byPath := make(map[string]string, len(result.findings))
		for _, item := range result.findings {
			if item.reason != ReasonUnplayableExtension {
				t.Fatalf("the finding for %q reads %q, want %q", item.path, item.reason,
					ReasonUnplayableExtension)
			}
			if strings.HasPrefix(item.path, batchEmptyDir+"/") {
				t.Errorf("the walk reported %q, but %q holds nothing", item.path, batchEmptyDir)
			}
			byPath[item.path] = item.reason
		}

		for _, name := range batchSeasonFiles {
			want := batchSeasonDir + "/" + name
			if _, ok := byPath[want]; !ok {
				t.Errorf("the walk reported no finding for %q — a relative path is built one "+
					"segment at a time on the way down, and a name carrying anything past ASCII "+
					"has to come back out of that byte for byte", want)
			}
		}

		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — nothing in this fixture "+
				"carries an extension this server plays", len(result.files))
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing", result.retained)
		}
	})

	t.Run("a root holding nothing at all is walked without complaint", func(t *testing.T) {
		// Attributes checked: every field of the walkResult, and that the walk
		// returned no error.
		//
		// The same code path the empty directory above takes, at the one place
		// it has no parent to be popped back into: the first batch comes back
		// empty and the frame is finished before it has processed anything. A
		// root that holds nothing is not an error — what a scan then does about
		// it is the empty-root guard's business, and status_test.go's.
		s, lib, written := walkFixture(t, t.TempDir())
		result := walk(t, s, lib)

		checkNothingWalked(t, result, "an empty root holds nothing to report")
		if records := budgetLog(t, written); len(records) != 0 {
			t.Errorf("the walk wrote %d log records over an empty root, want none — an empty "+
				"directory is not a problem the walk has an opinion about", len(records))
		}
	})
}

// TestWalkAbandonsTheRootRatherThanReportingPartOfIt covers every way one walk
// can fail. See scenario 13 in the file header.
//
// Table-driven because the claim is the same for all of them and it is the
// claim that matters: whatever went wrong, the caller gets an error and the
// zero walkResult, never a partial account of the root. A walk that returned
// what it had managed to collect would be indistinguishable from a walk over a
// library somebody had emptied, and the removal pass would then delete every
// title below the point it failed at.
//
// Not parallel: two of the cases chmod a directory to nothing, and t.TempDir's
// own cleanup has to be able to remove it again afterwards.
func TestWalkAbandonsTheRootRatherThanReportingPartOfIt(t *testing.T) {
	// unreadable takes every permission off a directory and gives them back
	// when the test ends, so that the temporary tree can still be removed.
	unreadable := func(t *testing.T, path string) {
		t.Helper()

		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatalf("making %q unreadable: %v", filepath.Base(path), err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(path, 0o700)
		})
	}

	const (
		rootMessage      = "a library root could not be read"
		directoryMessage = "a directory under a library root could not be read"
	)

	cases := []struct {
		// name is the scenario, in the terms the failure would be described in.
		name string
		// build returns the path to configure as the library root, and stages
		// whatever has to be wrong with it.
		build func(t *testing.T) string
		// cancelled is whether the walk is handed a context that is already
		// done, which is the one failure here that is nobody's fault.
		cancelled bool
		// wantErr is the sentinel the caller has to be able to match on. Never
		// the underlying *fs.PathError, whose message embeds the absolute path.
		wantErr error
		// wantMessage is the one log record the walk is expected to write, or
		// empty when it should write none.
		wantMessage string
	}{
		{
			name: "a root that cannot be opened",
			build: func(t *testing.T) string {
				root := t.TempDir()
				unreadable(t, root)
				return root
			},
			wantErr:     errRootUnreadable,
			wantMessage: directoryMessage,
		},
		{
			name: "a directory below the root that cannot be opened",
			build: func(t *testing.T) string {
				root := t.TempDir()
				writeBudgetEntry(t, filepath.Join(root, "Casablanca (1942).mp4"))
				writeBudgetEntry(t, filepath.Join(root, "Metropolis (1927).mp4"))
				closed := filepath.Join(root, "Serien")
				if err := os.Mkdir(closed, 0o755); err != nil {
					t.Fatalf("creating the subdirectory: %v", err)
				}
				writeBudgetEntry(t, filepath.Join(closed, "Dark.mp4"))
				unreadable(t, closed)
				return root
			},
			wantErr:     errRootUnreadable,
			wantMessage: directoryMessage,
		},
		{
			name: "a root that is an ordinary file",
			build: func(t *testing.T) string {
				root := filepath.Join(t.TempDir(), "Filme")
				writeBudgetEntry(t, root)
				return root
			},
			wantErr:     errRootUnreadable,
			wantMessage: rootMessage,
		},
		{
			name: "a root that is not there at all",
			build: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "Filme")
			},
			wantErr:     errRootUnreadable,
			wantMessage: rootMessage,
		},
		{
			name: "a context cancelled before the walk begins",
			build: func(t *testing.T) string {
				root := t.TempDir()
				writeBudgetEntry(t, filepath.Join(root, "Casablanca (1942).mp4"))
				return root
			},
			cancelled: true,
			wantErr:   context.Canceled,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error against its sentinel, every field of
			// the returned walkResult, the number of log records and the message
			// they carry, and that none of them renders the path that failed.
			root := tc.build(t)
			s, lib, written := walkFixture(t, root)

			ctx := t.Context()
			if tc.cancelled {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}

			result, err := s.walkRoot(ctx, lib)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("walkRoot() = %v, want an error matching %v — the caller decides what to "+
					"do about a root it could not read by matching on the sentinel, and a "+
					"*fs.PathError would carry the mount point into whatever it logs next",
					err, tc.wantErr)
			}
			checkNothingWalked(t, result, "a walk that could not finish is not a partial account "+
				"of the root, because a partial account and an emptied library look the same to "+
				"the removal pass")

			records := budgetLog(t, written)
			for _, record := range records {
				if strings.Contains(record.Raw, root) {
					t.Errorf("the log record %q renders the path that failed — the configured "+
						"library name is what identifies a root, and a root is a mount point",
						record.Raw)
				}
			}

			if tc.wantMessage == "" {
				if len(records) != 0 {
					t.Errorf("the walk wrote %d log records after being cancelled, want none — a "+
						"shutdown is not a fault of the library's", len(records))
				}
				return
			}
			if len(records) != 1 {
				t.Fatalf("the walk wrote %d log records, want exactly 1 naming why it gave up",
					len(records))
			}
			if records[0].Message != tc.wantMessage {
				t.Errorf("the walk logged %q, want %q — the root's own guard and a directory below "+
					"it are different failures and an operator has to be able to tell which one "+
					"they are looking at", records[0].Message, tc.wantMessage)
			}
			if records[0].Level != "WARN" {
				t.Errorf("the failure was logged at %q, want WARN — a root that cannot be read is "+
					"not ordinary progress", records[0].Level)
			}
			if records[0].Library != lib.Name {
				t.Errorf("the failure names the library %q, want %q", records[0].Library, lib.Name)
			}
		})
	}
}
