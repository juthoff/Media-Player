// Tests for the two whole-root bounds walkRoot spends on one library root, for
// the depth bound and the interior-directory skip that shares its mechanism,
// and for the batched traversal that makes all of it enforceable: which
// entries cost a slot against maxWalkedFiles, which of their paths cost bytes
// against maxWalkedBytes, how deep the walk will hold directories open against
// maxWalkDepth, which entries cost nothing at all, and what the walk reports
// when a whole-root bound runs out or an interior directory is skipped.
//
// A fourth bound, maxWalkedIrregular, is walk_unix_internal_test.go's, and so
// is the exemption it pays for: a non-regular entry is classified, and counted
// there, before either of the two bounds here ever sees it. Staging one needs
// os.Symlink, so the claim cannot be made in an untagged file — but it is a
// claim about exactly these two budgets, which is why that file states it at
// each of their boundaries rather than against a tree of its own choosing.
// Like maxWalkDepth and unlike the two here, it never truncates a walk, so
// nothing below has to account for it: no fixture in this file holds an
// irregular entry at all, and every count here is a count of ordinary files
// and directories. That bound never truncating is not the same as a flood of
// irregular entries never truncating, though — each one still spends a slot of
// maxWalkedFiles after its own classification is decided, so a large enough
// flood ends the walk through the first budget below, which is that file's
// scenario 32 and a claim about this budget rather than about its own.
//
// Package scanner, not scanner_test, and for the reason status_internal_test.go
// and series_internal_test.go give about theirs. walkRoot, walkResult.truncated,
// walkResult.skipped, maxWalkedFiles and maxWalkDepth are all unexported, and
// from outside the package the bounds are reachable only through a full scan.
// status_test.go's scenario 9 does drive exactly that, because the end-to-end
// claim — the run completes, the removal pass is skipped, the report says so —
// is worth making against the real thing. What a scan cannot state is which
// kinds of entry the budget counts. Its fixture is one flat directory of
// ordinary files, so it would pass unchanged against a counter that still
// exempted directories from the budget, or hidden entries, or that descended
// into a hidden directory before counting anything inside it. Each of those is
// an unbounded tree the cap exists to stop, and each of them regresses
// silently.
//
// maxWalkDepth is not a third whole-root bound, and has not been since #57 and
// #235 landed together. An unreadable interior directory and an over-deep one
// get the same treatment: the one subtree is skipped, walkResult.skipped
// records its path, one finding names it, and the walk continues with the rest
// of the root — never a whole-root truncation, and never the abort a failure
// on the root itself still is. Scenarios 8-11 below cover that skip; the
// removal-pass side of it — that a skipped subtree's previously-indexed rows
// survive while everything else in the same root still reconciles — belongs to
// status_test.go, which is the layer that owns the index.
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
// TestWalkChargesSkippedSubtreePaths holds the shape neither of those two can
// reach: a root that spends maxPrunedBytes, the separate sub-budget skipped
// and hidden subtrees share, without the walk ever computing a single file's
// relative path. A skipped subtree's path is retained in walkResult.skipped
// for the rest of the run and handed to the removal pass afterwards, so it
// costs exactly what a file's path costs against its own budget — and a
// budget that charged only files would let a tree of nothing but skipped
// directories retain the same tens of megabytes without any of the walk's own
// counters ever seeing it. Unlike maxWalkedBytes, spending this one does not
// stop the walk (#239): past it, chargePruned simply stops granting further
// skips or hidden directories their protection, and the walk continues
// everywhere else exactly as if the bound did not exist. What it does owe the
// caller is a record that it happened — walkResult.prunedIncomplete, which
// scanRoot reads to skip the removal pass for the whole root rather than
// reconcile it against a skipped set that is silently missing part of what was
// pruned (#283). Each scenario below states that flag alongside the counts,
// since the counts alone cannot tell a walk that protected everything from one
// that quietly did not. The removal side of it is status_test.go's, which is
// the layer that owns the index. Its fixture is one
// chain as deep as the walk will go with a flood of children at the bottom,
// each of them one level too deep to open: one mkdir per skip, and a relative
// path made long by the sixty-three segments above it rather than by any
// single name, which is what keeps it to the fewest directories that can
// cross the bound at all. The same chain, flooded with dot-prefixed children
// instead, is what proves hidden directories spend the identical budget, and
// a chain flooded with both proves they share one budget rather than getting
// one each.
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
// that such a tree completes and that every entry at every level is reported
// exactly once. One directory past the bound is a different scenario now: the
// walk skips it and keeps going rather than stopping, so what that fixture
// proves is narrower and separate — that the one over-deep directory, and
// nothing else, is what gets left out.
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
// Scenarios, four on the entry budget, three on the byte budget spent on file
// paths, three plus two more on maxPrunedBytes — the separate sub-budget
// skipped and hidden subtrees share, added for #239, three of them on
// skipped-subtree paths and the other two on hidden directories alone and on
// the two sharing the one budget — eight on the depth bound and the
// interior-directory skip it shares its mechanism with, one on the batching
// underneath all of it, one table over the ways a walk can fail, and four on
// what walkResult.hiddenDirs records — #238's own evidence, which of a
// directory's dot-prefixed name, its depth, and its being a directory rather
// than a file decide whether it is recorded at all:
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
//  10. one directory past the depth limit is skipped rather than truncating the
//     walk — checks: walkResult.truncated (false), len(walkResult.skipped) and
//     its one path, len(walkResult.findings) and the reason and path of the
//     one of them, len(walkResult.files), len(walkResult.retained), and the
//     one log record's Level, library and limit
//  11. an unreadable interior directory is skipped rather than aborting the
//     root — checks: the error (nil), walkResult.truncated (false),
//     len(walkResult.skipped) and its one path, len(walkResult.findings) and
//     the reason and path of the one of them, that the files and findings from
//     everywhere else in the root still arrive, and the one log record's
//     Level, library and message
//  12. a walk cancelled several levels down closes every directory it held
//     open — checks: the number of descriptors this process holds open before
//     and after three walks cancelled partway into a chain, the error each of
//     them returned, and every field of the walkResult each returned
//  13. a directory's listing is read to its end across every batch boundary —
//     checks: len(walkResult.findings) and the number of distinct paths among
//     them for directories of readDirBatchSize-1, readDirBatchSize and
//     readDirBatchSize+1 entries, the reason each carries, the two non-ASCII
//     paths byte for byte, that an empty directory earns no finding,
//     walkResult.truncated, and every field of the result for an empty root
//  14. a walk that cannot finish returns nothing rather than part of a root —
//     checks, for each of four ways to fail: the error against errRootUnreadable
//     or context.Canceled, every field of the returned walkResult against the
//     zero value, the number of log records and the message they carry, and that
//     none of them renders the path that failed
//  16. several skipped subtrees of both causes are announced in one line —
//     checks: walkResult.truncated (false), walkResult.skipped as a sorted set,
//     the reason each of the four findings carries against the path it names,
//     len(walkResult.files), the number of log records, and the one record's
//     Level, library, Message, Skipped, Unreadable and TooDeep
//  17. a skipped subtree several levels down records its whole relative path
//     while its siblings are still walked — checks: walkResult.skipped and its
//     one path, the path the finding carries, the relPath of every walked file
//     as a sorted set, len(walkResult.findings), and walkResult.truncated
//  18. neither skip path leaks a directory handle — checks: the number of
//     descriptors this process holds open before and after five completed walks
//     over a root holding one unreadable subtree and one over-deep one, the
//     error each walk returned, and len(walkResult.skipped) for each
//  19. a flood of skipped subtrees just under the byte sub-budget is walked to
//     the end — checks: walkResult.truncated, walkResult.prunedIncomplete
//     (false), the absence of any ReasonWalkTruncated finding,
//     len(walkResult.skipped), len(walkResult.findings) and the reason each
//     carries, the number of log records and the one record's Message, Skipped,
//     Unreadable and TooDeep, and the tree's entry count against maxWalkedFiles
//  20. a flood of skipped subtrees past the byte sub-budget keeps walking but
//     stops individually protecting further skips — checks: walkResult.truncated
//     (false), walkResult.prunedIncomplete (true), the absence of any
//     ReasonWalkTruncated finding, len(walkResult.skipped),
//     len(walkResult.findings) and the reason each carries, the number of log
//     records and the two records' Message, Skipped, HiddenDirs, Unreadable and
//     TooDeep, that no record renders the root's own path, and the tree's entry
//     count against maxWalkedFiles
//  21. truncating deep in the tree still closes every directory it held open —
//     checks: the number of descriptors this process holds open before and
//     after three walks that truncate on an ordinary file's own maxWalkedBytes
//     charge at the deepest level the depth bound allows, and
//     walkResult.truncated for each
//  22. a dot-prefixed directory is recorded under its exact relative path, at
//     any depth — checks: walkResult.hiddenDirs against the exact set of two
//     paths the fixture holds, one a root child and one two levels down,
//     len(walkResult.files) and len(walkResult.findings)
//  23. a dot-prefixed file is not recorded as a hidden directory — checks:
//     walkResult.hiddenDirs (empty)
//  24. a root that is itself dot-named records nothing for itself — checks:
//     walkResult.hiddenDirs (empty) and len(walkResult.files)
//  25. a walk with no hidden directory leaves the map nil — checks:
//     walkResult.hiddenDirs (nil, not merely empty)
//
// Two further scenarios, added for #239 and deliberately left out of the
// numbered sequence above rather than renumbering it and every cross-reference
// into walk_unix_internal_test.go's own 26-32, sit between 20 and 21 in
// TestWalkChargesSkippedSubtreePaths: a flood of hidden directories alone past
// the byte sub-budget stops recording further ones the same way scenario 20's
// flood of skips does, checked the same way with HiddenDirs standing in for
// Skipped; and a flood mixing both kinds proves they share one sub-budget
// rather than one each, checked by asserting the combined total of
// walkResult.skipped and hiddenDirs against the sub-budget's boundary, and the
// one record's Skipped and HiddenDirs summing to that same total. Both check
// walkResult.prunedIncomplete alongside, for the reason scenarios 19 and 20 do:
// whichever source spends the budget, and whichever kind the tipping charge
// belonged to, what the rest of the root loses is identical (#283).
//
// One further scenario, added for #284 and sitting right after the two above
// rather than renumbering anything: the same skipped-subtree flood pushed
// thousands of children past the point that trips the sub-budget, rather than
// stopping one past it the way scenario 20 does. Every scenario above that
// budget only ever exercises chargePruned's spending call — the one that
// crosses maxPrunedBytes and logs — because none of them holds more than one
// entry past that boundary. This one is what exercises the early return ahead
// of it, prunedBudgetSpent's own guard, thousands of times over in one walk,
// and states the two things that guard promises: the WARN it logs still fires
// exactly once no matter how many further entries ask to spend an
// already-spent budget, and the prunedBytes the record reports is frozen at
// the moment it was spent rather than climbing with every entry pruned past
// that point — unlike TooDeep, which keeps counting every attempt regardless
// of chargePruned's own verdict, the same distinction scenario 20's own
// pruned-budget record already draws between Skipped and TooDeep.
//
// Scenario 15 and scenarios 26-32 are in walk_unix_internal_test.go, which
// needs os.Symlink and is build-tagged for it. Three of the seven later ones
// are stated against copies of the two fixtures below rather than against trees
// of their own, and deliberately: that a non-regular entry is never gated by
// either budget is only worth anything said at the exact entry, and the exact
// path byte, where spending one used to stop the walk. The last two build a
// fourth fixture of their own, at the same scale as the entry-budget tree here
// and flat rather than nested, because what they state is the other side of the
// same arithmetic: an irregular entry is exempt from being *gated* by
// maxWalkedFiles, never from spending it, so a root of nothing but irregular
// entries still truncates on this file's first budget — which is the only place
// that charge is observable at all.
//
// Scenarios 33 and 34 are in walk_root_confinement_unix_test.go, build-tagged
// for the same reason and separate from that file for a different one. Every
// scenario above and every scenario there is about an entry that already was
// what it is when its dirent was read; those two are about the interval after
// that, where an entry the walk classified as a directory is something else by
// the time the walk opens it. Nothing in this file has to account for them: they
// stage a root of a film and a handful of empty directories, spend no budget
// worth naming, and the outcome they most often produce is the interior-
// directory skip scenarios 11, 16 and 17 already state deterministically.
//
// Scenarios 44-49, the two byte budgets charged at a path's escaped width
// rather than its raw one (#493) — the pruned one at the lookalike form's
// width (#494), a file path at its root's report form (#547) — are in
// walk_escaped_unix_internal_test.go.
//
// One further scenario, added for #526 and left out of the numbered sequence
// for the same reason #239's two are, is not a walk at all but arithmetic over
// the walk's own constants: maxWalkedIrregular's entries, each at the longest
// relative path the walk can build and at the widest its report row can be
// written, fit inside the 112 MiB maxWalkedFiles' doc sums into its worst
// case — checks: maxWalkedIrregular times that ceiling times one raw copy plus
// six escaped ones, against the budget. It is TestWalkIrregularBoundFitsPathCeiling,
// at the end of this file, and it needs no fixture because every number in it
// is a constant.
//
// One more of the same kind, added for #547 and left out of the sequence for
// the same reason: a 300-byte path with no Latin letter outside its extension,
// the shape maxWalkedFiles' arithmetic assumes but spelt wholly in Cyrillic,
// charged at a movie root's width fits maxWalkedFiles of it inside
// maxWalkedBytes, while at a series root's width it is the lookalike form's
// and the budget holds roughly the 70,000 maxWalkedBytes' doc states —
// checks: maxWalkedFiles times reportedWidth for a movie root against
// maxWalkedBytes, reportedWidth for a series root against
// naming.EscapedLookalikeWidth, and maxWalkedBytes over that width against
// the documented figure. It is TestWalkSingleScriptMovieRootFitsFileBound,
// beside the #526 test, and needs no fixture for the same reason.
//
// Scenarios 3 and 7 are a set, and neither is worth much alone: a truncation
// that always blamed the entry count would pass 3 and fail 7, and it would
// send an operator counting files under a root whose file count was never the
// problem. Scenarios 10 and 11 are a different kind of pair — not two ways to
// report the same shape, but proof that two different causes (too deep, and
// unreadable) converge on the identical treatment: a subtree skipped, not the
// walk stopped. Scenario 16 is what those two cannot say between them: each of
// them holds exactly one skipped subtree, so both would pass unchanged against
// a walk that reported "1" for every count it aggregates and against one that
// still wrote a line per skip. A directory of many small unreadable or
// over-deep subdirectories is reachable by anyone who can write to the share,
// and one WARN record per subtree — up to maxWalkedFiles of them — would end
// up on the Home Assistant supervisor's log.
//
// Out of scope:
//   - Determinism on the byte bound. Scenario 4 makes that claim on the entry
//     budget, and both whole-root bounds stop the walk through one shared
//     closure, so a second copy of it would restate the mechanism rather than
//     test it. There is no equivalent claim to make about the depth bound or
//     the interior-directory skip, since neither one truncates the walk at
//     all — skipping one subtree is deterministic by construction, since it
//     never depends on what order the rest of the tree was visited in.
//   - A root that trips two whole-root budgets at once. There is one
//     truncated flag, one reason and one finding whichever bound fires, and
//     scenarios 2 and 6 assert that shape independently; which of them got
//     there first is the log's business, and that is scenarios 3 and 7.
//   - What a scan then does with a truncated walk, or with a walk that skipped
//     a subtree — the removal pass it skips or partially runs, the rows that
//     survive, the report it commits. status_test.go's scenario 9 drives the
//     truncated case end to end, and a scenario alongside it drives the
//     skipped-subtree case; both are where the exact count of what a walk
//     keeps past a cut is stated.
//   - That a dot-named *file* is skipped rather than reported. That is #50's
//     own claim and status_test.go's scenario 8 covers it end to end.
//     Scenario 22 does assert that a hidden *directory* is neither
//     descended into nor reported — the precondition walkResult.hiddenDirs
//     rests on — but only as part of proving what gets recorded, not as a
//     restatement of #50 for its own sake.
//   - A symbolic link, a device node or a named pipe under the root, and the
//     order the walk's classification asks its questions in.
//     substitution_unix_test.go owns those: they need syscall.Mkfifo and a full
//     scan. A symbolic link standing where the root itself should be is a
//     different claim and is scenario 15, in walk_unix_internal_test.go; what
//     the three whole-root bounds do and do not charge one is a third claim
//     again, and is scenarios 26-32 in that same file; and an entry that became
//     one only after its dirent was read is a fourth, and is scenarios 33 and
//     34 in walk_root_confinement_unix_test.go.
//   - The memory the depth bound saves. It is not observable from a Go test
//     without instrumenting the allocator; scenario 8 asserts the behaviour it
//     buys instead.
//   - entry.Info failing for a file the walk would index, which is the only way
//     walkResult.retained is ever written. Reproducing it means deleting a file
//     between the ReadDir that listed it and the Info that stats it — a race,
//     not a scenario. rescan_test.go covers the reason it produces end to end.
//   - relativeTo reporting a path outside the root, which walkRoot's own comment
//     records as unreachable: every path it builds is joined onto the root it
//     opened. Scenario 11's skipSubtree call shares that same fallback and the
//     same reasoning.
//   - (*os.File).ReadDir failing on the root's own handle after its Open
//     already succeeded. It is not reproducible portably, and it aborts the
//     whole root through the same branch, with the same message, as
//     scenario 14's unopenable root.
//   - (*os.File).ReadDir failing on an *interior* directory's handle after its
//     Open already succeeded — the branch walkResult.skipped's own doc calls
//     "the one exception", where a batch of the directory was processed before
//     the handle went bad. Reproducing it means revoking a permission or
//     dropping a mount between the open and the read, which is a race rather
//     than a scenario, and staging it would need a seam in walkRoot that
//     exists for no other reason than to be tested. What it does when it fires
//     is not left uncovered by that: it calls the same skipSubtree with the
//     same ReasonSubtreeUnreadable and lands in the same walkResult.skipped as
//     scenario 11's failed open, so its reason, its finding and its protection
//     of the subtree's rows are exactly what scenarios 11, 16 and 17 already
//     state. The one thing it does that no other skip site does is close and
//     pop a frame that is neither at EOF nor holding pending entries, and that
//     is the descriptor claim scenario 18 makes.
package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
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

