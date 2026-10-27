//go:build unix

// Tests for what walkRoot charges a path against its two byte budgets when the
// path holds something the report has to escape (#493): maxWalkedBytes for an
// ordinary file, at the width its root's report form writes it —
// naming.EscapeControlAndBidi's for a movie root, which writes no lookalike
// row, and naming.EscapeLookalikePath's for a series root, whose files can be
// lookalike claimants (#547) — and maxPrunedBytes for a pruned subtree, at
// naming.EscapeLookalikePath's width whatever the root. A pruned row is written
// in that form whenever it draws like a lookalike row in the same report
// (#494), and many raw names can draw like one claimant, so the ordinary
// naming.EscapeControlAndBidi width is not a bound on it. Either escape is
// wider than what it stands for — a control byte becomes a five- or six-byte
// \u{HEX}, a two-byte combining mark after an escape a seven-byte one — so a
// root of such names charged at its raw width would hand the report up to six
// times the bytes the budget was sized for.
//
// A separate file, and build-tagged, because the names it writes are not
// portable: NTFS refuses a control byte in a name, while APFS and ext4 take
// one. Invalid UTF-8, the other six-byte escape, is not used at all, because
// darwin refuses it in a name too — a control byte and a combining mark reach
// the same charge on every platform this file builds on. darwin also refuses a
// name holding a run of 32 or more combining marks (EILSEQ), so scenario 45's
// runs are 30 marks long, which also keeps them inside NFC's stream-safe
// limit and away from the escape's NFC rule altogether. Package scanner, not
// scanner_test, for the reasons walk_internal_test.go's header gives, and the
// fixtures here are that file's own, generalised: deepNameWith,
// buildDeepTreeWith and deepFilePathWith for the file-path budget,
// buildSkipFloodWith for the pruned one.
//
// Each scenario sizes its fixture the way TestWalkBudgetBoundsPathBytes sizes
// its own — overflowAt from the charged width of a real path the fixture
// writes, one file fewer walked to the end and one more truncated — and guards
// that sizing twice before building anything: the tree stays under
// maxWalkedFiles, so the byte bound is the one that fires; and overflowAt
// times the raw width is under half the byte budget, so a walk that charged
// raw bytes would never reach the boundary at all — half rather than merely
// under, so the gap is a margin and not a rounding accident. That second
// guard is what makes every scenario here falsifiable against the charge #493
// replaced: without it a fixture could cross the budget on its raw bytes
// alone, and the truncation it asserts would say nothing about the escape.
// Scenarios 46 and 47 skip rather than fail when it does not hold, since there
// the margin depends on how much of PATH_MAX the temporary directory leaves.
//
// Nothing here is parallel, for the reason nothing in walk_internal_test.go
// is: each fixture is built to a whole-root bound, which is a constant, so no
// smaller tree can state the boundary.
//
// Scenarios:
//  44. a root of control-character names is bounded at its escaped width —
//     a tree of overflowAt-1 files padded with U+001F, under directories
//     padded the same way, is walked to the end, and one file more truncates
//     — checks, for the first walk: walkResult.truncated (false), the absence
//     of any ReasonWalkTruncated finding, len(walkResult.files),
//     len(walkResult.findings), the sum of the escaped widths of
//     walkResult.files against maxWalkedBytes, and the number of log records;
//     and for the second: walkResult.truncated (true), the one
//     ReasonWalkTruncated finding and its empty path, len(walkResult.files),
//     len(walkResult.findings), the sum of the escaped widths of
//     walkResult.files against maxWalkedBytes, and the announcement's cause,
//     limit and pathBytes
//  45. a root of combining-mark runs after a control is bounded at its
//     escaped width — the same pair, each name padded with a U+001F followed
//     by thirty U+0316 COMBINING GRAVE ACCENT BELOW, repeated as far as it
//     fits, so every mark is escaped by the mark-after-an-escape rule alone —
//     checks: the same attributes as scenario 44
//  46. a flood of control-character skipped subtrees spends the pruned budget
//     at its escaped width — a chain as deep as the walk goes, every segment
//     a five-digit counter padded with U+001F, flooded with overflowAt-1
//     children one level too deep and then one more — checks, for both walks:
//     walkResult.truncated (false), walkResult.prunedIncomplete (false, then
//     true), len(walkResult.skipped), and the sum of the escaped widths of
//     walkResult.skipped against maxPrunedBytes; and for the second, the
//     pruned-budget record's limit and prunedBytes
//  47. a flood of tab-padded skipped subtrees spends the pruned budget at the
//     lookalike width (#494) — the same flood as scenario 46, every segment
//     padded with tabs instead: a tab is left raw by the ordinary escape and
//     written as the five-byte \u{9} by the lookalike one, so only a walk
//     charging naming.EscapedLookalikeWidth reaches the sub-budget — checks:
//     the same attributes as scenario 46
//  48. a movie root named wholly in Cyrillic is charged at the ordinary
//     form's width (#547) — a tree of overflowAt files padded with "д",
//     overflowAt sized from the lookalike width, which spells every letter of
//     such a path out (#533), while the ordinary form leaves them raw —
//     checks: walkResult.truncated (false), the absence of any
//     ReasonWalkTruncated finding, len(walkResult.files), and the number of
//     log records
//  49. the same tree under a series root is charged at the lookalike width —
//     checks: walkResult.truncated (true), the one ReasonWalkTruncated
//     finding, len(walkResult.files), and the announcement's Cause and
//     PathBytes
//
// Scenarios 44 and 45 walk movie roots, so their files are charged at the
// ordinary form's width; their pads escape alike in both forms, which each
// guards, so either width sizes them.
//
// Scenarios 48 and 49 share one tree, walked read-only by each. Their
// falsifier is the inverse of the one above: at the ordinary width the tree
// spends under half the budget, and at the lookalike width it crosses it, so
// the movie walk can only finish if it is charged the narrower width and the
// series walk can only stop if it is charged the wider one.
//
// Out of scope:
//   - Invalid UTF-8 in a name, written \x{HEX}. darwin refuses it, and its
//     width is the six bytes of a two-digit control's, which scenario 44
//     already charges; naming's escape_internal_test.go pins the width itself.
//   - A hidden directory's charge against maxPrunedBytes. It reaches the same
//     chargePruned call a skipped subtree does, so a flood of them would
//     restate scenarios 46 and 47 rather than test anything new.
//   - What the report then does with an escaped path — dedupe_internal_test.go
//     and rescan_test.go drive the escape itself; the bound is this file's.
package scanner

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// escapedShape is one way of padding the path-byte fixture so that its report
// rows are written wider than its names lie on disk.
type escapedShape struct {
	// name is the subtest's name.
	name string
	// pad fills each name past its counter, as many whole copies as fit.
	pad string
}

