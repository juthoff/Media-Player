// Tests for the two budgets walkRoot spends on one library root: which entries
// cost a slot against maxWalkedFiles, which of their paths cost bytes against
// maxWalkedBytes, which cost nothing at all, and what the walk reports when
// either budget runs out.
//
// Package scanner, not scanner_test, and for the reason status_internal_test.go
// and series_internal_test.go give about theirs. walkRoot, walkResult.truncated
// and maxWalkedFiles are all unexported, and from outside the package the cap is
// reachable only through a full scan. status_test.go's scenario 9 does drive
// exactly that, because the end-to-end claim — the run completes, the removal
// pass is skipped, the report says so — is worth making against the real thing.
// What a scan cannot state is which kinds of entry the budget counts. Its
// fixture is one flat directory of ordinary files, so it would pass unchanged
// against a counter that still exempted directories from the budget, or hidden
// entries, or that descended into a hidden directory before counting anything
// inside it. Each of those is an unbounded tree the cap exists to stop, and each
// of them regresses silently.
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
// before it ever reached the end.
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
// Each tree is built once and mutated between scenarios, so they run in order
// and none of them is parallel. Fixtures at this scale are the cheapest that can
// state either boundary at all — both bounds are constants, so a smaller tree
// cannot reach them — and it is why nothing here is probed: walkRoot forks no
// child process, and the Scanner it needs has neither an index nor a prober
// behind it.
//
// Scenarios, the first four on the entry budget and the last three on the byte
// budget:
//  1. a tree of exactly the walk's budget is walked to the end — checks:
//     walkResult.truncated, the absence of any ReasonWalkTruncated finding,
//     len(walkResult.files) and the relPath and size of the one file in it,
//     len(walkResult.findings), len(walkResult.retained), that no path under the
//     hidden directory and no dot-named path reached either list, and that the
//     tree spends far less than maxWalkedBytes, so that the two budgets are
//     being tested apart
//  2. one entry past the budget stops the walk and reports it — checks:
//     walkResult.truncated, the number of ReasonWalkTruncated findings and the
//     path the one of them carries, len(walkResult.findings),
//     len(walkResult.files), and the absence of the entry that overflowed
//  3. the truncation is announced once, naming the library and the entry budget
//     — checks: the number of records carrying the truncation message, their
//     Level, library, cause and limit attributes, and that no record anywhere in
//     the run renders the root's own path
//  4. a truncated root reports the same shape on a second walk — checks: the
//     relPath, size and modTime of every walked file and the path and reason of
//     every finding of the second walk against the first, in order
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
//
// Scenarios 3 and 7 are a pair, and neither is worth much alone: a truncation
// that always blamed the entry count would pass 3 and fail 7, and it would send
// an operator counting files under a root whose file count was never the
// problem.
//
// Out of scope:
//   - Determinism on the byte budget. Scenario 4 makes that claim on the entry
//     budget, and both bounds stop the walk through one shared closure, over the
//     same lexical order, so a second copy of it would restate the mechanism
//     rather than test it.
//   - A root that trips both budgets at once. There is one truncated flag, one
//     reason and one finding whichever bound fires, and scenarios 2 and 6 assert
//     that shape independently; which of the two got there first is the log's
//     business, and that is scenarios 3 and 7.
//   - What a scan then does with a truncated walk — the removal pass it skips,
//     the rows that survive, the report it commits. status_test.go's scenario 9
//     drives all of it end to end.
//   - The cost of any single os.ReadDir. walkRoot's own doc comment records that
//     one directory holding an enormous listing pays that read in full before
//     the callback runs for anything inside it, which is the one thing this cap
//     does not bound; closing it means not using filepath.WalkDir at all.
//   - That dot-named entries are skipped rather than reported, and that a
//     hidden directory is not descended into. Those are #50's claims and
//     status_test.go's scenario 8 covers them; what is asserted here is only
//     that being skipped is not the same as being free.
package scanner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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
	// carry an indexed extension too, so descending into it would show up as
	// walked files rather than as a number.
	budgetHiddenFiles = 50
	// budgetRootJunk is the remainder of the budget, spent on unindexed files
	// at the root. The three subtracted at the end are the entries that are one
	// of a kind: the root itself, the hidden directory, and the one real film.
	budgetRootJunk = maxWalkedFiles - budgetSubdirs*budgetJunkPerDir -
		budgetSubdirs - budgetDotFiles - 3
	// budgetFindings is how many entries of the tree become findings: every
	// unindexed file and nothing else. Directories, dot-named files and the
	// contents of the hidden directory all reach neither list, which is what
	// makes this number the assertion that they were still counted.
	budgetFindings = budgetSubdirs*budgetJunkPerDir + budgetRootJunk
)