// walkFixture builds a Scanner over a movie root, with the log it wrote
// available to read back. See walkFixtureOf.
func walkFixture(t *testing.T, root string) (*Scanner, library.Library, *bytes.Buffer) {
	t.Helper()

	return walkFixtureOf(t, root, library.TypeMovie)
}

// walkFixtureOf builds a Scanner over a root of the given kind, with the log
// it wrote available to read back. The kind decides which width reportedWidth
// charges each file path at (#547), so a scenario about that charge names it.
//
// The Scanner is a struct literal rather than the product of New, because
// walkRoot reads exactly two of its fields: the extension set and the logger.
// New would additionally demand an index and a prober that no scenario here
// would ever reach.
//
// The buffer needs no lock, unlike the recorder scanner_test.go shares: a scan
// logs from its own goroutine, but walkRoot is called directly here and writes
// on the test's own.
func walkFixtureOf(t *testing.T, root string, kind library.Type) (*Scanner, library.Library, *bytes.Buffer) {
	t.Helper()

	var written bytes.Buffer
	s := &Scanner{
		extensions: map[string]struct{}{".mp4": {}, ".m4v": {}},
		logger:     slog.New(slog.NewJSONHandler(&written, nil)),
	}
	lib := library.Library{
		ID:   "library-budget",
		Name: "Filme",
		Type: kind,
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
	// Cause is which of the two whole-root bounds ran out: "entries" or
	// "bytes". Never "depth" and never "irregular" — maxWalkDepth prunes the
	// one over-deep directory and maxWalkedIrregular stops reporting further
	// irregular entries, and neither stops the walk, so neither ever writes a
	// record of this shape at all.
	Cause string `json:"cause"`
	// Limit is the bound the walk said it had reached, in whichever unit Cause
	// names — or, on the aggregate line maxWalkedIrregular writes, that bound
	// itself, since a record with no Cause has only the one bound it can mean.
	Limit int `json:"limit"`
	// Visited is how many entries the walk had counted when it stopped, which is
	// always one more than the entry budget allows and is otherwise the only
	// number telling an operator whether a root that ran out of path bytes or
	// depth was large as well as deep.
	Visited int `json:"visited"`
	// PathBytes is how many bytes of relative path the walk had charged when it
	// stopped — each path at the width the root's report form writes it at:
	// naming.EscapeControlAndBidi's for a movie root, whose rows are never
	// lookalike rows, and naming.EscapeLookalikePath's for a series root, whose
	// can be (#493, #547; see reportedWidth). Either is the raw length unless
	// the path holds something that form escapes. Zero is a claim rather
	// than an absence on a root built out of nothing but directories and
	// symbolic links: neither shape is charged here, so anything above zero is
	// a byte billed to a budget that was never supposed to see it.
	PathBytes int `json:"pathBytes"`
	// Irregular is how many non-regular entries the walk classified. It rides
	// along on a truncation record as a diagnostic, the same way the two skip
	// counters do, and it is the subject of the separate aggregate line a walk
	// writes when maxWalkedIrregular itself is spent — which is not a
	// truncation and carries no cause or limit of the kind above.
	Irregular int `json:"irregular"`
	// Skipped is how many subtrees the walk pruned rather than aborting the
	// whole root for, carried on the aggregate record a walk with any skips
	// writes at its own end, and on chargePruned's own record once
	// maxPrunedBytes runs out — where it counts only the ones already
	// protected before that moment, not the one whose charge spent the
	// budget.
	Skipped int `json:"skipped"`
	// Unreadable is how many of those were an interior directory the walk
	// could not open or read.
	Unreadable int `json:"unreadable"`
	// TooDeep is how many were a directory the walk refused to descend into
	// for nesting past maxWalkDepth.
	TooDeep int `json:"tooDeep"`
	// PrunedBytes is how many bytes chargePruned had charged against
	// maxPrunedBytes when it logged — the skipped and hidden-directory
	// counterpart of PathBytes, carried only on chargePruned's own record, and
	// likewise charged at the widest width the report can write it at:
	// naming.EscapeLookalikePath's, since a pruned row drawing like a
	// lookalike row in the same report takes that form (#493, #494).
	PrunedBytes int `json:"prunedBytes"`
	// HiddenDirs is how many dot-prefixed directories chargePruned had
	// already granted protection when it logged, the hiddenDirs counterpart
	// of Skipped.
	HiddenDirs int `json:"hiddenDirs"`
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
// assertion library; six fields read more plainly here than the reflection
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
	if len(result.skipped) != 0 {
		t.Errorf("the failed walk skipped %v, want nothing — %s", result.skipped, why)
	}
	if len(result.hiddenDirs) != 0 {
		t.Errorf("the failed walk recorded %v hidden directories, want none — %s", result.hiddenDirs, why)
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

// deepName pads prefix out to budgetDeepNameLen bytes with "x". See
// deepNameWith.
func deepName(t *testing.T, prefix string) string {
	t.Helper()

	return deepNameWith(t, prefix, "x")
}

// deepNameWith pads prefix with as many whole copies of pad as fit inside
// budgetDeepNameLen bytes — exactly budgetDeepNameLen for a one-byte pad, and
// the largest multiple of pad's width that fits for a wider one, so a pad of
// a multi-byte rune is never split.
//
// Every name this produces for one prefix length and one pad is therefore
// exactly the same, both raw and as any escape writes it, which is what the
// byte-budget scenarios are built on rather than any ordering: one file of
// this fixture costs the same against maxWalkedBytes as any other, so the walk
// stops on the nth path it computes whichever file that turns out to be, and
// the counts hold without anything having to know which one it was.
func deepNameWith(t *testing.T, prefix, pad string) string {
	t.Helper()

	if len(prefix) > budgetDeepNameLen {
		t.Fatalf("the fixture name %q is already %d bytes, past the %d it is padded to",
			prefix, len(prefix), budgetDeepNameLen)
	}
	if pad == "" {
		t.Fatalf("the fixture name %q has no pad to fill it with", prefix)
	}
	return prefix + strings.Repeat(pad, (budgetDeepNameLen-len(prefix))/len(pad))
}

// buildDeepTree creates the nested directories the path-byte fixture hangs
// from, and returns the relative path prefix every file below them carries.
// See buildDeepTreeWith.
func buildDeepTree(t *testing.T, root string) string {
	t.Helper()

	return buildDeepTreeWith(t, root, "x")
}

// buildDeepTreeWith is buildDeepTree with every directory name built by
// deepNameWith: its level, then pad as far as it fits.
//
// The level is labelled in digits alone, never with a letter. A letter in the
// label would be one more script in every path the fixture writes: a Latin
// "d" beside a Cyrillic pad makes the path mixed-script, and the lookalike
// form then judges Cyrillic its dominant script and leaves the pad raw (#504),
// where a path wholly in Cyrillic has every letter spelled out (#533). Digits
// belong to no script, so the pad alone decides what the lookalike form
// escapes. Under a one-byte pad the label's one byte less is made up by one
// more copy of the pad, so those names stay exactly budgetDeepNameLen bytes.
func buildDeepTreeWith(t *testing.T, root, pad string) string {
	t.Helper()

	segments := make([]string, 0, budgetDeepDepth)
	for i := range budgetDeepDepth {
		segments = append(segments, deepNameWith(t, fmt.Sprintf("%d-", i), pad))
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
// the root. See deepFilePathWith.
func deepFilePath(t *testing.T, prefix string, n int) string {
	t.Helper()

	return deepFilePathWith(t, prefix, n, "x", ".txt")
}

// deepFilePathWith is where the nth file of a path-byte fixture built by
// buildDeepTreeWith lies, relative to the root: its counter, then pad as far
// as deepNameWith fits it, then ext. Zero-padded ahead of its padding so that
// every one of them is the same length, raw and escaped, which is what
// deepNameWith's own comment records. ext decides which list a walked file
// lands in — ".txt" is a finding, ".mp4" one of walkResult.files.
func deepFilePathWith(t *testing.T, prefix string, n int, pad, ext string) string {
	t.Helper()

	return prefix + "/" + deepNameWith(t, fmt.Sprintf("%08d-", n), pad) + ext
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

// budgetSkipPathMax is the longest absolute path the skipped-path fixture will
// risk writing, held well inside the 1,024 bytes of the strictest platform the
// server is built for — the same bound budgetDeepPathMax holds the byte-budget
// fixture to, and for the same reason.
const budgetSkipPathMax = 1_000

// prunedLogGuardExcess is how many children TestWalkChargesSkippedSubtreePaths
// adds past the point that trips maxPrunedBytes, for the one scenario that is
// about what happens after that point rather than at it. Thousands rather
// than a handful, because chargePruned's own early return — the branch that
// guard exists to prove exercised at all — is reached once per child past the
// boundary, and a handful of them would still pass against a build that
// forgot the guard and simply logged, or recomputed prunedBytes, every time.
const prunedLogGuardExcess = 5_000

// skipFlood is the fixture TestWalkChargesSkippedSubtreePaths walks, and,
// padded through buildSkipFloodWith, TestWalkChargesEscapedPrunedPaths and
// TestWalkChargesLookalikeWidthOnPrunedPaths: one chain
// of directories as deep as the walk will go, with as many children at the
// bottom of it as it takes to spend the byte budget on their paths alone.
//
// Every child sits one level past maxWalkDepth, so the walk refuses to open any
// of them and each becomes one skipped subtree costing exactly one mkdir. The
// bytes come from the sixty-three segments above them rather than from any
// single name: a child's own name cannot exceed the 255 bytes a filesystem
// allows one component, while the prefix it inherits is charged in full on
// every one of them. That is what keeps this fixture to tens of thousands of
// directories rather than the hundreds of thousands a flat tree of
// maximum-length names would need.
type skipFlood struct {
	// deepest is the absolute path of the directory the children are created
	// in — the last level the walk will descend into.
	deepest string
	// nameLen is how long every segment of the fixture is, chosen against
	// budgetSkipPathMax so that the paths are as long as the platform allows
	// and the fixture is therefore as small as it can be.
	nameLen int
	// counterDigits is how many decimal digits each segment's counter is
	// zero-padded to: nameLen itself for a fixture of nothing but digits, and
	// skipFloodCounterDigits for one with a pad behind its counter.
	counterDigits int
	// pad is what fills each segment past its counter — empty for a fixture
	// of nothing but digits.
	pad string
	// perSkip is what one skipped child charges against maxPrunedBytes: the
	// length of its whole relative path below the root as
	// naming.EscapeLookalikePath writes it — the wider of the two forms, and
	// the one a pruned row takes when it draws like a lookalike row in the
	// same report (#493, #494) — which is rawPerSkip itself for a path with
	// nothing to escape. Every child charges exactly this, which is what makes
	// the counts below independent of the order the walk meets them in.
	perSkip int
	// rawPerSkip is the length of one skipped child's relative path as it lies
	// on disk, before any escape.
	rawPerSkip int
	// overflowAt is how many children it takes to cross the byte budget, so
	// one fewer is the largest number that still walks to the end.
	overflowAt int
}

// buildSkipFlood digs the chain and works out how wide the bottom of it has to
// be, without creating any of the children yet.
//
// The name length is derived from the root's own length rather than fixed,
// because the whole fixture is sized by what PATH_MAX leaves once a temporary
// directory has taken its share: longer segments mean more bytes charged per
// skip and so fewer directories to create, and the shortest fixture that can
// state this boundary at all is worth the arithmetic. See buildSkipFloodWith.
func buildSkipFlood(t *testing.T, root string) skipFlood {
	t.Helper()

	return buildSkipFloodWith(t, root, "")
}

// skipFloodCounterDigits is how many digits a padded skip flood's counter
// takes ahead of its pad — enough for every child the pruned budget can
// charge, since a child charged at 672 bytes or more crosses maxPrunedBytes
// before its hundred-thousandth, and a padded child's whole escaped path of
// maxWalkDepth segments runs to hundreds at the shortest segments the fixture
// allows and to thousands under a realistic temporary directory. A fixture
// that ever needs a sixth digit trips skipFloodNameWith's panic rather than
// growing a later child past an earlier one.
const skipFloodCounterDigits = 5

// buildSkipFloodWith is buildSkipFlood with every segment — each chain
// directory and each child — written as a skipFloodCounterDigits-digit
// counter followed by as many whole copies of pad as fit nameLen. An empty
// pad is the original all-digit fixture, its counter as wide as the segment.
//
// perSkip is taken from a real child path through naming.EscapeLookalikePath,
// the width chargePruned charges (#494), rather than from arithmetic that could
// drift from what the fixture writes; rawPerSkip is the same path's own length.
func buildSkipFloodWith(t *testing.T, root, pad string) skipFlood {
	t.Helper()

	// A skipped child's relative path is maxWalkDepth segments joined by
	// maxWalkDepth-1 separators: the maxWalkDepth-1 chain directories below the
	// root, and the child itself. Its absolute path adds the root and one more
	// separator.
	nameLen := (budgetSkipPathMax - len(root) - 1 - (maxWalkDepth - 1)) / maxWalkDepth
	counterDigits := nameLen
	if pad != "" {
		counterDigits = skipFloodCounterDigits
	}
	if nameLen < 4 || nameLen < counterDigits+len(pad) {
		t.Skipf("this scenario needs paths of %d segments inside %d bytes, and the temporary "+
			"directory %q already spends %d of them — there is no room left to build the fixture in",
			maxWalkDepth, budgetSkipPathMax, root, len(root))
	}

	tree := skipFlood{
		deepest:       root,
		nameLen:       nameLen,
		counterDigits: counterDigits,
		pad:           pad,
	}
	segments := make([]string, 0, maxWalkDepth)
	for level := 1; level < maxWalkDepth; level++ {
		segments = append(segments, skipFloodNameWith(nameLen, counterDigits, level, pad))
	}
	firstChild := strings.Join(append(segments, skipFloodNameWith(nameLen, counterDigits, 0, pad)), "/")
	tree.rawPerSkip = len(firstChild)
	tree.perSkip = len(naming.EscapeLookalikePath(firstChild))
	// The child whose charge crosses maxPrunedBytes is the one this fixture is
	// built to isolate: this many children is the smallest number whose last
	// one is charged and then refused, and one fewer is the largest number
	// entirely protected — the same arithmetic TestWalkBudgetBoundsPathBytes
	// does for its files against maxWalkedBytes. maxPrunedBytes is defined
	// equal to maxWalkedBytes (walk.go), which is why sizing against either
	// name gives the same fixture today; naming the one this fixture actually
	// spends is what keeps that true if the two are ever given different
	// values.
	tree.overflowAt = maxPrunedBytes/tree.perSkip + 1

	// The claim that makes this fixture about the pruned-byte sub-budget
	// rather than the entry one. The chain, its children and the root itself
	// are all entries the walk counts, and a retuning that let the entry
	// bound fire first would leave every assertion below passing for the
	// wrong reason.
	if entries := tree.overflowAt + maxWalkDepth; entries >= maxWalkedFiles {
		t.Fatalf("crossing the %d-byte sub-budget at %d bytes a skipped path takes %d entries, "+
			"which is past the %d-entry budget — the entry count would stop this walk first and "+
			"the pruned-byte one would never be reached",
			maxPrunedBytes, tree.perSkip, entries, maxWalkedFiles)
	}

	for _, segment := range segments[:maxWalkDepth-1] {
		tree.deepest = filepath.Join(tree.deepest, segment)
	}
	if err := os.MkdirAll(tree.deepest, 0o755); err != nil {
		t.Fatalf("digging the chain of the skipped-path fixture: %v", err)
	}
	if longest := len(tree.deepest) + 1 + tree.nameLen; longest > budgetSkipPathMax {
		t.Fatalf("the fixture's longest absolute path would be %d bytes, past the %d it holds "+
			"itself to — the arithmetic above has drifted from what it builds", longest, budgetSkipPathMax)
	}
	return tree
}

// skipFloodName is the nth segment of the fixture, padded to exactly width
// bytes so that every skipped child's relative path is the same length. That
// sameness is what the scenarios rest on rather than any ordering: the walk
// stops on the nth path it charges whichever child that turns out to be.
// skipFloodName panics rather than silently growing past width once n needs
// more decimal digits than the padding allows — %0*d does not truncate, it
// widens — so a caller sizing a flood against a machine-dependent nameLen
// (t.TempDir's own path length shrinks it) fails loudly at the entry that
// would break every scenario's constant byte-cost-per-entry assumption,
// instead of producing a mysterious flaky byte-count mismatch (#285).
func skipFloodName(width, n int) string {
	return skipFloodNameWith(width, width, n, "")
}

// skipFloodNameWith is the nth segment of a padded flood: n zero-padded to
// counterDigits digits, then as many whole copies of pad as fit inside width
// bytes. For one width, counterDigits and pad every n gives a segment of the
// same length, raw and as any escape writes it, which is the sameness
// skipFloodName's own doc rests the scenarios on. It panics, for skipFloodName's
// reason, once n needs more digits than counterDigits allows.
func skipFloodNameWith(width, counterDigits, n int, pad string) string {
	if digits := len(fmt.Sprintf("%d", n)); digits > counterDigits {
		panic(fmt.Sprintf("skipFloodNameWith(width=%d, counterDigits=%d, n=%d): %d needs %d digits, "+
			"past the %d-digit counter this flood was sized for — a later entry would cost more "+
			"bytes than an earlier one", width, counterDigits, n, n, digits, counterDigits))
	}
	name := fmt.Sprintf("%0*d", counterDigits, n)
	if pad != "" {
		name += strings.Repeat(pad, (width-counterDigits)/len(pad))
	}
	return name
}

// addSkipChildren creates the children numbered [from, to) at the bottom of the
// chain. Each is a directory one level past maxWalkDepth, so the walk will
// refuse to open it and record it as skipped.
func addSkipChildren(t *testing.T, tree skipFlood, from, to int) {
	t.Helper()

	for i := from; i < to; i++ {
		name := skipFloodNameWith(tree.nameLen, tree.counterDigits, i, tree.pad)
		if err := os.Mkdir(filepath.Join(tree.deepest, name), 0o755); err != nil {
			t.Fatalf("creating child %d of the skipped-path fixture: %v", i, err)
		}
	}
}

// hiddenFloodName is the nth dot-prefixed sibling of skipFloodName, one byte
// narrower before the dot so that a hidden child's whole relative path costs
// exactly tree.perSkip — the same bytes a skipped child at the same depth
// costs — which is what lets a scenario mix the two and still reason about
// their combined total.
func hiddenFloodName(width, n int) string {
	return "." + skipFloodName(width-1, n)
}

// TestSkipFloodNameGuardsItsOwnPaddingWidth proves skipFloodName and
// hiddenFloodName fail loudly rather than silently growing past their
// padding once n needs one digit more than width allows, and that a
// same-width n one digit short of the boundary still formats normally. See
// #285.
func TestSkipFloodNameGuardsItsOwnPaddingWidth(t *testing.T) {
	t.Parallel()

	const width = 3

	if got := skipFloodName(width, 999); got != "999" {
		t.Errorf("skipFloodName(%d, 999) = %q, want %q — the largest n this width allows must still "+
			"format normally", width, got, "999")
	}

	assertPanics := func(t *testing.T, label string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic, want it to refuse silently growing past its padding", label)
			}
		}()
		f()
	}

	assertPanics(t, "skipFloodName(3, 1000)", func() { skipFloodName(width, 1000) })
	// hiddenFloodName's own budget is width-1 (the leading dot), so it hits
	// the same guard one digit earlier than skipFloodName does directly.
	assertPanics(t, "hiddenFloodName(3, 100)", func() { hiddenFloodName(width, 100) })
	if got := hiddenFloodName(width, 99); got != ".99" {
		t.Errorf("hiddenFloodName(%d, 99) = %q, want %q", width, got, ".99")
	}
}

// addHiddenFloodChildren creates the dot-prefixed children numbered [from,
// to) at the bottom of the chain — never opened or descended into, but still
// charged against maxPrunedBytes on the same rule a skipped child's path is.
func addHiddenFloodChildren(t *testing.T, tree skipFlood, from, to int) {
	t.Helper()

	for i := from; i < to; i++ {
		if err := os.Mkdir(filepath.Join(tree.deepest, hiddenFloodName(tree.nameLen, i)), 0o755); err != nil {
			t.Fatalf("creating hidden child %d of the skipped-path fixture: %v", i, err)
		}
	}
}

// TestWalkChargesSkippedSubtreePaths covers maxPrunedBytes, the sub-budget
// skipped and hidden subtrees share, separate from maxWalkedBytes and reached
// by paths ordinary file-path volume cannot: the paths of the subtrees the
// walk skipped, and of the hidden directories it pruned, both retained only
// as long as that budget allows. See the file header for the scenario list.
//
// Not parallel, and neither are the scenarios: they share one fixture of tens
// of thousands of directories and it is mutated between the first and the
// second, the same arrangement the two budget tests above use and for the same
// reason.
func TestWalkChargesSkippedSubtreePaths(t *testing.T) {
	root := t.TempDir()
	tree := buildSkipFlood(t, root)
	addSkipChildren(t, tree, 0, tree.overflowAt-1)

	t.Run("a flood of skipped subtrees just under the byte budget is walked to the end", func(t *testing.T) {
		// Attributes checked: walkResult.truncated,
		// walkResult.prunedIncomplete, the number of ReasonWalkTruncated
		// findings, len(walkResult.skipped), len(walkResult.findings) and the
		// reason each carries, the number of log records and the one record's
		// Message, Skipped, Unreadable and TooDeep.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The other half of the pair, and the one that keeps the charge from
		// being over-eager: a walk that charged a skipped path twice, or that
		// charged the chain's own directories as well, would stop here — on a
		// root whose skipped paths spend one byte less than the budget allows.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree whose skipped paths spend %d bytes "+
				"against a sub-budget of %d — the bound is what the walk will accumulate, so the "+
				"last path it can afford must still be recorded",
				(tree.overflowAt-1)*tree.perSkip, maxPrunedBytes)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — a root that fits is a "+
				"root the household must not be told was cut short", len(got))
		}
		// The flag scanRoot reads to decide whether the removal pass may run at
		// all (#283). A budget that never ran out has to leave it clear, or
		// every ordinary rescan of a library holding a handful of pruned
		// subtrees would quietly stop reconciling what has left the mount.
		if result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = true over a tree whose skipped paths spend %d "+
				"bytes against a sub-budget of %d — nothing was pruned unprotected here, so the "+
				"removal pass must still run for this root",
				(tree.overflowAt-1)*tree.perSkip, maxPrunedBytes)
		}

		if len(result.skipped) != tree.overflowAt-1 {
			t.Fatalf("walkResult.skipped holds %d paths, want %d — one per child at the bottom of "+
				"the chain, every one of them a level too deep to open",
				len(result.skipped), tree.overflowAt-1)
		}
		if len(result.findings) != tree.overflowAt-1 {
			t.Errorf("the walk recorded %d findings, want %d — one per skipped child and nothing "+
				"else, since this fixture holds no file at all",
				len(result.findings), tree.overflowAt-1)
		}
		for _, item := range result.findings {
			if item.reason != ReasonSubtreeTooDeep {
				t.Fatalf("the finding for %q reads %q, want %q — every child of this fixture is "+
					"refused for its depth", item.path, item.reason, ReasonSubtreeTooDeep)
			}
		}

		// One line for tens of thousands of skips, which is the whole reason
		// the counters exist: at one record per skipped subtree this fixture
		// alone would write eighty thousand WARN lines to the supervisor's log.
		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records over %d skipped subtrees, want exactly 1",
				len(records), tree.overflowAt-1)
		}
		if records[0].Message != skipMessage {
			t.Errorf("the walk logged %q, want the aggregate skip message", records[0].Message)
		}
		if records[0].Skipped != tree.overflowAt-1 ||
			records[0].TooDeep != tree.overflowAt-1 || records[0].Unreadable != 0 {
			t.Errorf("the record reports skipped=%d unreadable=%d tooDeep=%d, want %d/0/%d",
				records[0].Skipped, records[0].Unreadable, records[0].TooDeep,
				tree.overflowAt-1, tree.overflowAt-1)
		}
	})

	// One child more, and the skipped paths alone are over the byte bound while
	// the entry count is still nowhere near its own. Added between the
	// scenarios rather than built as a second tree, for the reason the two
	// budget fixtures above are: the pair is the assertion.
	addSkipChildren(t, tree, tree.overflowAt-1, tree.overflowAt)

	t.Run("a flood of skipped subtrees past the byte sub-budget keeps walking but stops individually protecting further skips", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false),
		// walkResult.prunedIncomplete (true), the absence of any
		// ReasonWalkTruncated finding, len(walkResult.skipped),
		// len(walkResult.findings) and the reason each carries, the number of
		// log records and the two records' Message, Skipped, HiddenDirs,
		// Unreadable and TooDeep, that no record renders the root's own path,
		// and the entries this walk visited against maxWalkedFiles.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		// The claim this whole fixture exists for, restated for #239: a flood
		// of skipped subtrees can spend the same tens of megabytes a flood of
		// long-named files can, but it must never take the rest of the root's
		// removeVanished protection down with it the way it used to.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree whose %d skipped paths only spend "+
				"maxPrunedBytes, never maxWalkedBytes itself — a flood of skipped subtrees must not "+
				"be able to disarm removeVanished for the whole root any more",
				tree.overflowAt)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d truncation findings, want none — spending the pruned-byte "+
				"sub-budget is not a truncation", len(got))
		}
		// What the walk owes scanRoot instead of a truncation (#283): the
		// tipping child and everything past it were pruned without earning a
		// place in result.skipped, so nothing downstream can tell which of them
		// they were. Recording that is the whole of how removal is kept from
		// reading a row under one of those prunes as gone — a walk that spent
		// this budget silently would leave the pre-#283 deletion in place with
		// every other assertion here still passing.
		if !result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = false after the sub-budget ran out on the %dth "+
				"of %d skipped children — the walk protected only %d of them, so it has to say so, "+
				"or removal reconciles the rest of the root against a skippedSet it cannot trust",
				tree.overflowAt, tree.overflowAt, len(result.skipped))
		}

		// A finding is only ever raised for a subtree this walk can also
		// protect: the tipping child's charge is billed and then refused, so
		// neither it nor anything past it earns a finding, keeping the report
		// bounded by the same budget that bounds result.skipped rather than
		// growing without limit on a flood this cheap to produce.
		if len(result.findings) != tree.overflowAt-1 {
			t.Errorf("the walk recorded %d findings, want %d — one per protected child, and none "+
				"for the one whose charge spent the sub-budget or anything past it",
				len(result.findings), tree.overflowAt-1)
		}
		for _, item := range result.findings {
			if item.reason != ReasonSubtreeTooDeep {
				t.Fatalf("the finding for %q reads %q, want %q — every child of this fixture is "+
					"refused for its depth", item.path, item.reason, ReasonSubtreeTooDeep)
			}
		}

		// Only what fits inside the sub-budget is protected — the entry that
		// tips it over is charged and then left out, the stricter boundary
		// chargePruned draws against the old truncate-based accounting.
		if len(result.skipped) != tree.overflowAt-1 {
			t.Errorf("walkResult.skipped holds %d paths, want %d — only the children whose charge "+
				"fit inside maxPrunedBytes", len(result.skipped), tree.overflowAt-1)
		}

		// Two records now, not one: chargePruned's own one-time line, and the
		// aggregate skip line at the end of the walk — reached this time
		// because the walk no longer exits through a truncating return.
		records := budgetLog(t, written)
		if len(records) != 2 {
			t.Fatalf("the walk wrote %d log records, want exactly 2 — chargePruned's own line and "+
				"the aggregate skip line, since spending the sub-budget no longer truncates the walk",
				len(records))
		}
		var pruned, aggregate *budgetLogRecord
		for i := range records {
			if strings.Contains(records[i].Raw, lib.Path) {
				t.Errorf("the log record %q renders the library root's own path — the configured "+
					"name is what identifies a root", records[i].Raw)
			}
			switch records[i].Message {
			case prunedBudgetMessage:
				pruned = &records[i]
			case skipMessage:
				aggregate = &records[i]
			}
		}
		if pruned == nil {
			t.Fatalf("no record carries the pruned-budget message %q", prunedBudgetMessage)
		}
		if aggregate == nil {
			t.Fatalf("no record carries the aggregate skip message %q", skipMessage)
		}

		if pruned.Library != lib.Name {
			t.Errorf("the pruned-budget record names the library %q, want %q", pruned.Library, lib.Name)
		}
		if pruned.Limit != maxPrunedBytes {
			t.Errorf("the pruned-budget record reports a limit of %d, want %d", pruned.Limit, maxPrunedBytes)
		}
		if pruned.PrunedBytes != tree.overflowAt*tree.perSkip {
			t.Errorf("the pruned-budget record reports prunedBytes=%d, want %d — every child's charge "+
				"counts toward the moment the budget ran out, including the one that spent it",
				pruned.PrunedBytes, tree.overflowAt*tree.perSkip)
		}
		// Skipped here is the count already protected before this charge —
		// tree.overflowAt-1 — while TooDeep counts every attempt so far,
		// including the one that just spent the budget. That gap between the
		// two is the new distinction this scenario exists to prove.
		if pruned.Skipped != tree.overflowAt-1 || pruned.HiddenDirs != 0 ||
			pruned.TooDeep != tree.overflowAt || pruned.Unreadable != 0 {
			t.Errorf("the pruned-budget record reports skipped=%d hiddenDirs=%d unreadable=%d "+
				"tooDeep=%d, want %d/0/0/%d", pruned.Skipped, pruned.HiddenDirs, pruned.Unreadable,
				pruned.TooDeep, tree.overflowAt-1, tree.overflowAt)
		}

		if aggregate.Skipped != tree.overflowAt-1 ||
			aggregate.TooDeep != tree.overflowAt || aggregate.Unreadable != 0 {
			t.Errorf("the aggregate record reports skipped=%d unreadable=%d tooDeep=%d, want "+
				"%d/0/%d — protected count against total attempted, the same distinction the "+
				"pruned-budget record makes", aggregate.Skipped, aggregate.Unreadable,
				aggregate.TooDeep, tree.overflowAt-1, tree.overflowAt)
		}

		// Stated as its own assertion because it is what separates this
		// scenario from the entry-budget one: had the walk stopped on count,
		// it would have taken maxWalkedFiles entries to do it.
		if visited := tree.overflowAt + maxWalkDepth; visited >= maxWalkedFiles {
			t.Errorf("the walk visited at most %d entries, which is not fewer than the %d-entry "+
				"budget — this root is supposed to be stopped by nothing at all, its entry count "+
				"never in question", visited, maxWalkedFiles)
		}
	})

	// Thousands more children past the point the sub-budget already ran out,
	// added between the scenarios the same way every mutation of this shared
	// tree is: this is the identical fixture pushed further past its own
	// boundary rather than a second tree built to state it, so that the next
	// scenario is a claim about what happens after the boundary rather than
	// about a differently-sized root.
	addSkipChildren(t, tree, tree.overflowAt, tree.overflowAt+prunedLogGuardExcess)

	t.Run("chargePruned's one-time WARN still fires exactly once thousands of entries past the boundary", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false),
		// walkResult.prunedIncomplete (true), len(walkResult.skipped), the
		// number of log records carrying the pruned-budget message and that
		// record's Library, Limit, PrunedBytes and Skipped, and the aggregate
		// skip record's TooDeep against every child this walk attempted.
		s, lib, written := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree whose skipped paths only spend " +
				"maxPrunedBytes, never maxWalkedBytes itself, however many thousands of children " +
				"past the sub-budget's own boundary it holds")
		}
		if !result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = false after %d children past the sub-budget's "+
				"own boundary — the guard scenario 20 already proves at one entry past it has to "+
				"hold just as well at a thousand", prunedLogGuardExcess)
		}

		// Frozen at the boundary, not growing with every further child the
		// walk still attempts to prune past it: chargePruned's own early
		// return — the guard prunedBudgetSpent exists for — never touches
		// prunedBytes again once it fires, which is the branch every earlier
		// scenario in this file stops one entry short of ever reaching more
		// than once.
		if len(result.skipped) != tree.overflowAt-1 {
			t.Errorf("walkResult.skipped holds %d paths, want %d — only the children whose charge "+
				"fit inside maxPrunedBytes, whatever this walk pruned past that point",
				len(result.skipped), tree.overflowAt-1)
		}

		var pruned []budgetLogRecord
		var aggregate *budgetLogRecord
		for _, record := range budgetLog(t, written) {
			r := record
			switch r.Message {
			case prunedBudgetMessage:
				pruned = append(pruned, r)
			case skipMessage:
				aggregate = &r
			}
		}
		// The whole claim: thousands of entries past the boundary each ask
		// chargePruned to spend a budget that is already spent, and every one
		// of those calls has to return without writing a second line — or an
		// operator's log fills with the same WARN thousands of times over for
		// one flood.
		if len(pruned) != 1 {
			t.Fatalf("the walk wrote %d records carrying the pruned-budget message, want exactly "+
				"1 — chargePruned logs once, on the call that spends the budget, and every one of "+
				"the %d further calls past it must return silently",
				len(pruned), prunedLogGuardExcess)
		}
		if pruned[0].Library != lib.Name {
			t.Errorf("the pruned-budget record names the library %q, want %q", pruned[0].Library, lib.Name)
		}
		if pruned[0].Limit != maxPrunedBytes {
			t.Errorf("the pruned-budget record reports a limit of %d, want %d", pruned[0].Limit, maxPrunedBytes)
		}
		// The frozen value itself: exactly what the tipping child's own charge
		// left behind, the same total scenario 20's own record already
		// states for this identical tree at that same boundary — unaffected
		// by everything created since.
		if pruned[0].PrunedBytes != tree.overflowAt*tree.perSkip {
			t.Errorf("the pruned-budget record reports prunedBytes=%d, want %d — the value chargePruned "+
				"logged once, at the moment it spent the budget, must stay exactly that however many "+
				"further entries ask to spend it again", pruned[0].PrunedBytes, tree.overflowAt*tree.perSkip)
		}
		if pruned[0].Skipped != tree.overflowAt-1 {
			t.Errorf("the pruned-budget record reports skipped=%d, want %d — protected count at the "+
				"moment the budget ran out, frozen the same way PrunedBytes is",
				pruned[0].Skipped, tree.overflowAt-1)
		}

		if aggregate == nil {
			t.Fatalf("no record carries the aggregate skip message %q", skipMessage)
		}
		// The counter that does keep climbing, on purpose: skipSubtree counts
		// every attempt regardless of chargePruned's own verdict (see its own
		// doc), so TooDeep is the whole width of this fixture rather than the
		// frozen boundary above — the distinction the guard's own doc draws
		// between what is protected and what was merely attempted.
		wantAttempts := tree.overflowAt + prunedLogGuardExcess
		if aggregate.TooDeep != wantAttempts {
			t.Errorf("the aggregate record reports tooDeep=%d, want %d — every child this walk met "+
				"past the depth bound is counted, whether or not chargePruned still had budget left "+
				"to protect it", aggregate.TooDeep, wantAttempts)
		}
		if aggregate.Skipped != tree.overflowAt-1 {
			t.Errorf("the aggregate record reports skipped=%d, want %d — only the children the "+
				"sub-budget actually protected", aggregate.Skipped, tree.overflowAt-1)
		}
	})

	t.Run("a flood of hidden directories past the byte sub-budget stops recording further ones", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false),
		// walkResult.prunedIncomplete (true), len(walkResult.findings) (zero —
		// a hidden directory never earns one), len(walkResult.hiddenDirs), the
		// number of log records and the one record's Message, HiddenDirs and
		// Skipped.
		hiddenRoot := t.TempDir()
		hiddenTree := buildSkipFlood(t, hiddenRoot)
		addHiddenFloodChildren(t, hiddenTree, 0, hiddenTree.overflowAt)

		s, lib, written := walkFixture(t, hiddenRoot)
		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a tree whose %d hidden directories only "+
				"spend maxPrunedBytes, never maxWalkedBytes itself", hiddenTree.overflowAt)
		}
		// The same #283 flag the skipped-subtree flood above raises, from the
		// other source that spends this budget: hiddenDirs is now silently
		// missing whichever directories were pruned past the point it ran out,
		// which is what stops scanRoot's dot-rename pass and its removal pass
		// from running against it.
		if !result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = false after a flood of %d hidden directories "+
				"spent the sub-budget on %d of them — a hidden directory charges this budget the "+
				"same as a skipped subtree does, so exhausting it has to be recorded the same way",
				hiddenTree.overflowAt, len(result.hiddenDirs))
		}
		if len(result.findings) != 0 {
			t.Errorf("the walk recorded %d findings, want 0 — a hidden directory is the one thing "+
				"this walk drops without a finding to show for it, whatever the sub-budget holds",
				len(result.findings))
		}
		if len(result.hiddenDirs) != hiddenTree.overflowAt-1 {
			t.Errorf("walkResult.hiddenDirs holds %d paths, want %d — only the children whose "+
				"charge fit inside maxPrunedBytes", len(result.hiddenDirs), hiddenTree.overflowAt-1)
		}

		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records, want exactly 1 — chargePruned's own line; "+
				"hidden directories never feed the aggregate skip line", len(records))
		}
		if records[0].Message != prunedBudgetMessage {
			t.Errorf("the walk logged %q, want %q", records[0].Message, prunedBudgetMessage)
		}
		if records[0].HiddenDirs != hiddenTree.overflowAt-1 || records[0].Skipped != 0 {
			t.Errorf("the record reports hiddenDirs=%d skipped=%d, want %d/0 — this flood is hidden "+
				"directories alone", records[0].HiddenDirs, records[0].Skipped, hiddenTree.overflowAt-1)
		}
	})

	t.Run("skipped subtrees and hidden directories share one byte sub-budget", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false),
		// walkResult.prunedIncomplete (true), the combined total of
		// len(walkResult.skipped) and len(walkResult.hiddenDirs), and that the
		// one log record's Skipped and HiddenDirs sum to that same total.
		//
		// Interleaved rather than grouped, so it is the combined total across
		// both sources — not either alone — that crosses the sub-budget. Which
		// specific entries land on which side of the cut is the filesystem's
		// business, the same caveat every other scenario here accepts, but the
		// combined count is not: every child costs the fixture's own perSkip
		// bytes regardless of which kind it is.
		sharedRoot := t.TempDir()
		sharedTree := buildSkipFlood(t, sharedRoot)
		half := sharedTree.overflowAt / 2
		addSkipChildren(t, sharedTree, 0, half)
		addHiddenFloodChildren(t, sharedTree, 0, sharedTree.overflowAt-half)

		s, lib, written := walkFixture(t, sharedRoot)
		result := walk(t, s, lib)

		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a flood that only spends the pruned-byte " +
				"sub-budget, never maxWalkedBytes itself")
		}

		// One budget means one flag: neither source spent it alone here, so a
		// build that raised this only from the branch it happened to be
		// charged on last would leave a mixed flood reconciling against a
		// partial skippedSet (#283).
		if !result.prunedIncomplete {
			t.Errorf("walkResult.prunedIncomplete = false after a flood of skipped subtrees and " +
				"hidden directories together spent the shared sub-budget — whichever kind the " +
				"tipping charge belonged to, what it costs the rest of the root is identical")
		}

		protected := len(result.skipped) + len(result.hiddenDirs)
		if protected != sharedTree.overflowAt-1 {
			t.Errorf("skipped+hiddenDirs together hold %d paths, want %d — the two sources share "+
				"one budget, so its boundary bounds their combined total, not either source alone",
				protected, sharedTree.overflowAt-1)
		}

		var pruned *budgetLogRecord
		for _, record := range budgetLog(t, written) {
			if record.Message == prunedBudgetMessage {
				r := record
				pruned = &r
			}
		}
		if pruned == nil {
			t.Fatalf("no record carries the pruned-budget message %q", prunedBudgetMessage)
		}
		if pruned.Skipped+pruned.HiddenDirs != protected {
			t.Errorf("the pruned-budget record reports skipped=%d hiddenDirs=%d, want them to sum "+
				"to the %d paths actually protected", pruned.Skipped, pruned.HiddenDirs, protected)
		}
	})

	t.Run("truncating deep in the tree still closes every directory it held open", func(t *testing.T) {
		// Attributes checked: the number of descriptors this process holds
		// open before and after three walks that truncate on an ordinary
		// file's own maxWalkedBytes charge while every level of a
		// maxWalkDepth-deep chain is still open.
		//
		// Skip and hidden-dir byte charges used to be able to reach this same
		// branch — see #239 — but chargePruned's own budget no longer stops
		// the walk, so this is now the only remaining path to it from deep in
		// the stack: an ordinary file's own maxWalkedBytes charge, at the
		// bottom of a chain rather than a shallow tree, so every ancestor is
		// still open when the truncating return fires.
		descRoot := t.TempDir()
		descTree := buildSkipFlood(t, descRoot)
		for i := range descTree.overflowAt {
			if err := os.WriteFile(filepath.Join(descTree.deepest, skipFloodName(descTree.nameLen, i)), nil, 0o644); err != nil {
				t.Fatalf("writing file %d of the descriptor fixture: %v", i, err)
			}
		}

		before := openDescriptors(t)

		const walks = 3
		for i := range walks {
			s, lib, _ := walkFixture(t, descRoot)
			result := walk(t, s, lib)
			// Stated per walk so that this scenario cannot pass by never
			// truncating — a fixture that stopped crossing the bound would
			// otherwise leave a descriptor count that trivially matches.
			if !result.truncated {
				t.Fatalf("walk %d of %d did not truncate — this scenario is only about the "+
					"descriptors the truncating return leaves behind", i+1, walks)
			}
		}

		if after := openDescriptors(t); after != before {
			t.Errorf("the process holds %d descriptors open after %d walks that truncated at "+
				"depth %d and %d before — the walk holds one open directory per level, and every "+
				"one of them has to be closed on the way out or the server runs out of "+
				"descriptors after enough scans", after, walks, maxWalkDepth, before)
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

// TestWalkRecordsHiddenDirectories covers walkResult.hiddenDirs — the
// evidence scanRoot's #238 dot-rename protection is built on. See the file
// header for the scenario list (22-25). Each scenario builds its own small
// tree directly rather than sharing one of this file's budget fixtures: what
// is under test here is which paths get recorded, not how many of them a
// bound will hold, and a handful of directories neither competes for inodes
// with the two-hundred-thousand-entry fixtures above nor holds enough
// descriptors open at once to matter to a process-wide count — unlike most
// of this file's tests, every scenario here is safely parallel.
func TestWalkRecordsHiddenDirectories(t *testing.T) {
	t.Parallel()

	t.Run("a dot-prefixed directory is recorded under its exact relative path, at any depth", func(t *testing.T) {
		// Attributes checked: walkResult.hiddenDirs against the exact set of
		// two paths the fixture holds, len(walkResult.files) and
		// len(walkResult.findings).
		t.Parallel()

		root := t.TempDir()
		writeWalkableFile(t, filepath.Join(root, "Other Title.mp4"))
		mustMkdirAll(t, filepath.Join(root, ".Bladerunner (1982)"))
		mustMkdirAll(t, filepath.Join(root, "Serien", "Dark"))
		writeWalkableFile(t, filepath.Join(root, "Serien", "Dark", "01.mp4"))
		mustMkdirAll(t, filepath.Join(root, "Serien", "Dark", ".Staffel 01"))

		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		want := map[string]struct{}{
			".Bladerunner (1982)":     {},
			"Serien/Dark/.Staffel 01": {},
		}
		if !maps.Equal(result.hiddenDirs, want) {
			t.Errorf("walkResult.hiddenDirs = %v, want %v — a dot-prefixed directory's own "+
				"relative path is what scanRoot's rename check looks up, at any depth, not "+
				"only the root's own children", result.hiddenDirs, want)
		}
		if len(result.files) != 2 {
			t.Errorf("the walk found %d files, want 2 — nothing under either hidden directory "+
				"was ever opened to look for one", len(result.files))
		}
		if len(result.findings) != 0 {
			t.Errorf("the walk recorded %d findings, want none — a hidden directory is pruned "+
				"in silence, the same as a hidden file", len(result.findings))
		}
	})

	t.Run("a dot-prefixed file is not recorded as a hidden directory", func(t *testing.T) {
		// Attributes checked: walkResult.hiddenDirs (empty).
		t.Parallel()

		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".Alien (1979)"), []byte("x"), 0o644); err != nil {
			t.Fatalf("writing the dot-prefixed file: %v", err)
		}
		writeWalkableFile(t, filepath.Join(root, "Other Title.mp4"))

		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if len(result.hiddenDirs) != 0 {
			t.Errorf("walkResult.hiddenDirs = %v, want none — a dot-prefixed file is not a "+
				"directory, and cannot stand in for one that was renamed", result.hiddenDirs)
		}
	})

	t.Run("a root that is itself dot-named records nothing for itself", func(t *testing.T) {
		// Attributes checked: walkResult.hiddenDirs (empty) and
		// len(walkResult.files).
		t.Parallel()

		root := filepath.Join(t.TempDir(), ".library")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("creating the dot-named root: %v", err)
		}
		writeWalkableFile(t, filepath.Join(root, "Other Title.mp4"))

		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if len(result.hiddenDirs) != 0 {
			t.Errorf("walkResult.hiddenDirs = %v, want none — the root's own name is exempt "+
				"from isHidden, and never reaches the branch that records one", result.hiddenDirs)
		}
		if len(result.files) != 1 {
			t.Errorf("the walk found %d files, want 1 — the root's own dot-name must not have "+
				"pruned it as if it were one of its own children", len(result.files))
		}
	})

	t.Run("a walk with no hidden directory leaves the map nil", func(t *testing.T) {
		// Attributes checked: walkResult.hiddenDirs (nil, not merely empty).
		t.Parallel()

		root := t.TempDir()
		writeWalkableFile(t, filepath.Join(root, "Other Title.mp4"))

		s, lib, _ := walkFixture(t, root)
		result := walk(t, s, lib)

		if result.hiddenDirs != nil {
			t.Errorf("walkResult.hiddenDirs = %v, want nil — the ordinary rescan, which is the "+
				"common case, must not allocate for a feature it never uses", result.hiddenDirs)
		}
	})
}