// marksPerRun is how many combining marks scenario 45 puts after each control:
// under the 32 at which darwin refuses the name, and no more than the 30 a
// stream-safe NFC run allows before norm inserts a joiner of its own.
const marksPerRun = 30

// TestWalkChargesEscapedFilePaths covers maxWalkedBytes charged at the width
// a movie root's report writes a path at, naming.EscapeControlAndBidi's. See
// scenarios 44 and 45 in the file header.
//
// Not parallel, and neither are the shapes: each builds a tree of tens of
// thousands of files, and the package already carries several larger ones.
func TestWalkChargesEscapedFilePaths(t *testing.T) {
	// combiningGraveBelow is U+0316 COMBINING GRAVE ACCENT BELOW, a two-byte
	// mark with no precomposed partner, spliced in by name because it draws
	// onto whatever precedes it.
	combiningGraveBelow := string(rune(0x0316))

	for _, shape := range []escapedShape{
		// Scenario 44: every padding byte is a control, six bytes escaped.
		{name: "control-character names", pad: "\x1F"},
		// Scenario 45: a control, then a run of marks that the mark-after-an-
		// escape rule writes at seven bytes each.
		{name: "combining-mark runs after a control", pad: "\x1F" + strings.Repeat(combiningGraveBelow, marksPerRun)},
	} {
		t.Run(shape.name, func(t *testing.T) {
			root := t.TempDir()
			prefix := buildDeepTreeWith(t, root, shape.pad)

			// What one file costs, taken from a path the fixture really writes:
			// charged at its escaped width, while rawPerFile is what the same
			// path would have cost before #493.
			first := deepFilePathWith(t, prefix, 0, shape.pad, ".mp4")
			perFile := len(naming.EscapeControlAndBidi(first))
			rawPerFile := len(first)
			overflowAt := maxWalkedBytes/perFile + 1

			// Both forms write these pads alike, so the scenario states the
			// escaped charge however the root's kind picks its form (#547).
			if lookalike := len(naming.EscapeLookalikePath(first)); lookalike != perFile {
				t.Fatalf("the fixture path is %d bytes in the lookalike form and %d in the ordinary one — "+
					"the pad is meant to escape alike in both, so the count below would depend on which "+
					"form the walk charges", lookalike, perFile)
			}

			if entries := overflowAt + budgetDeepDepth + 1; entries >= maxWalkedFiles {
				t.Fatalf("crossing the %d-byte budget at %d charged bytes a path takes %d entries, "+
					"past the %d-entry budget — the entry count would stop this walk first",
					maxWalkedBytes, perFile, entries, maxWalkedFiles)
			}
			// The falsifier: at its raw width this whole tree spends under half
			// the budget, so only a walk charging the escaped width ever stops.
			if raw := overflowAt * rawPerFile; raw >= maxWalkedBytes/2 {
				t.Fatalf("%d files of %d raw bytes spend %d bytes, not under half the %d-byte "+
					"budget — a walk charging raw bytes could cross it too, and this test would "+
					"not tell the two charges apart", overflowAt, rawPerFile, raw, maxWalkedBytes)
			}

			for i := range overflowAt - 1 {
				path := deepFilePathWith(t, prefix, i, shape.pad, ".mp4")
				writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(path)))
			}

			t.Run("a tree just under the escaped byte budget is walked to the end", func(t *testing.T) {
				// Attributes checked: walkResult.truncated, the number of
				// ReasonWalkTruncated findings, len(walkResult.files),
				// len(walkResult.findings), the sum of the files' escaped widths,
				// and the number of log records.
				s, lib, written := walkFixture(t, root)
				result := walk(t, s, lib)

				if result.truncated {
					t.Fatalf("walkResult.truncated = true over a tree charging %d escaped bytes "+
						"against a budget of %d — the last path the budget affords must still be walked",
						(overflowAt-1)*perFile, maxWalkedBytes)
				}
				if got := truncationFindings(result); len(got) != 0 {
					t.Errorf("the walk recorded %d truncation findings, want none", len(got))
				}
				if len(result.files) != overflowAt-1 {
					t.Errorf("the walk kept %d files, want %d — every .mp4 of the fixture",
						len(result.files), overflowAt-1)
				}
				if len(result.findings) != 0 {
					t.Errorf("the walk recorded %d findings, want none — every entry is an indexed "+
						"file or a directory", len(result.findings))
				}
				if charged := escapedFileWidths(result, naming.EscapeControlAndBidi); charged != (overflowAt-1)*perFile || charged > maxWalkedBytes {
					t.Errorf("the walked files are %d bytes escaped, want %d and at most %d",
						charged, (overflowAt-1)*perFile, maxWalkedBytes)
				}
				if records := budgetLog(t, written); len(records) != 0 {
					t.Errorf("the walk wrote %d log records, want none — nothing ran out", len(records))
				}
			})

			writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(
				deepFilePathWith(t, prefix, overflowAt-1, shape.pad, ".mp4"))))

			t.Run("one file more truncates on escaped bytes its raw bytes never reach", func(t *testing.T) {
				// Attributes checked: walkResult.truncated, the number of
				// ReasonWalkTruncated findings and the path of the one of them,
				// len(walkResult.files), len(walkResult.findings), the sum of the
				// files' escaped widths, and the announcement's Cause, Limit and
				// PathBytes.
				s, lib, written := walkFixture(t, root)
				result := walk(t, s, lib)

				// The claim #493 exists for. Raw, these paths spend under half the
				// budget; a walk that charged their raw length would keep every
				// one and hand dedupeFindings escaped copies far past 64 MiB.
				if !result.truncated {
					t.Fatalf("walkResult.truncated = false over %d files charging %d escaped bytes "+
						"(%d raw) against a %d-byte budget — the walk is charging raw widths, not "+
						"the width the report writes", overflowAt, overflowAt*perFile,
						overflowAt*rawPerFile, maxWalkedBytes)
				}
				truncations := truncationFindings(result)
				if len(truncations) != 1 {
					t.Fatalf("the walk recorded %d truncation findings, want exactly 1", len(truncations))
				}
				if truncations[0].path != "" {
					t.Errorf("the truncation finding's path = %q, want empty", truncations[0].path)
				}
				if len(result.files) != overflowAt-1 {
					t.Errorf("the walk kept %d files, want %d — every file the budget affords, and "+
						"not the one whose charge crossed it", len(result.files), overflowAt-1)
				}
				if len(result.findings) != 1 {
					t.Errorf("the walk recorded %d findings, want 1 — the truncation alone",
						len(result.findings))
				}
				if charged := escapedFileWidths(result, naming.EscapeControlAndBidi); charged > maxWalkedBytes {
					t.Errorf("the walked files are %d bytes escaped, past the %d-byte budget — the "+
						"report's copies of them are what this bound exists to hold",
						charged, maxWalkedBytes)
				}

				record := announcement(t, written, lib.Path)
				if record.Cause != "bytes" {
					t.Errorf("the truncation reports cause %q, want %q", record.Cause, "bytes")
				}
				if record.Limit != maxWalkedBytes {
					t.Errorf("the truncation reports a limit of %d, want %d", record.Limit, maxWalkedBytes)
				}
				if record.PathBytes <= maxWalkedBytes || record.PathBytes != overflowAt*perFile {
					t.Errorf("the truncation reports pathBytes=%d, want %d, past the %d-byte limit — "+
						"each path charged at its escaped width, the tipping one included",
						record.PathBytes, overflowAt*perFile, maxWalkedBytes)
				}
			})
		})
	}
}