// budgetMediaName is the tree's one file with an indexed extension. It sorts
// after every directory and before the junk at the root, so it is walked well
// inside the budget in both scenarios.
const budgetMediaName = "m-real.mp4"

// budgetMediaBody is what that file holds. Non-empty so that the size the walk
// reports is a value only entry.Info could have produced.
const budgetMediaBody = "0123456789ab"

// budgetOverflowName is the single entry added to push the tree one past the
// budget. It sorts after everything else under the root — "z" past the "q" of
// the root's junk, past the "m" of the film and the "d" of the directories — so
// exactly one entry overflows and the walk's cut lands on it rather than
// somewhere in the middle of the fixture.
const budgetOverflowName = "zzzz-one-more.txt"

// buildBudgetTree writes a tree holding exactly maxWalkedFiles counted entries,
// and returns how many path bytes walking it will spend.
//
// The shapes are laid out so that lexicographic order is also walk order: every
// dot-named entry sorts first, then the subdirectories (each descended into as
// WalkDir meets it), then the film, then the root's junk. Nothing about the
// scenarios depends on where in that sequence a particular junk file lands, but
// the overflow entry has to be last, and that only holds if the order is
// predictable.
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

	if err := os.WriteFile(charge(budgetMediaName), []byte(budgetMediaBody), 0o644); err != nil {
		t.Fatalf("writing the fixture's one indexed file: %v", err)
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
	// Cause is which of the two budgets ran out, "entries" or "bytes".
	Cause string `json:"cause"`
	// Limit is the bound the walk said it had reached, in whichever unit Cause
	// names.
	Limit int `json:"limit"`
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
		// ReasonWalkTruncated findings, len(walkResult.files) with the relPath
		// and size of its one entry, len(walkResult.findings),
		// len(walkResult.retained), and the absence of any hidden or dot-named
		// path from either list.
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

		// The hidden directory holds fifty files this server indexes. If the
		// walk had descended into it they would be here, and the budget would
		// have been blown fifty entries before the end of the tree.
		if len(result.files) != 1 {
			t.Fatalf("the walk found %d files to index, want 1 — every other entry in this tree is "+
				"a directory, a dot-named file or an extension this server does not play, and the "+
				"fifty inside %q are behind a name the walk must not descend into",
				len(result.files), ".Trashes")
		}
		if result.files[0].relPath != budgetMediaName {
			t.Errorf("the walked file is %q, want %q", result.files[0].relPath, budgetMediaName)
		}
		if want := int64(len(budgetMediaBody)); result.files[0].size != want {
			t.Errorf("the walked file's size = %d, want %d — the walk stats what it will index and "+
				"nothing else, so this is the value entry.Info produced",
				result.files[0].size, want)
		}

		// The count that carries the scenario: every unindexed file becomes a
		// finding, and nothing else does. It is unchanged whether or not the
		// directories, the dot-named files and the hidden directory's contents
		// were counted against the budget — which is exactly why the tree is
		// built to the budget and the next scenario adds one more.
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
		// len(walkResult.findings), len(walkResult.files), and the absence of
		// the overflowing entry from the findings.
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

		// One entry overflowed, so everything before it was reported as it would
		// have been, and the truncation costs the one entry above.
		if want := budgetFindings + 1; len(result.findings) != want {
			t.Errorf("the walk recorded %d findings, want %d — the tree's own %d, plus the one that "+
				"names the truncation", len(result.findings), want, budgetFindings)
		}
		if len(result.files) != 1 {
			t.Errorf("the walk found %d files to index, want 1 — the entry that overflowed has an "+
				"extension this server does not index", len(result.files))
		}
		for _, item := range result.findings {
			if item.path == budgetOverflowName {
				t.Errorf("the walk reported %q — nothing past the cut is walked, statted or "+
					"reported", budgetOverflowName)
			}
		}
	})

	t.Run("the truncation is announced once, naming the library and the entry budget", func(t *testing.T) {
		// Attributes checked: the number of records carrying the truncation
		// message, their Level, their library, cause and limit attributes, and
		// that no record renders the root's own path.
		s, lib, written := walkFixture(t, root)
		walk(t, s, lib)

		record := announcement(t, written, lib.Path)
		if record.Library != lib.Name {
			t.Errorf("the truncation names the library %q, want %q", record.Library, lib.Name)
		}

		// The two budgets are independent and an operator's response to them
		// differs — a library that has genuinely outgrown the entry count is a
		// library to split, while one that ran out of path bytes is a naming
		// problem somewhere below the root. A truncation that always blamed the
		// entry count would send them looking in the wrong place, and nothing
		// but this field distinguishes the two.
		if record.Cause != "entries" {
			t.Errorf("the truncation reports cause %q, want %q — this tree holds exactly one entry "+
				"more than the entry budget and a few megabytes of path bytes against a bound of "+
				"%d, so the entry count is what ran out", record.Cause, "entries", maxWalkedBytes)
		}
		if record.Limit != maxWalkedFiles {
			t.Errorf("the truncation reports a limit of %d, want %d — the number an operator would "+
				"have to get under, in the unit the cause names", record.Limit, maxWalkedFiles)
		}
	})

	t.Run("a truncated root reports the same shape on a second walk", func(t *testing.T) {
		// Attributes checked: the relPath, size and modTime of every walked file
		// and the path and reason of every finding of the second walk, against
		// the first, in order.
		s, lib, _ := walkFixture(t, root)

		first := walk(t, s, lib)
		second := walk(t, s, lib)

		// Compared element by element rather than with cmp.Diff, which the rest
		// of this package prefers: these slices hold nearly two hundred thousand
		// entries, and a whole-slice diff would answer a one-entry drift with a
		// report nobody can read.
		if len(first.files) != len(second.files) {
			t.Fatalf("the two walks found %d and %d files over one unchanged tree",
				len(first.files), len(second.files))
		}
		for i := range first.files {
			if first.files[i].relPath != second.files[i].relPath ||
				first.files[i].size != second.files[i].size ||
				!first.files[i].modTime.Equal(second.files[i].modTime) {
				t.Fatalf("walked file %d is %q on the first walk and %q on the second — a rescan of "+
					"an unchanged root has to see the same files in the same order",
					i, first.files[i].relPath, second.files[i].relPath)
			}
		}

		if len(first.findings) != len(second.findings) {
			t.Fatalf("the two walks recorded %d and %d findings over one unchanged tree — a rescan "+
				"that nothing prompted must not change what the household is told is missing",
				len(first.findings), len(second.findings))
		}
		for i := range first.findings {
			if first.findings[i] != second.findings[i] {
				t.Fatalf("finding %d is {%q, %q} on the first walk and {%q, %q} on the second — a "+
					"pathological root has to stop in the same place every time, or a rescan "+
					"silently swaps one part of the library for another",
					i, first.findings[i].path, first.findings[i].reason,
					second.findings[i].path, second.findings[i].reason)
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
// The prefix leads so that the names sort in the order they were built: the one
// file added after the boundary has to be the last one walked, and that only
// holds if the padding is a suffix.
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
// the root. Zero-padded ahead of its padding so that path order is index order.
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
	// drift from it.
	perFile := len(deepFilePath(t, prefix, 0))
	// The file that trips the bound is the one whose charge takes the total
	// past it, so this many files is the smallest number that truncates and one
	// fewer is the largest that does not.
	overflowAt := maxWalkedBytes/perFile + 1

	// The claim that makes this test about the byte budget at all. Both bounds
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
			t.Fatalf("the walk recorded %d truncation findings, want exactly 1 — either bound has "+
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
		// place, which is the same shape the entry budget leaves.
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

		// The other half of the pair the entry-budget scenario states. A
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