// mustMkdirAll creates a directory and every parent above it, failing the
// test on any error.
func mustMkdirAll(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("creating %q: %v", path, err)
	}
}

// TestWalkBoundsDirectoryDepth covers maxWalkDepth and the interior-directory
// skip it shares its mechanism with — the only bound that sees a chain of
// directories at all, and the only trigger for a skip that is not a whole-root
// failure. See the file header for the scenario list.
//
// Not parallel, and scenario 12 in particular cannot be: it counts the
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

	t.Run("one directory past the depth limit is skipped rather than truncating the walk", func(t *testing.T) {
		// Attributes checked: walkResult.truncated (false), len(walkResult.skipped)
		// with its one path, len(walkResult.findings) with the reason and path of
		// the one of them, len(walkResult.files), len(walkResult.retained), and
		// the one log record's Level, library and limit.
		s, lib, written := walkFixture(t, pastTheBound)
		result := walk(t, s, lib)

		// The claim #235 exists to make: one over-deep directory says nothing
		// about the rest of the root, so it no longer stops the walk the way
		// the two whole-root bounds do.
		if result.truncated {
			t.Fatalf("walkResult.truncated = true over a chain %d levels deep against a bound of "+
				"%d — an over-deep directory is skipped now, not a reason to give up on "+
				"everything after it", maxWalkDepth+1, maxWalkDepth)
		}
		if got := truncationFindings(result); len(got) != 0 {
			t.Errorf("the walk recorded %d ReasonWalkTruncated findings, want none — depth no "+
				"longer raises that reason at all", len(got))
		}

		// The chain this fixture builds has exactly one directory past the
		// bound and nothing else in the tree, so the skip is exact: one path,
		// one finding, naming that directory and nothing else.
		segments := make([]string, maxWalkDepth)
		for i := range maxWalkDepth {
			segments[i] = fmt.Sprintf("d%02d", i+1)
		}
		wantPath := strings.Join(segments, "/")

		if len(result.skipped) != 1 {
			t.Fatalf("walkResult.skipped holds %d paths, want exactly 1 — this fixture has one "+
				"directory past the bound and nothing else the walk could have skipped",
				len(result.skipped))
		}
		if result.skipped[0] != wantPath {
			t.Errorf("the skipped path = %q, want %q — the relative path of the one directory "+
				"the bound refused to open", result.skipped[0], wantPath)
		}
		if len(result.findings) != 1 {
			t.Fatalf("the walk recorded %d findings, want exactly 1 — this fixture holds no file "+
				"the walk can reach past the skip, so the entry naming it is the only thing to "+
				"report", len(result.findings))
		}
		if result.findings[0].reason != ReasonSubtreeTooDeep {
			t.Errorf("the finding reads %q, want %q", result.findings[0].reason, ReasonSubtreeTooDeep)
		}
		if result.findings[0].path != wantPath {
			t.Errorf("the finding's path = %q, want %q — the skipped directory's own relative "+
				"path, the same one walkResult.skipped carries", result.findings[0].path, wantPath)
		}
		// The file at the bottom of the too-deep directory. Nothing inside a
		// skipped subtree is walked, statted or reported.
		if len(result.files) != 0 {
			t.Errorf("the walk found %d files to index, want none — the only indexed file in this "+
				"fixture lies inside the directory the bound refused to open", len(result.files))
		}
		if len(result.retained) != 0 {
			t.Errorf("the walk retained %v, want nothing", result.retained)
		}

		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records, want exactly 1 aggregating the skip — one line "+
				"per skipped subtree would be the flood this design avoids", len(records))
		}
		record := records[0]
		if strings.Contains(record.Raw, lib.Path) {
			t.Errorf("the log record %q renders the library root's own path", record.Raw)
		}
		if record.Message != skipMessage {
			t.Errorf("the skip logged %q, want the aggregate skip message", record.Message)
		}
		if record.Level != "WARN" {
			t.Errorf("the skip was logged at %q, want WARN", record.Level)
		}
		if record.Library != lib.Name {
			t.Errorf("the skip names the library %q, want %q", record.Library, lib.Name)
		}
		if record.Skipped != 1 || record.Unreadable != 0 || record.TooDeep != 1 {
			t.Errorf("the skip reports skipped=%d unreadable=%d tooDeep=%d, want 1/0/1 — an operator "+
				"has to be able to tell this cause apart from an unreadable directory's own skip",
				record.Skipped, record.Unreadable, record.TooDeep)
		}
	})

	t.Run("an unreadable interior directory is skipped rather than aborting the root", func(t *testing.T) {
		// Attributes checked: the error (nil), walkResult.truncated (false),
		// len(walkResult.skipped) with its one path, len(walkResult.findings)
		// with the reason and path of the one of them, that the files and
		// findings from everywhere else in the root still arrive, and the one
		// log record's Level, library and message.
		writeIndexedFile := func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(depthMediaBody), 0o644); err != nil {
				t.Fatalf("writing %q: %v", filepath.Base(path), err)
			}
		}

		root := t.TempDir()
		writeIndexedFile(t, filepath.Join(root, "Casablanca (1942).mp4"))
		writeIndexedFile(t, filepath.Join(root, "Metropolis (1927).mp4"))
		closed := filepath.Join(root, "Serien")
		if err := os.Mkdir(closed, 0o755); err != nil {
			t.Fatalf("creating the subdirectory: %v", err)
		}
		writeIndexedFile(t, filepath.Join(closed, "Dark.mp4"))
		if err := os.Chmod(closed, 0o000); err != nil {
			t.Fatalf("making %q unreadable: %v", filepath.Base(closed), err)
		}
		t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })

		s, lib, written := walkFixture(t, root)
		result, err := s.walkRoot(t.Context(), lib)

		if err != nil {
			t.Fatalf("walkRoot() = %v, want nil — an interior directory failing to read is scoped "+
				"to that one subtree now, not a reason to abort the whole root", err)
		}
		if result.truncated {
			t.Errorf("walkResult.truncated = true, want false — an unreadable interior directory " +
				"is not a whole-root truncation")
		}
		if len(result.skipped) != 1 || result.skipped[0] != "Serien" {
			t.Fatalf("walkResult.skipped = %v, want [\"Serien\"] — the one directory the walk "+
				"could not open", result.skipped)
		}
		if len(result.findings) != 1 {
			t.Fatalf("the walk recorded %d findings, want exactly 1", len(result.findings))
		}
		if result.findings[0].reason != ReasonSubtreeUnreadable {
			t.Errorf("the finding reads %q, want %q", result.findings[0].reason, ReasonSubtreeUnreadable)
		}
		if result.findings[0].path != "Serien" {
			t.Errorf("the finding's path = %q, want %q", result.findings[0].path, "Serien")
		}
		// The rest of the root is not collateral damage: both top-level films
		// are still walked and indexed, exactly as if the unreadable
		// subdirectory were not there at all.
		if len(result.files) != 2 {
			t.Fatalf("the walk found %d files to index, want 2 — the two films alongside the "+
				"unreadable directory", len(result.files))
		}

		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records, want exactly 1", len(records))
		}
		record := records[0]
		if strings.Contains(record.Raw, root) {
			t.Errorf("the log record %q renders the library root's own path", record.Raw)
		}
		if record.Message != skipMessage {
			t.Errorf("the skip logged %q, want the aggregate skip message — an operator has to be "+
				"able to tell this apart from the root itself failing to read, which logs a "+
				"different message and aborts everything", record.Message)
		}
		if record.Level != "WARN" {
			t.Errorf("the skip was logged at %q, want WARN", record.Level)
		}
		if record.Library != lib.Name {
			t.Errorf("the skip names the library %q, want %q", record.Library, lib.Name)
		}
		if record.Skipped != 1 || record.Unreadable != 1 || record.TooDeep != 0 {
			t.Errorf("the skip reports skipped=%d unreadable=%d tooDeep=%d, want 1/1/0",
				record.Skipped, record.Unreadable, record.TooDeep)
		}
	})

	t.Run("a walk cancelled several levels down closes every directory it held open", func(t *testing.T) {
		// Attributes checked: the number of descriptors this process holds
		// open before and after three walks cancelled several levels into a
		// chain, the error each of them returned, and every field of the
		// walkResult each of them returned.
		//
		// The failure this rules out does not fail on its own: a walk that
		// abandons a stack of open directories on its way out leaks one
		// descriptor per level, and nothing goes wrong until some later scan
		// cannot open a file at all. What is under test here is the deferred
		// sweep specifically — the one thing that closes a stack the walk left
		// standing when it returned from the middle of the traversal, which
		// cancellation is the only portable way to arrange. The two skip paths
		// return no such stack and are scenario 18's claim, not this one's.
		before := openDescriptors(t)

		const (
			walks     = 3
			chainDeep = 20
		)
		for range walks {
			root := t.TempDir()
			dir := root
			for level := 1; level <= chainDeep; level++ {
				dir = filepath.Join(dir, fmt.Sprintf("c%02d", level))
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatalf("creating level %d of the cancellation fixture: %v", level, err)
				}
			}

			s, lib, _ := walkFixture(t, root)
			ctx := &countdownContext{Context: t.Context(), limit: chainDeep}
			result, err := s.walkRoot(ctx, lib)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("walkRoot() = %v, want an error matching context.Canceled — the fixture "+
					"is deep enough that the countdown must fire before the walk completes", err)
			}
			checkNothingWalked(t, result, "a cancelled walk is not a partial account of the root")
		}

		if after := openDescriptors(t); after != before {
			t.Errorf("the process holds %d descriptors open after %d cancelled walks and %d "+
				"before — a walk cancelled partway down holds one open directory per level, and "+
				"every one of them has to be closed on the way out or the server runs out of "+
				"descriptors after enough scans", after, walks, before)
		}
	})

	t.Run("several skipped subtrees of both causes are announced in one line", func(t *testing.T) {
		// Attributes checked: walkResult.truncated, walkResult.skipped as a
		// sorted set, the reason each finding carries against the path it
		// names, len(walkResult.files), the number of log records, and the one
		// record's Level, library, Message, Skipped, Unreadable and TooDeep.
		refuseAsRoot(t)

		// Four subtrees, two of each cause, in one root. Scenarios 10 and 11
		// each hold exactly one, so both of them pass unchanged against a walk
		// that hard-coded the counts it aggregates and against one that still
		// wrote a record per skip. Neither is a hypothetical: a directory of
		// many small unreadable or over-deep subdirectories costs whoever can
		// write to the share a few dozen calls, and the flood lands in the
		// supervisor's log.
		root := t.TempDir()
		writeWalkableFile(t, filepath.Join(root, "Casablanca (1942).mp4"))
		writeWalkableFile(t, filepath.Join(root, "Metropolis (1927).mp4"))

		for _, name := range []string{"Serien", "Musik"} {
			closed := filepath.Join(root, name)
			if err := os.Mkdir(closed, 0o755); err != nil {
				t.Fatalf("creating %q: %v", name, err)
			}
			writeWalkableFile(t, filepath.Join(closed, "Dark.mp4"))
			makeUnreadable(t, closed)
		}
		tiefA := buildOverDeepChain(t, root, "TiefA")
		tiefB := buildOverDeepChain(t, root, "TiefB")

		s, lib, written := walkFixture(t, root)
		result, err := s.walkRoot(t.Context(), lib)

		if err != nil {
			t.Fatalf("walkRoot() = %v, want nil — four skipped subtrees are four scoped skips, "+
				"never a reason to give up on the root that holds them", err)
		}
		if result.truncated {
			t.Error("walkResult.truncated = true, want false — no number of skipped subtrees is a " +
				"whole-root truncation, because none of them says anything about the rest of the root")
		}

		wantSkipped := []string{"Musik", "Serien", tiefA, tiefB}
		gotSkipped := slices.Clone(result.skipped)
		slices.Sort(gotSkipped)
		if !slices.Equal(gotSkipped, wantSkipped) {
			t.Fatalf("walkResult.skipped = %v, want %v — every skipped subtree has to be listed, "+
				"because removeVanished protects the previously-indexed rows below each of them by "+
				"prefix and a prefix that never arrived protects nothing",
				gotSkipped, wantSkipped)
		}

		// One finding per skipped subtree, each carrying the cause that
		// actually applied to it. A walk that reported one reason for both
		// causes would tell an operator to go looking at permissions under a
		// directory whose only problem was how deep it nested.
		wantReason := map[string]string{
			"Musik":  ReasonSubtreeUnreadable,
			"Serien": ReasonSubtreeUnreadable,
			tiefA:    ReasonSubtreeTooDeep,
			tiefB:    ReasonSubtreeTooDeep,
		}
		if len(result.findings) != len(wantReason) {
			t.Fatalf("the walk recorded %d findings, want %d — one per skipped subtree, and nothing "+
				"else in this fixture is unindexable", len(result.findings), len(wantReason))
		}
		for _, item := range result.findings {
			want, named := wantReason[item.path]
			if !named {
				t.Errorf("the walk recorded a finding for %q, which is not one of the four skipped "+
					"subtrees", item.path)
				continue
			}
			if item.reason != want {
				t.Errorf("the finding for %q reads %q, want %q", item.path, item.reason, want)
			}
		}

		// The rest of the root is not collateral damage, however many subtrees
		// were skipped: both top-level films are still walked and indexed.
		if len(result.files) != 2 {
			t.Errorf("the walk found %d files to index, want 2 — the films at the top of a root "+
				"holding four skipped subtrees are still the walk's to report", len(result.files))
		}

		records := budgetLog(t, written)
		if len(records) != 1 {
			t.Fatalf("the walk wrote %d log records over four skipped subtrees, want exactly 1 — "+
				"one line per skip is the flood the aggregate exists to avoid, and a root can hold "+
				"as many skips as it holds entries", len(records))
		}
		record := records[0]
		if strings.Contains(record.Raw, root) {
			t.Errorf("the log record %q renders the library root's own path", record.Raw)
		}
		if record.Message != skipMessage {
			t.Errorf("the skips logged %q, want %q", record.Message, skipMessage)
		}
		if record.Level != "WARN" {
			t.Errorf("the skips were logged at %q, want WARN — a library the walk could only "+
				"partly read is not ordinary progress", record.Level)
		}
		if record.Library != lib.Name {
			t.Errorf("the skips name the library %q, want %q", record.Library, lib.Name)
		}
		// The three counters are the whole of what an aggregate line can say
		// that a per-skip line said by existing, so a wrong one here is the
		// information the aggregation traded away and did not pay back.
		if record.Skipped != 4 || record.Unreadable != 2 || record.TooDeep != 2 {
			t.Errorf("the record reports skipped=%d unreadable=%d tooDeep=%d, want 4/2/2 — the "+
				"counts are all that is left of the four lines this replaced, and an operator "+
				"decides between a permission bit and a directory layout on them",
				record.Skipped, record.Unreadable, record.TooDeep)
		}
	})

	t.Run("a skipped subtree several levels down records its whole relative path", func(t *testing.T) {
		// Attributes checked: walkResult.skipped and its one path, the path
		// the one finding carries, the relPath of every walked file as a
		// sorted set, len(walkResult.findings), and walkResult.truncated.
		refuseAsRoot(t)

		// Scenarios 10 and 11 both skip a directory sitting at the top of the
		// root, where a base name and a relative path are the same string.
		// This one is three levels down, so they are not: what
		// removeVanished's prefix match consumes is a cleaned,
		// slash-separated, multi-segment relative path, and a skip that
		// recorded "Staffel 02" instead would protect nothing under
		// "Serien/Dark/Staffel 02" — or, worse on a root that holds one, every
		// season folder of that name under every series.
		root := t.TempDir()
		writeWalkableFile(t, filepath.Join(root, "Casablanca (1942).mp4"))
		for _, relPath := range []string{
			"Serien/Dark/Staffel 01/01 - Anfang.mp4",
			"Serien/Dark/Übersicht.mp4",
			"Serien/Babylon Berlin/01 - Auftakt.mp4",
			"Serien/Dark/Staffel 02/01 - Neu.mp4",
		} {
			path := filepath.Join(root, filepath.FromSlash(relPath))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("creating the directories above %q: %v", relPath, err)
			}
			writeWalkableFile(t, path)
		}
		const skippedPath = "Serien/Dark/Staffel 02"
		makeUnreadable(t, filepath.Join(root, filepath.FromSlash(skippedPath)))

		s, lib, _ := walkFixture(t, root)
		result, err := s.walkRoot(t.Context(), lib)

		if err != nil {
			t.Fatalf("walkRoot() = %v, want nil", err)
		}
		if result.truncated {
			t.Error("walkResult.truncated = true, want false")
		}
		if len(result.skipped) != 1 {
			t.Fatalf("walkResult.skipped = %v, want exactly one path", result.skipped)
		}
		if result.skipped[0] != skippedPath {
			t.Errorf("the skipped path = %q, want %q — the whole relative path below the root, "+
				"slash-separated, not the directory's own name: the removal pass matches this "+
				"against a row's RelativePath one path segment at a time",
				result.skipped[0], skippedPath)
		}
		if len(result.findings) != 1 {
			t.Fatalf("the walk recorded %d findings, want exactly 1 — every file in this fixture "+
				"carries an indexed extension, so the skip is the only thing to report",
				len(result.findings))
		}
		if result.findings[0].path != skippedPath {
			t.Errorf("the finding's path = %q, want %q — the report names the same path the "+
				"protection keys on, so the household can see which part of the library was left "+
				"as it was", result.findings[0].path, skippedPath)
		}
		if result.findings[0].reason != ReasonSubtreeUnreadable {
			t.Errorf("the finding reads %q, want %q", result.findings[0].reason, ReasonSubtreeUnreadable)
		}

		// The siblings at every level above and beside the skip: the film at
		// the root, the file lying directly in the series folder beside the
		// skipped season, the season beside it, and the other series
		// altogether. A skip that pruned any one of those would be scoping to
		// an ancestor rather than to the directory that failed.
		var walked []string
		for _, file := range result.files {
			walked = append(walked, file.relPath)
		}
		slices.Sort(walked)
		want := []string{
			"Casablanca (1942).mp4",
			"Serien/Babylon Berlin/01 - Auftakt.mp4",
			"Serien/Dark/Staffel 01/01 - Anfang.mp4",
			"Serien/Dark/Übersicht.mp4",
		}
		if !slices.Equal(walked, want) {
			t.Errorf("the walk found %v, want %v — one unreadable season folder prunes that season "+
				"and nothing else", walked, want)
		}
	})

	t.Run("neither skip path leaks a directory handle", func(t *testing.T) {
		// Attributes checked: the number of descriptors this process holds
		// open before and after five completed walks over a root holding one
		// unreadable subtree and one over-deep one, the error each walk
		// returned, and len(walkResult.skipped) for each.
		//
		// Separate from scenario 12, which cancels its walks and so proves the
		// deferred sweep rather than the skip paths. These walks run to their
		// own end, so the sweep has an empty stack by the time it runs and
		// every handle involved was closed by the traversal itself: an
		// over-deep directory is never opened at all, an unreadable one fails
		// its open, and the interior-ReadDir failure the file header puts out
		// of scope closes and pops a frame that is neither at EOF nor holding
		// pending entries — the one place in the walk where a frame leaves the
		// stack without either. Five walks rather than one, because a single
		// leaked handle per walk is invisible against a process's own
		// descriptor count until it repeats.
		refuseAsRoot(t)

		root := t.TempDir()
		writeWalkableFile(t, filepath.Join(root, "Casablanca (1942).mp4"))
		closed := filepath.Join(root, "Serien")
		if err := os.Mkdir(closed, 0o755); err != nil {
			t.Fatalf("creating the subdirectory: %v", err)
		}
		writeWalkableFile(t, filepath.Join(closed, "Dark.mp4"))
		makeUnreadable(t, closed)
		buildOverDeepChain(t, root, "Tief")

		// Taken after the fixture is on disk, so that nothing the build itself
		// opened is counted as the walk's.
		before := openDescriptors(t)

		const walks = 5
		for i := range walks {
			s, lib, _ := walkFixture(t, root)
			result, err := s.walkRoot(t.Context(), lib)
			if err != nil {
				t.Fatalf("walk %d of %d = %v, want nil", i+1, walks, err)
			}
			// Stated per walk so that this scenario cannot pass by never
			// reaching either skip path — a fixture that stopped being skippable
			// would otherwise leave a descriptor count that trivially matches.
			if len(result.skipped) != 2 {
				t.Fatalf("walk %d of %d skipped %v, want one unreadable subtree and one over-deep "+
					"one — this scenario is only about the descriptors those two paths cost",
					i+1, walks, result.skipped)
			}
		}

		if after := openDescriptors(t); after != before {
			t.Errorf("the process holds %d descriptors open after %d completed walks and %d "+
				"before — a skip that closed no handle leaks one per skipped subtree per scan, "+
				"and nothing goes wrong until some later scan cannot open a file at all",
				after, walks, before)
		}
	})
}