// escapedFileWidths sums the width escape writes each of result.files' paths
// at — naming.EscapeControlAndBidi for a movie root and
// naming.EscapeLookalikePath for a series root, what reportedWidth charges
// them (#547) — recomputed from the paths the walk kept rather than read back
// from the walk. It measures the written string on purpose rather than calling
// the width function reportedWidth itself calls, so it checks the walk's
// charge against the form a report row is actually written in.
func escapedFileWidths(result walkResult, escape func(string) string) int {
	total := 0
	for _, f := range result.files {
		total += len(escape(f.relPath))
	}
	return total
}

// TestWalkChargesFilePathsAtTheRootsReportForm covers maxWalkedBytes charged
// at the ordinary form's width on a movie root and at the lookalike form's on
// a series root, over one tree named wholly in Cyrillic. See scenarios 48 and
// 49 in the file header.
//
// Cyrillic is the pad because the two forms part on it once nothing Latin
// stands beside it: the ordinary form leaves every letter raw, and the
// lookalike form spells each out at seven bytes (#533). "д" has no canonical
// decomposition, so nothing about the width turns on normalisation, and the
// fixture's directory labels and file counters are digits, which belong to no
// script, so no Latin letter makes the path mixed-script (see
// buildDeepTreeWith). The ".mp4" extension is left out of the script count
// (#504).
//
// Not parallel, for TestWalkChargesEscapedFilePaths' reason. The subtests
// share the tree, which neither walk changes.
func TestWalkChargesFilePathsAtTheRootsReportForm(t *testing.T) {
	const pad = "д"

	root := t.TempDir()
	prefix := buildDeepTreeWith(t, root, pad)

	first := deepFilePathWith(t, prefix, 0, pad, ".mp4")
	perLookalike := len(naming.EscapeLookalikePath(first))
	perOrdinary := len(naming.EscapeControlAndBidi(first))
	// The file the series walk stops on is the one whose lookalike charge takes
	// the total past the budget, so this many files is the smallest tree that
	// truncates a series root.
	overflowAt := maxWalkedBytes/perLookalike + 1

	if perOrdinary != len(first) {
		t.Fatalf("the ordinary form writes the fixture path %d bytes wide, not its own %d — "+
			"a Cyrillic name with nothing to escape is meant to be left raw", perOrdinary, len(first))
	}
	if perLookalike <= perOrdinary {
		t.Fatalf("the lookalike form writes the fixture path %d bytes wide, no wider than the "+
			"ordinary form's %d — every letter of a path wholly in Cyrillic is meant to be spelt "+
			"out (#533), and without that the two roots cannot be told apart", perLookalike, perOrdinary)
	}
	if entries := overflowAt + budgetDeepDepth + 1; entries >= maxWalkedFiles {
		t.Fatalf("crossing the %d-byte budget at %d lookalike bytes a path takes %d entries, past the "+
			"%d-entry budget — the entry count would stop the series walk first",
			maxWalkedBytes, perLookalike, entries, maxWalkedFiles)
	}
	// The falsifier, for the movie root: at the ordinary width the whole tree
	// spends under half the budget, so a movie walk that still truncates is
	// charging the lookalike width.
	if ordinary := overflowAt * perOrdinary; ordinary >= maxWalkedBytes/2 {
		t.Fatalf("%d files of %d ordinary bytes spend %d bytes, not under half the %d-byte budget — "+
			"a movie walk charged the ordinary width could cross it too, and the two charges would "+
			"not be told apart", overflowAt, perOrdinary, ordinary, maxWalkedBytes)
	}

	for i := range overflowAt {
		path := deepFilePathWith(t, prefix, i, pad, ".mp4")
		writeBudgetEntry(t, filepath.Join(root, filepath.FromSlash(path)))
	}

	t.Run("a movie root of Cyrillic names is charged at the ordinary width", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.files), and the number
		// of log records.
		s, lib, written := walkFixtureOf(t, root, library.TypeMovie)
		result := walk(t, s, lib)

		// The claim #547 exists for. A movie root writes no lookalike row, so
		// its report holds these paths at their raw width, under half the
		// budget; charging the lookalike width stops it at about a third of
		// maxWalkedFiles on a library of single-script names.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a movie root of %d files that spend %d bytes in "+
				"the ordinary form its report writes (%d in the lookalike form) against a %d-byte "+
				"budget — the walk is charging a movie root the lookalike width",
				overflowAt, overflowAt*perOrdinary, overflowAt*perLookalike, maxWalkedBytes)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none", len(got))
		}
		if len(result.files) != overflowAt {
			t.Errorf("the walk kept %d files, want %d — every .mp4 of the fixture",
				len(result.files), overflowAt)
		}
		if records := budgetLog(t, written); len(records) != 0 {
			t.Errorf("the walk wrote %d log records, want none — nothing ran out", len(records))
		}
	})

	t.Run("a series root of the same names is charged at the lookalike width", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, the number of
		// ReasonWalkTruncated findings, len(walkResult.files), and the
		// announcement's Cause and PathBytes.
		s, lib, written := walkFixtureOf(t, root, library.TypeSeries)
		result := walk(t, s, lib)

		// A series root's files can be lookalike claimants, so its report may
		// write any of them in the lookalike form, and the budget has to hold
		// that copy.
		if !result.truncated {
			t.Fatalf("walkResult.truncated = false over a series root of %d files charging %d lookalike "+
				"bytes against a %d-byte budget — the walk is charging a series root less than the "+
				"width its lookalike rows are written at", overflowAt, overflowAt*perLookalike, maxWalkedBytes)
		}
		if got := truncationFindings(result); len(got) != 1 {
			t.Errorf("the walk recorded %d truncation findings, want exactly 1", len(got))
		}
		if len(result.files) != overflowAt-1 {
			t.Errorf("the walk kept %d files, want %d — every file the budget affords, and not the one "+
				"whose charge crossed it", len(result.files), overflowAt-1)
		}

		record := announcement(t, written, lib.Path)
		if record.Cause != "bytes" {
			t.Errorf("the truncation reports cause %q, want %q", record.Cause, "bytes")
		}
		if record.PathBytes != overflowAt*perLookalike {
			t.Errorf("the truncation reports pathBytes=%d, want %d — each path charged at the lookalike "+
				"width, the tipping one included", record.PathBytes, overflowAt*perLookalike)
		}
	})
}