// skipMessage is the one line a walk writes when it pruned any subtree at all,
// however many it pruned and whichever causes they were.
const skipMessage = "one or more subtrees were skipped rather than walked in this scan"

// prunedBudgetMessage is the one line chargePruned writes the moment
// maxPrunedBytes runs out, whether a skipped subtree's path or a hidden
// directory's spent the byte that tipped it.
const prunedBudgetMessage = "a library root pruned more subtrees than this scan will individually protect"

// writeWalkableFile writes one small file with an extension walkFixture's
// Scanner indexes, so that a scenario can state which files a walk still
// reached.
//
// Non-empty for the reason depthMediaBody is: the size the walk reports is then
// a value only entry.Info could have produced.
func writeWalkableFile(t *testing.T, path string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(depthMediaBody), 0o644); err != nil {
		t.Fatalf("writing %q: %v", filepath.Base(path), err)
	}
}

// makeUnreadable takes every permission off a directory and gives them back
// when the test ends, so that the temporary tree can still be removed.
//
// Registered with t.Cleanup rather than deferred by the caller, because this
// returns long before the scenario does.
func makeUnreadable(t *testing.T, path string) {
	t.Helper()

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("making %q unreadable: %v", filepath.Base(path), err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// refuseAsRoot skips a scenario that stages an unreadable directory when the
// tests are running as the superuser, who can read a directory with no read bit
// and would therefore see the walk succeed where a household's server would not.
func refuseAsRoot(t *testing.T) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("skipping: running as root, which can read a directory with no read bit")
	}
}