// escapedSkipWidths sums the width naming.EscapeLookalikePath writes each of
// result.skipped's paths at — what chargePruned charges them, the widest form
// a pruned row can be written in (#494). Like escapedFileWidths it measures the
// written string rather than calling naming.EscapedLookalikeWidth.
func escapedSkipWidths(result walkResult) int {
	total := 0
	for _, p := range result.skipped {
		total += len(naming.EscapeLookalikePath(p))
	}
	return total
}

// TestWalkChargesEscapedPrunedPaths covers maxPrunedBytes charged at the
// escaped width of control-character names, which both forms write alike. See
// scenario 46 in the file header.
//
// Not parallel, for TestWalkChargesSkippedSubtreePaths' reason: one fixture of
// tens of thousands of directories, mutated between the two walks.
func TestWalkChargesEscapedPrunedPaths(t *testing.T) {
	checkPrunedFloodAtEscapedWidth(t, "\x1F")
}

// TestWalkChargesLookalikeWidthOnPrunedPaths covers maxPrunedBytes charged at
// naming.EscapeLookalikePath's width rather than the ordinary form's. See
// scenario 47 in the file header.
//
// A tab is the pad because the two forms part on it: the ordinary form leaves
// it raw, so a walk charging that width charges these paths at their raw
// length and never comes near the sub-budget, while a pruned row drawing like
// a lookalike row is written with every tab spelled \u{9} (#494).
//
// Not parallel, for TestWalkChargesEscapedPrunedPaths' reason.
func TestWalkChargesLookalikeWidthOnPrunedPaths(t *testing.T) {
	checkPrunedFloodAtEscapedWidth(t, "\t")
}