// buildOverDeepChain writes a chain of directories below top that reaches one
// level past maxWalkDepth, and returns the relative path of the one directory
// the walk will refuse to open.
//
// A directory's depth is one for the root plus one per segment of its relative
// path, so the first directory whose relative path holds maxWalkDepth segments
// is the first the walk will not descend into. Everything above it is walked
// normally, which is what makes this usable as one skipped subtree among others
// in a root that is otherwise perfectly ordinary — unlike buildDepthOverflow,
// which builds a whole root out of nothing but the chain.
func buildOverDeepChain(t *testing.T, root, top string) string {
	t.Helper()

	segments := []string{top}
	for len(segments) < maxWalkDepth {
		segments = append(segments, fmt.Sprintf("d%02d", len(segments)))
	}
	relPath := strings.Join(segments, "/")
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(relPath)), 0o755); err != nil {
		t.Fatalf("creating the over-deep chain below %q: %v", top, err)
	}
	return relPath
}

// countdownContext cancels itself once its Err method has been called more
// than limit times, so a test can force a walk, or the removal pass's loop, to
// stop at a deterministic point without depending on timing. Every other method
// delegates to the embedded Context, so only code that polls Err sees the
// cancellation; Done never closes on its account. It fits only a loop that
// makes no database query between polls: database/sql's per-query watcher
// goroutine reads Err as well, which would both move the cut and race on
// calls, so reconcileSeries' folder loop is driven by syncCountdownContext
// instead (#511).
type countdownContext struct {
	// Context supplies Done, Deadline and Value, and the error Err reports
	// until the countdown runs out.
	context.Context
	// calls is how many times Err has been called so far.
	calls int
	// limit is how many calls to Err still report the embedded Context's own
	// state; the next one, and every one after it, reports context.Canceled.
	limit int
}

// Err counts the call and reports context.Canceled once calls passes limit,
// the embedded Context's own error until then. It mutates c without
// synchronization, so it is safe only while one goroutine at a time calls it.
func (c *countdownContext) Err() error {
	c.calls++
	if c.calls > c.limit {
		return context.Canceled
	}
	return c.Context.Err()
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

// batchSeasonFiles are the episodes batchSeasonDir holds, named past ASCII for
// the reason its own doc gives.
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

// TestWalkAbandonsTheRootRatherThanReportingPartOfIt covers every way the root
// itself can fail the whole walk. See scenario 14 in the file header. An
// interior directory failing the same way is a different claim now, covered by
// scenario 11 in TestWalkBoundsDirectoryDepth: only the root's own failure
// still aborts everything.
//
// Table-driven because the claim is the same for all of them and it is the
// claim that matters: whatever went wrong, the caller gets an error and the
// zero walkResult, never a partial account of the root. A walk that returned
// what it had managed to collect would be indistinguishable from a walk over a
// library somebody had emptied, and the removal pass would then delete every
// title below the point it failed at.
//
// Not parallel: one of the cases chmods a directory to nothing, and t.TempDir's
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

// The terms of the irregular-entry byte ceiling. Each of them is a fact this
// package has no constant for — two belong to the filesystem and to
// internal/naming, the third to a figure maxWalkedFiles' doc states only in
// prose — so they are restated here, once, with where each comes from.
const (
	// nameMax is the longest single path component the walk can ever be handed:
	// NAME_MAX, 255 bytes on every filesystem the server targets.
	// storage/open_failures_test.go sizes its own worst case on the same
	// assumption.
	nameMax = 255
	// escapeGrowth is the most naming.EscapeControlAndBidi's doc promises any
	// one byte of a path can grow by once it is written into a report row —
	// and naming.EscapeLookalikePath's, the other form a row can take, promises
	// no more. internal/naming exports no constant for it, so the number is
	// taken from that prose.
	escapeGrowth = 6
	// irregularPathBudget is the share of worst-case path bytes maxWalkedFiles'
	// doc assigns to maxWalkedIrregular's entries, raw and escaped together:
	// 112 MiB of the 368 MiB it sums across the three byte-bearing bounds.
	irregularPathBudget = 112 << 20
)

// TestWalkIrregularBoundFitsPathCeiling holds maxWalkedIrregular to the byte
// figure its own doc claims for it (#526).
//
// That doc argues the count transitively bounds the bytes irregular entries
// cost — each one retained raw in result.findings and written again, escaped,
// into the stored report — and puts the total at 112 MiB, the share
// maxWalkedFiles' doc then sums into its 368 MiB worst case. The argument was
// first made from a path of roughly 4 KB, PATH_MAX, on the assumption that no
// path the walk holds can be longer than the kernel would accept whole. Nothing
// guarantees that, though: relPath is built by concatenation, and *os.Root,
// which openDirInRoot opens through, promises containment but not that a
// kernel path-length limit applies to the whole name. What does cap a relative
// path is the walk's own bounds. maxWalkDepth counts the root as depth 1, so the deepest directory the
// walk will hold open is maxWalkDepth-1 levels below the root, and an entry
// inside it has maxWalkDepth components of at most nameMax bytes each, joined
// by maxWalkDepth-1 separators — 16,383 bytes at today's values, four times
// the figure the doc first reasoned from, which is why the count came down
// from 4,096 to 1,024.
//
// No fixture, and deliberately: a tree of maxWalkedIrregular links each named
// out to that ceiling would take minutes to build and prove nothing the
// multiplication does not. The claim is about constants, so it is checked
// against them, and it fails the moment either bound is retuned without the
// other. irregularPathBudget is a copy of the 112 MiB maxWalkedFiles' doc
// states in prose, so that figure and this constant are kept in step by hand:
// editing the doc alone cannot fail this test.
func TestWalkIrregularBoundFitsPathCeiling(t *testing.T) {
	// Attributes checked: maxWalkedIrregular × the walk's relative-path ceiling
	// × (1 + escapeGrowth) against irregularPathBudget.
	ceiling := maxWalkDepth*nameMax + (maxWalkDepth - 1)
	cost := maxWalkedIrregular * ceiling * (1 + escapeGrowth)

	// The fit is tight at today's values — 117,433,344 of 117,440,512 bytes — so
	// raising maxWalkDepth by even one level fails here unless the count drops.
	if cost > irregularPathBudget {
		t.Errorf("maxWalkedIrregular's entries can cost %d bytes, raw and escaped, against the %d "+
			"maxWalkedFiles' doc budgets for them — %d entries at a %d-byte relative-path ceiling "+
			"(maxWalkDepth = %d components of up to %d bytes, %d separators), each held once raw "+
			"and written once at up to %d times its width. PATH_MAX is not relied on to bound "+
			"these paths; either the count comes down or the "+
			"budget, and the 368 MiB it is summed into, goes up",
			cost, irregularPathBudget, maxWalkedIrregular, ceiling,
			maxWalkDepth, nameMax, maxWalkDepth-1, escapeGrowth)
	}
}

// The terms of the single-script file-path arithmetic (#547). Like the terms
// above, each restates a figure walk.go's docs give only in prose.
const (
	// assumedPathLen is the path length maxWalkedFiles' doc prices every
	// entry at, and the length the single-script path below is built to.
	assumedPathLen = 300
	// singleScriptSeriesFiles is how many files of that length, spelt wholly
	// in a script that may not stand beside Latin, maxWalkedBytes' doc says a
	// series root holds before it truncates: "roughly 70,000".
	singleScriptSeriesFiles = 70_000
	// singleScriptSeriesSlack is how far the computed count may sit from
	// singleScriptSeriesFiles and still be what the doc calls roughly that:
	// the doc's own "about 130 letters" and "about 950 bytes" are rounded too.
	singleScriptSeriesSlack = 10_000
)

// TestWalkSingleScriptMovieRootFitsFileBound holds reportedWidth to the two
// figures maxWalkedBytes' doc states for a library named wholly in Cyrillic
// (#547).
//
// Since #533 the lookalike form spells out every letter of a path with no
// letter of a script that may stand beside Latin, so a 300-byte Cyrillic path
// of about 130 letters is written about 950 bytes wide. That width is the
// honest charge for a series root, whose files can be lookalike claimants,
// and the doc puts its cost at roughly 70,000 files under the budget. A movie
// root writes no lookalike row, so its files are reported in the ordinary
// form, which leaves Cyrillic raw; charging them at the lookalike width
// anyway would truncate a Cyrillic film library at that same 70,000 rather
// than at maxWalkedFiles' 200,000, with nothing in its report ever as wide as
// it was billed.
//
// No fixture, for the reason TestWalkIrregularBoundFitsPathCeiling has none:
// a tree of 200,000 files proves nothing the multiplication does not. The
// path is built in code from Cyrillic letters with no canonical
// decomposition, digits, separators and dashes, ending in ".mp4", which the
// script rule leaves out of the count (#504), so no Latin letter decides its
// dominant script. singleScriptSeriesFiles is a copy of the doc's figure,
// kept in step by hand as irregularPathBudget is.
func TestWalkSingleScriptMovieRootFitsFileBound(t *testing.T) {
	// Attributes checked: len of the built path; that EscapeLookalikePath
	// changes it; maxWalkedFiles × reportedWidth(p, TypeMovie) against
	// maxWalkedBytes; reportedWidth(p, TypeSeries) against
	// naming.EscapedLookalikeWidth(p); and maxWalkedBytes over that width
	// against singleScriptSeriesFiles ± singleScriptSeriesSlack.
	//
	// д, ф and л are two bytes each and stay one rune under NFD, unlike й or ё,
	// so nothing about the path's width turns on normalisation.
	letters := strings.Repeat("дфл", 14)
	head := letters + "/1989-" + letters + "/" + letters + "-"
	p := head + strings.Repeat("7", assumedPathLen-len(head)-len(".mp4")) + ".mp4"

	if len(p) != assumedPathLen {
		t.Fatalf("the single-script path is %d bytes, want %d — the arithmetic below is about "+
			"maxWalkedFiles' assumed path length", len(p), assumedPathLen)
	}
	if naming.EscapeLookalikePath(p) == p {
		t.Fatalf("naming.EscapeLookalikePath(%q) leaves the path as it is — the fixture is meant to "+
			"be one whose lookalike form spells every letter out (#533), and this one is not", p)
	}

	if movie := reportedWidth(p, library.TypeMovie); maxWalkedFiles*movie > maxWalkedBytes {
		t.Errorf("reportedWidth(p, TypeMovie) = %d bytes for a %d-byte Cyrillic path, so %d files cost "+
			"%d bytes against the %d-byte maxWalkedBytes — a movie root never writes a lookalike row, "+
			"so charging it the lookalike width truncates a Cyrillic film library after %d files "+
			"rather than maxWalkedFiles' %d",
			movie, len(p), maxWalkedFiles, maxWalkedFiles*movie, maxWalkedBytes,
			maxWalkedBytes/movie, maxWalkedFiles)
	}

	series := reportedWidth(p, library.TypeSeries)
	if want := naming.EscapedLookalikeWidth(p); series != want {
		t.Fatalf("reportedWidth(p, TypeSeries) = %d, want naming.EscapedLookalikeWidth's %d — a series "+
			"root's files can be lookalike claimants, and their rows are written that wide", series, want)
	}
	// The lookalike width of a 300-byte path is at least 300, so with the check
	// above passed the division below cannot be by zero.
	files := maxWalkedBytes / series
	if files < singleScriptSeriesFiles-singleScriptSeriesSlack || files > singleScriptSeriesFiles+singleScriptSeriesSlack {
		t.Errorf("a series root of %d-byte Cyrillic paths charged %d bytes each holds %d files under "+
			"maxWalkedBytes, not the roughly %d its doc states — either the doc's figure or the "+
			"lookalike width has moved", len(p), series, files, singleScriptSeriesFiles)
	}
}