// checkPrunedFloodAtEscapedWidth is scenarios 46 and 47: a skip flood padded
// with pad, built to cross maxPrunedBytes at naming.EscapeLookalikePath's
// width and to stay under half of it at its raw width, walked one child under
// that boundary and then once more at it. It skips t when the temporary
// directory leaves too little of PATH_MAX for pad to open that margin.
func checkPrunedFloodAtEscapedWidth(t *testing.T, pad string) {
	t.Helper()

	root := t.TempDir()
	tree := buildSkipFloodWith(t, root, pad)

	// The falsifier, for the pruned budget: raw, the whole flood is under half
	// of it, so prunedIncomplete only ever sets on a walk charging the escaped
	// width. Skipped rather than failed, the way buildSkipFloodWith's own room
	// check is: the segment length is whatever PATH_MAX leaves after the
	// temporary directory, and a long enough one shrinks the pad until the raw
	// and escaped widths sit too close for this scenario to tell apart — an
	// environment the fixture cannot be built in, not a claim that failed.
	if raw := tree.overflowAt * tree.rawPerSkip; raw >= maxPrunedBytes/2 {
		t.Skipf("%d skipped paths of %d raw bytes spend %d bytes, not under half the %d-byte "+
			"sub-budget — the temporary directory %q leaves too little room for a pad wide "+
			"enough to separate the raw charge from the escaped one",
			tree.overflowAt, tree.rawPerSkip, raw, maxPrunedBytes, root)
	}

	addSkipChildren(t, tree, 0, tree.overflowAt-1)

	t.Run("a flood of escaped skipped paths just under the sub-budget protects every one", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, walkResult.prunedIncomplete,
		// len(walkResult.skipped), and the sum of the skipped paths' escaped
		// widths.
		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.truncated {
			t.Errorf("walkResult.truncated = true — spending the pruned sub-budget never truncates")
		}
		if result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = true over skipped paths charging %d escaped "+
				"bytes against a sub-budget of %d", (tree.overflowAt-1)*tree.perSkip, maxPrunedBytes)
		}
		if len(result.skipped) != tree.overflowAt-1 {
			t.Fatalf("walkResult.skipped holds %d paths, want %d", len(result.skipped), tree.overflowAt-1)
		}
		if charged := escapedSkipWidths(result); charged != (tree.overflowAt-1)*tree.perSkip || charged > maxPrunedBytes {
			t.Errorf("the skipped paths are %d bytes escaped, want %d and at most %d",
				charged, (tree.overflowAt-1)*tree.perSkip, maxPrunedBytes)
		}
	})

	addSkipChildren(t, tree, tree.overflowAt-1, tree.overflowAt)

	t.Run("one escaped skipped path more spends the sub-budget its raw bytes never reach", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, walkResult.prunedIncomplete,
		// len(walkResult.skipped), the sum of the skipped paths' escaped widths,
		// and the pruned-budget record's Limit and PrunedBytes.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.truncated {
			t.Errorf("walkResult.truncated = true — spending the pruned sub-budget never truncates")
		}
		// The claim #493 exists for, on this budget: raw, these paths spend
		// under half of it, and a walk charging raw widths would protect every
		// one while dedupeFindings wrote escaped copies far past it. Under a
		// tab pad the ordinary escape's width is the raw width, so this is
		// also #494's claim: the charge is the lookalike form's.
		if !result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = false over %d skipped paths charging %d escaped "+
				"bytes (%d raw) against a %d-byte sub-budget — the walk is charging raw widths, or the "+
				"ordinary escape's, so a report whose pruned rows draw like a claimant's and are "+
				"written in the lookalike form can run far past the bound",
				tree.overflowAt, tree.overflowAt*tree.perSkip, tree.overflowAt*tree.rawPerSkip,
				maxPrunedBytes)
		}
		if len(result.skipped) != tree.overflowAt-1 {
			t.Errorf("walkResult.skipped holds %d paths, want %d — only those whose escaped charge "+
				"fit inside maxPrunedBytes", len(result.skipped), tree.overflowAt-1)
		}
		if charged := escapedSkipWidths(result); charged > maxPrunedBytes {
			t.Errorf("the skipped paths are %d bytes escaped, past the %d-byte sub-budget",
				charged, maxPrunedBytes)
		}

		var pruned []budgetLogRecord
		for _, record := range budgetLog(t, written) {
			if record.Message == prunedBudgetMessage {
				pruned = append(pruned, record)
			}
		}
		if len(pruned) != 1 {
			t.Fatalf("the walk logged the pruned-budget record %d times, want once", len(pruned))
		}
		if pruned[0].Limit != maxPrunedBytes {
			t.Errorf("the pruned-budget record reports a limit of %d, want %d", pruned[0].Limit, maxPrunedBytes)
		}
		if pruned[0].PrunedBytes != tree.overflowAt*tree.perSkip {
			t.Errorf("the pruned-budget record reports prunedBytes=%d, want %d — each skipped path "+
				"charged at its escaped width, the tipping one included",
				pruned[0].PrunedBytes, tree.overflowAt*tree.perSkip)
		}
	})
}
