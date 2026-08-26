package scanner

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/naming"
)

// walkedFile is one file the walk found and could stat: where it is, and the
// pair that decides whether it needs probing again.
type walkedFile struct {
	// relPath is the file's path below the root, cleaned and slash-separated.
	// It is the natural key media_file is stored under, so it has to be the
	// same string on every platform the server is built for.
	relPath string
	// size is the file's length in bytes, as stat reported it.
	size int64
	// modTime is the modification time stat reported. It decides nothing on its
	// own: change detection compares it and size as a pair, because neither is
	// trustworthy alone across SMB.
	modTime time.Time
}

// walkResult is everything one root's walk learned.
//
// A walk that failed returns the zero value instead, so every field here
// describes a walk that ran to its own end — truncated or not.
type walkResult struct {
	// files are the entries with an indexed extension that could be statted.
	files []walkedFile
	// retained are paths the walk saw but could not use — an unreadable entry,
	// mostly. They are not indexed, and they are deliberately still counted as
	// present, so that the removal pass does not delete the index entry of a
	// file that is plainly still on the mount.
	retained []string
	// findings are the paths that could not be placed, with their reasons. An
	// entry carries no path when no single file is responsible for it — the
	// walk's own truncation, and a path that turned out not to be below the
	// root at all.
	findings []finding
	// truncated is whether any of the walk's three bounds cut it short —
	// maxWalkedFiles on how many entries it visits, maxWalkedBytes on how many
	// path bytes those entries spend, maxWalkDepth on how far down it will
	// descend. Which one tripped is deliberately not recorded: all three raise
	// the same single ReasonWalkTruncated finding and have exactly the
	// consequences below, so nothing downstream has cause to distinguish them.
	// The warning logged at the moment of the cut names the cause and carries
	// both counters, and is where an operator tells them apart.
	//
	// It is what stops a partial walk from being read as a complete account of
	// the root, and scanRoot consults it twice rather than once: it skips the
	// removal pass, so that nothing past the cut is read as gone from the
	// mount, and it suppresses the empty-root refusal, because a root that
	// spent its whole budget before reaching an indexed file reports no files
	// seen while being nothing like empty.
	//
	// Not the same flag as Status's Report.Truncated, which is the report's own
	// cap on how many entries it will carry. The two are independent: a root
	// whose walk stopped here but whose findings all fit reports Truncated false,
	// with the single ReasonWalkTruncated entry as the only sign of the cut.
	truncated bool
}

// maxWalkedFiles bounds how many entries one root's walk will visit — files,
// directories and findings alike — before it stops.
//
// A walkedFile is a string header plus an int64 and a time.Time, on the order
// of 50 bytes of struct alone; a finding or a retained path is close to just
// its own path bytes. At a generous 300 bytes per entry to cover a household's
// real filenames, 200,000 entries is around 60 MB — a rounding error against
// the roughly 1 GB this server has to work with on the Pi it targets, with
// room left for the rest of the process: ffprobe children forked concurrently,
// the HTTP server, SQLite. The number is chosen to be nowhere near a real
// deployment's file count rather than measured against one — 200,000 files
// under a single library root is not a plausible household library on this
// hardware to begin with — the same "provisional, reasoned rather than
// measured" treatment ProbeMemoryLimit documents for the same reason.
//
// Two things qualify that arithmetic, in opposite directions. It is a ceiling
// on what this cap itself accumulates, since the count below includes entries
// the walk retains nothing at all for — a root deep in directories trips the
// bound holding a fraction of it. But what it accumulates is all it covers: the
// stages downstream copy the same entries again, into the snapshot rootIndex
// holds of the index, the map applyProbes builds of what is currently there,
// the sorted path list the series grouping works from, and the concatenate,
// deduplicate and attribute pipeline a root's report passes through. A root
// sitting at this bound plausibly costs the process several times 60 MB at its
// peak. That still fits the budget above, but with less room than one line of
// arithmetic suggests, so read this figure as the cost of the cap rather than
// the cost of the scan.
//
// It counts every entry the walk visits, not only the ones that reach
// walkResult, and it counts them before the directory/file split and before the
// leading-dot check. A directory costs nothing in files, findings or retained —
// but costs an open handle and at least one batched read, and an unbounded tree
// of subdirectories would otherwise run the walk forever without ever tripping
// a cap that only looked at what got kept. The same goes for the dot-named
// entries the walk drops in silence: they spend the budget without ever
// appearing in the report, so a share buried under AppleDouble forks can
// truncate a root on entries the household is never shown. A hidden directory
// is the one bargain in that — it spends one slot and its whole subtree spends
// none, because it is never opened or descended into at all.
//
// Exactly this many entries are processed. The next entry visited is the one
// that trips the bound, and it is neither indexed nor reported as itself: the
// single ReasonWalkTruncated finding stands in its place, and the walk returns
// what it had accumulated rather than an error.
//
// It bounds the cost of any single directory's listing too, not only the
// total across the whole walk: walkRoot reads one directory in
// readDirBatchSize-sized batches rather than all at once, so a directory
// holding an extreme number of entries pays for one batch at a time instead of
// its whole listing up front. See readDirBatchSize and maxWalkDepth, the two
// constants that make that true.
const maxWalkedFiles = 200_000

// maxWalkedBytes bounds how many path bytes one root's walk will spend across
// every relative path it computes, on top of maxWalkedFiles' bound on their
// count.
//
// maxWalkedFiles' own arithmetic assumes 300 bytes per entry, a generous
// figure for a household's real filenames — but a relative path is built from
// whatever names are actually on the mount, and a share is written to by
// whatever wrote the files on it. Nested far enough, a path can run past 4 KB
// before hitting a filesystem's own PATH_MAX, which is 13x that assumption. At
// exactly maxWalkedFiles entries of that length, the walk would hold closer to
// 800 MB of path bytes alone — enough on its own to take the Pi down — while
// never tripping the entry-count cap at all. 64 MiB is chosen so that
// maxWalkedFiles' own documented case (200,000 entries at the assumed 300
// bytes, ~60 MB) finishes comfortably under it, while an entry near PATH_MAX
// trips this bound after only a few tens of thousands of them rather than
// after two hundred thousand.
//
// Charged the way maxWalkedFiles is charged for a file — on being visited, not
// on being kept — but not for a directory: nothing here has a relative path to
// charge until relativeTo runs, and that only happens once an entry has
// already been ruled a file. A flood of dot-named files with long names still
// costs real allocation and comparison work even though none of them are
// retained, and a budget that only charged what got kept would miss exactly
// the entries this exists to bound; an unbounded tree of directories is the
// other two bounds' to catch instead — a wide one maxWalkedFiles', since every
// directory does spend a slot there, and a deep one maxWalkDepth's.
const maxWalkedBytes = 64 << 20

// maxWalkDepth bounds how many directories deep the walk will hold open at
// once — the root counts as depth 1, so a chain of maxWalkDepth-1 further
// nested subdirectories completes and the next one trips the bound.
//
// This is what maxWalkedFiles cannot reach on its own: it counts a directory
// once, however deep it sits, so a chain of many small directories — cheap
// individually, expensive as a chain — spends the same one slot per level
// that a chain of ten spends, while the walk holds one open *os.File and one
// in-flight readDirBatchSize-sized read per level on the way down. A real
// library never nests past library-root / series-folder / season-folder —
// three levels of directory before the files themselves — so 64 is chosen
// for headroom over any plausible household layout rather than against a
// measured one, the same "provisional" treatment the other two bounds get.
// Deep enough to need this cap is deep enough that nothing this server would
// index lives down there anyway.
//
// It bounds two costs at once, because the walk holds one directory open per
// level: the entries buffered on the way down, which readDirBatchSize's own doc
// works out, and the open file descriptors themselves, which never exceed this
// many however the tree below the root is shaped — comfortably inside any limit
// the add-on runs under.
//
// It measures true nesting depth only because walkRoot descends into a
// subdirectory the moment it meets one, rather than queueing that directory's
// siblings first; a traversal that pushed siblings would leave this bounding
// how wide a directory is instead of how deep the tree goes. See walkRoot.
//
// Tripping it stops the walk exactly like the other two bounds: one
// ReasonWalkTruncated finding, through the same truncate closure, with
// "depth" as the logged cause. It is checked only when the walk is about to
// descend into a new directory — a directory pruned by isHidden below never
// reaches it, matching the "one slot, no subtree cost" bargain hidden
// directories already get from the other two bounds.
//
// That response is asymmetric with what trips it, and worth being honest
// about rather than papering over. maxWalkedFiles and maxWalkedBytes both
// need genuine volume to reach — a real accumulation of files or path bytes,
// which is itself the signal that a root has outgrown this server. Sixty-
// four nested, otherwise-empty directories cost whoever can already write to
// the share a few dozen mkdir calls and nothing else, and produce the same
// whole-root stop: the rest of an otherwise ordinary library goes unwalked
// this run, and — because scanRoot skips removeVanished for the whole root
// on any truncation, not only a deep one — genuinely deleted files under it
// stop being reaped until the anomaly is removed or this bound is raised. No
// row is ever lost either way; what is lost is how promptly the index
// reflects removals, for the whole root, over one small and cheap pocket of
// it. A response scoped to just the offending subtree — pruned the way a
// hidden directory is, with a finding naming it rather than a whole-root
// truncation — would close that gap without weakening the bound itself, and
// is deliberately not what this does yet; tracked as #235 rather than folded
// into this change.
const maxWalkDepth = 64

// readDirBatchSize bounds how many entries walkRoot asks for in one
// (*os.File).ReadDir call — the mechanism, not a household-facing budget like
// the three above it, so it gets a shorter rationale.
//
// os.ReadDir(path), which filepath.WalkDir uses internally, reads and sorts a
// directory's entire listing in one call — the gap #229 exists to close, since
// a single directory of extreme size pays for that whole read before
// maxWalkedFiles' own counter, which only sees entries one at a time after the
// fact, ever gets a chance to run. (*os.File).ReadDir(n) reads at most n at a
// time instead, so one call's own transient cost is bounded by n regardless of
// how large the directory actually is. 512 keeps that cost trivial — a few
// hundred DirEntry values, each not much more than a name and a type bit —
// while still finishing a typical library directory's few dozen to few
// hundred files in one or two calls, which is what keeps a rescan of an
// untouched library cheap.
//
// Together with maxWalkDepth it is the whole of what the traversal holds beyond
// the result it is building: one batch per open level, so at most maxWalkDepth
// batches of this size — on the order of thirty thousand fs.DirEntry values at
// the figures above — are buffered at any moment, whatever the largest
// directory on the mount actually holds. That product rather than either
// constant alone is what closes #229.
//
// Unlike os.ReadDir, this form makes no ordering promise: see walkRoot's own
// doc comment for what that costs and why it is safe to give up.
const readDirBatchSize = 512

// walkRoot walks one library root and reports what is under it.
//
// The walk is deliberately cheap on the two operations that cost something
// over SMB: a directory is read in small batches rather than statted entry by
// entry, and Info is called only for entries whose extension is one the
// server indexes, so a root full of subtitles and artwork costs a couple of
// directory reads per directory and nothing else. That difference is most of
// what makes a rescan of an untouched library nearly free.
//
// An ordinary file or directory whose name begins with "." is excluded outright
// — not descended into, not statted, not reported — whatever its extension
// says, and the root itself is exempt however it is named. That makes it the
// one thing this walk drops without a finding to show for it. What an entry is
// outranks what it is called, though: a dot-named symbolic link or device node
// is still reported as the irregular thing it is, because a name is a weaker
// claim than a file type when the question is whether the entry could lead
// somewhere outside the root.
//
// A directory that cannot be opened or read aborts the whole root. It is never
// treated as an empty directory: doing so would make a mount that hiccuped
// indistinguishable from a library somebody emptied, and the removal pass
// would then delete every title below it. The caller leaves the root's rows
// exactly as they were — this function returns the zero walkResult alongside
// the error on that path, not whatever it had accumulated before the failure.
//
// Three independent bounds can stop the walk short of the whole tree instead
// of failing it: maxWalkedFiles on how many entries the walk visits,
// maxWalkedBytes on how many path bytes those entries spend, and maxWalkDepth
// on how many directories deep the walk will hold open at once. Whichever one
// trips, the consequence is identical — nothing past the cut is walked,
// statted or reported, one ReasonWalkTruncated finding stands in for
// everything past it, and the moment is logged naming which bound it was. See
// each constant's own doc for its reasoning.
//
// The result says whether any of them tripped (walkResult.truncated), which is
// what keeps a partial walk from being mistaken for proof that everything past
// the cut is gone: the caller skips its removal pass entirely on a truncated
// root, the same protection errRootUnreadable already gives a directory that
// could not be read, rather than deleting rows for files this run never got
// far enough to see.
//
// The traversal is depth-first and takes exactly one entry per step, so a
// subdirectory is opened and explored to its end before any of its parent's
// remaining entries are looked at. That is what makes the number of directories
// held open equal the tree's true nesting depth rather than the number of
// siblings waiting behind it, which is the number maxWalkDepth has to bound. No
// directory is ever read whole: at most one readDirBatchSize batch per open
// level is buffered, so a single folder holding an extreme number of entries is
// paid for one batch at a time instead of in full before the first of its
// entries has been counted. What the walk accumulates past that is its own
// result, and maxWalkedFiles and maxWalkedBytes are what bound that.
//
// Ordering: entries are visited in whatever order the filesystem returns them.
// No lexical order is promised, nor any other, and none is recoverable without
// buffering a directory whole — the one cost the batching above exists to
// avoid. Nothing downstream depends on it: dedupeFindings re-sorts the report
// by path however findings arrived, and reconcileSeries sorts from a map built
// out of walkResult.files rather than from the order they arrived in. The one
// place this order is still visible is presentation — probeAll forks children
// and logs their failures in the order this function left walkResult.files in —
// and nothing turns on that either.
//
// What a rescan of a truncated root wants is narrower than an order anyway:
// that the set of entries kept before the cut is the same across two scans of
// an unchanged tree, so its report does not move between runs nothing prompted.
// That holds as long as the filesystem hands one unchanged directory's entries
// back the same way twice, which is an observation about real mounts rather
// than a promise any of them makes — and it is deliberately not something
// safety rests on. scanRoot's removal-pass skip and its empty-root suppression
// key on walkResult.truncated alone, never on which entries landed on which
// side of a cut. Where the observation fails, a truncated root reports a
// different shape from one scan to the next and the rows it has already indexed
// accumulate rather than being withdrawn: never a row deleted for a file that
// is still there, and never a scan refused that could have completed. This
// package's doc comment records the same trade under "Known and accepted
// limits".
//
// The error is errRootUnreadable, ctx.Err, or nil — never the underlying
// *fs.PathError, whose message embeds the absolute path.
func (s *Scanner) walkRoot(ctx context.Context, lib library.Library) (walkResult, error) {
	var result walkResult
	var visited, pathBytes int

	// Shared by all three bounds above, so that tripping any one of them
	// leaves the same single finding and the same warning shape, with "cause"
	// naming which — three differently-worded truncations would be exactly
	// the kind of divergence dedupeFindings' path-keyed dedup does not protect
	// against for a pathless reason. Every call site below returns immediately
	// after calling this, so it cannot run twice for one walk and needs no
	// re-entry guard; a fourth bound added here must keep that, or two pathless
	// ReasonWalkTruncated findings collide inside ReplaceForLibrary's
	// transaction and take the root's whole report down.
	truncate := func(cause string, limit int) {
		// Logged before the truncation finding below is appended, so files
		// and findings report what the walk actually accumulated rather than
		// counting the one entry that announces the cut. visited and
		// pathBytes are logged regardless of which one tripped, so an
		// operator can tell a library that has genuinely outgrown the bound
		// from a flood of entries the report never names — a large visited
		// with a small files/findings count, or a small pathBytes with an
		// enormous visited, points at the latter.
		s.logger.WarnContext(ctx, "a library root holds more than the walk will process in one scan",
			"library", lib.Name, "cause", cause, "limit", limit,
			"visited", visited, "pathBytes", pathBytes,
			"files", len(result.files), "findings", len(result.findings))
		result.findings = append(result.findings, finding{reason: ReasonWalkTruncated})
		result.truncated = true
	}

	// dirFrame is one directory the traversal is currently holding open: the
	// handle batched reads come from, its absolute path (for joining onto
	// entry names and for the one log line that still needs it, unwrapped by
	// bareCause before it is ever written, the same as every other path this
	// function logs), and the slice of entries read but not yet processed.
	//
	// pending exists so that this directory's own remaining entries wait
	// while a subdirectory found among them is fully explored first, rather
	// than all being read up front. Reading the whole batch and then pushing
	// every subdirectory it contains before descending into any of them would
	// make the stack's depth track how many siblings are pending, not how
	// deep the walk actually is — which is exactly the number maxWalkDepth
	// has to bound correctly. Processing one entry per turn through the loop
	// below, and pushing a new frame the moment a subdirectory is found, is
	// what keeps len(stack) equal to true nesting depth: a wide directory of
	// many subdirectories grows the stack by one and shrinks it by one, over
	// and over, never by more than one at a time.
	type dirFrame struct {
		// file is the open handle this frame's batched reads come from. It is
		// closed when the frame pops, or by the deferred sweep below on any
		// path that leaves before it does.
		file *os.File
		// path is the directory's own absolute path, joined onto entry names.
		path string
		// pending is what the last batch read and this frame has not processed
		// yet, drained one entry at a time from the front.
		pending []fs.DirEntry
		// atEOF is whether the handle has been read to its end — not whether
		// this frame is finished, since a batch may still be pending behind it.
		// The frame is closed and popped only once both hold.
		atEOF bool
	}

	// Checked with Lstat, not the Open below, and before it: os.Open follows a
	// symbolic link, and the interior symlink check three cases down (entry
	// type read from the dirent, never followed) only ever runs for something
	// this walk found inside the root — nothing stopped the configured root
	// itself from being one. A library's root is operator-configured, not
	// attacker-chosen, but the share it points at is writable by every device
	// on it, and replacing the root's own directory with a link elsewhere —
	// to a private share, or to "/" — costs whoever can already write to the
	// mount nothing. Refused the same way an unreadable directory is: nothing
	// below a root that fails this check is ever opened, walked or indexed.
	if info, statErr := os.Lstat(lib.Path); statErr != nil || !info.IsDir() {
		if statErr == nil {
			statErr = errors.New("not a directory")
		}
		s.logger.WarnContext(ctx, "a library root could not be read",
			"library", lib.Name, "error", bareCause(statErr))
		return walkResult{}, errRootUnreadable
	}

	root, err := os.Open(lib.Path)
	if err != nil {
		s.logger.WarnContext(ctx, "a directory under a library root could not be read",
			"library", lib.Name, "error", bareCause(err))
		return walkResult{}, errRootUnreadable
	}

	stack := []dirFrame{{file: root, path: lib.Path}}
	// Whatever is still on the stack when this function returns — by success,
	// an aborted root or a truncation — is closed here. A directory finishing
	// normally closes and pops itself as it goes, so by the time this runs on
	// the happy path the stack is already empty and there is nothing left to
	// do.
	defer func() {
		for _, frame := range stack {
			// Read-only directory handles, nothing buffered: there is no
			// flush to fail and nothing here could act on the error.
			_ = frame.file.Close()
		}
	}()

	// The root itself is visited too, the same as every directory below it —
	// see maxWalkedFiles' own doc for why a directory has to spend a slot.
	visited++

	for len(stack) > 0 {
		// Checked at the top of every turn through this loop, and every turn
		// either fetches one directory's next batch or processes exactly one
		// entry from what is already pending — never a whole batch or a whole
		// directory at once — so this is effectively per-entry: a directory
		// holding many batches' worth of entries still notices a shutdown
		// promptly rather than after it had read all of them.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return walkResult{}, ctxErr
		}

		// A pointer into the stack's backing array, so it is only valid
		// until the append below may move it: read and mutate top before
		// pushing a frame, never after.
		top := &stack[len(stack)-1]

		if len(top.pending) == 0 {
			if top.atEOF {
				// Popping is what keeps this from being a double
				// close: the deferred sweep above ranges over stack
				// as it stands at return, not as it stood at defer.
				// Same reasoning as the deferred sweep's Close: nothing
				// here can act on an error closing a directory handle.
				_ = top.file.Close()
				// Cleared rather than merely resliced, so the closed handle
				// and its path do not stay reachable through the backing
				// array until some later push happens to overwrite them —
				// worth doing on a function whose purpose is bounding what
				// the walk holds onto.
				stack[len(stack)-1] = dirFrame{}
				stack = stack[:len(stack)-1]
				continue
			}
			entries, readErr := top.file.ReadDir(readDirBatchSize)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				s.logger.WarnContext(ctx, "a directory under a library root could not be read",
					"library", lib.Name, "error", bareCause(readErr))
				return walkResult{}, errRootUnreadable
			}
			// An empty batch ends the frame even without io.EOF:
			// (*os.File).ReadDir(n>0) documents io.EOF as the end, but on
			// a nil-error empty batch this loop would otherwise spin
			// forever — nothing is popped, so no counter moves and none
			// of the three bounds can fire.
			top.atEOF = errors.Is(readErr, io.EOF) || len(entries) == 0
			top.pending = entries
			continue
		}

		// INVARIANT: one entry per turn, never the whole batch. A
		// subdirectory found here is pushed and becomes the new top on the
		// very next turn, before any of this frame's remaining pending
		// entries are looked at — true depth-first, which is what makes
		// len(stack) mean what maxWalkDepth needs it to mean. Pushing a
		// batch's subdirectories before descending into any of them makes
		// len(stack) count pending siblings instead: the 2,000-sibling
		// fixture in walk_internal_test.go then trips the depth bound at
		// depth 2.
		entry := top.pending[0]
		top.pending = top.pending[1:]

		// Counted before the directory/file split, and before isHidden: every
		// entry reaching this point already cost a slot in its parent
		// directory's listing, whatever it turns out to be. A directory
		// contributes nothing to files, findings or retained on its own —
		// but an unbounded tree of subdirectories, or an unbounded run of
		// dot-named ones, would otherwise never trip a cap that only counted
		// what ended up kept.
		visited++
		// Post-increment then a strict ">" is what makes the bound inclusive;
		// the end-to-end walk-bound scenario counts findings against that
		// arithmetic.
		if visited > maxWalkedFiles {
			truncate("entries", maxWalkedFiles)
			return result, nil
		}

		// IsDir reports the dirent's own type without following links, so a
		// symlink pointing at a directory is false here and reaches the
		// symlink case below rather than being descended into — a link back
		// up the tree cannot make the walk loop.
		if entry.IsDir() {
			if isHidden(entry.Name()) {
				// The root itself can never reach here — it was opened
				// directly above and is never discovered as an entry of
				// itself. Not pushed, and its subtree never read: the same
				// "one slot, no subtree cost" bargain hidden directories get
				// from the other two bounds.
				continue
			}
			// Checked against the depth the push would create, and
			// before the open — the bound is on handles held at once,
			// so nothing past it ever costs an fd.
			if len(stack)+1 > maxWalkDepth {
				truncate("depth", maxWalkDepth)
				return result, nil
			}
			dirPath := filepath.Join(top.path, entry.Name())
			dir, openErr := os.Open(dirPath)
			if openErr != nil {
				s.logger.WarnContext(ctx, "a directory under a library root could not be read",
					"library", lib.Name, "error", bareCause(openErr))
				return walkResult{}, errRootUnreadable
			}
			stack = append(stack, dirFrame{file: dir, path: dirPath})
			continue
		}

		path := filepath.Join(top.path, entry.Name())
		relPath, ok := relativeTo(lib.Path, path)
		if !ok {
			// Unreachable in practice — every path here is built by joining
			// onto the root this function opened. Reported rather than
			// dropped, because the one thing this package must never do is
			// lose a file silently.
			result.findings = append(result.findings, finding{reason: naming.ReasonPathNotRelative})
			continue
		}

		// Charged for every relative path this walk computes, not only the
		// ones that end up kept: a symbolic link, a device node and a
		// dot-named file all compute one before anything decides whether to
		// retain it, and a flood of any of them under long enough names
		// spends real allocation and comparison work whether or not the name
		// is ever reported. See maxWalkedBytes — this is the axis
		// maxWalkedFiles cannot bound, since a household's real filenames are
		// the assumption behind its count, not a guarantee about what is
		// actually on the mount.
		pathBytes += len(relPath)
		if pathBytes > maxWalkedBytes {
			truncate("bytes", maxWalkedBytes)
			return result, nil
		}

		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			// Checked before isHidden and the extension: a symbolic link is
			// reported as what it is regardless of what its name looks like,
			// because a link is the one thing here that could point outside
			// the root. A dot-named link is rarer than an ordinary dotfile
			// and worth the report; #50's flood is entirely ordinary regular
			// files, so nothing this issue exists to fix is lost by checking
			// here first.
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			continue

		case !entry.Type().IsRegular():
			// Checked ahead of isHidden for the same reason: a named pipe or
			// a device node is worth reporting as what it is, dot-named or
			// not.
			//
			// This also moved it ahead of the extension check below, which
			// is a real change and not just a side effect to overlook: a
			// pipe or device node named with an unindexed extension used to
			// report ReasonUnplayableExtension, and now reports
			// ReasonNotRegularFile regardless of its name. The new answer
			// matches what that reason already claims to cover — "a
			// symbolic link, a device node, a socket or a named pipe" — with
			// no extension caveat.
			result.findings = append(result.findings, finding{relPath, ReasonNotRegularFile})
			continue

		case isHidden(entry.Name()):
			// Checked ahead of the extension check specifically, because
			// "._Foo.mp4" carries the same extension as the real sibling it
			// shadows and would otherwise be probed as if it were media.
			// Silently skipped rather than reported: these are artifacts of
			// the client that wrote them, not something the household can
			// act on, and reporting one per real file is the flood issue #50
			// exists to stop.
			//
			// Skipped is not retained: the name reaches neither list, so a
			// row an earlier version indexed for a fork is removed on this
			// run.
			continue

		case !s.indexes(entry.Name()):
			result.findings = append(result.findings, finding{relPath, ReasonUnplayableExtension})
			continue
		}

		info, infoErr := entry.Info()
		if infoErr != nil {
			s.logger.WarnContext(ctx, "a file under a library root could not be examined",
				"library", lib.Name, "error", bareCause(infoErr))
			result.findings = append(result.findings, finding{relPath, ReasonUnreadableFile})
			result.retained = append(result.retained, relPath)
			continue
		}

		result.files = append(result.files, walkedFile{
			relPath: relPath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
	}

	return result, nil
}

// indexes reports whether a filename's extension is one this server indexes.
//
// The comparison is on the lowercased extension, because a mount populated from
// several machines carries both ".MP4" and ".mp4" and they are the same file
// format. The configured list is already lowercase — config.Validate refuses
// anything else — so only the filename needs folding.
func (s *Scanner) indexes(name string) bool {
	_, ok := s.extensions[strings.ToLower(filepath.Ext(name))]
	return ok
}

// isHidden reports whether a name is one the walk excludes outright: a
// directory it will not descend into, or a file it will not treat as media.
//
// It is true for any name starting with ".": ".DS_Store" and a "._" AppleDouble
// resource fork are what a macOS client leaves beside every real file on an SMB
// share, in quantity, and a directory like ".AppleDouble" or ".Trashes" is the
// same problem one level up. Neither macOS itself nor this server has any use
// for the walk descending into or reporting on any of it.
//
// It judges a base name and not a path, so exempting the library root is the
// caller's job: a household that mounted its share somewhere hidden configured
// that path deliberately, and a walk that pruned the root it was handed would
// report a clean run over an empty library.
//
// Both callers skip the entry outright, and what skipping costs differs by
// which one it was. A hidden directory is never opened or descended into, so it
// spends one entry of the walk's budget and its whole subtree spends none —
// nothing below it is read, statted or reported, and no bound ever sees it. A
// hidden file is only left unrecorded, which is not the same as being retained:
// the name reaches neither list, so a row an earlier build indexed for a
// resource fork is read as gone and removed.
func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

// relativeTo returns path as a cleaned, slash-separated path below root.
//
// ToSlash is not cosmetic. The relative path is media_file's natural key and is
// served to clients as UnmatchedFile.path, so it has to be the same string
// whether the server was built for the Pi it deploys to or the machine it was
// developed on.
//
// It reports false for a path that is not below root, which also rejects the
// parent segments filepath.Rel would otherwise produce — a stored path that
// climbs out of its root would put a piece of the mount layout in a value the
// contract promises never discloses one.
func relativeTo(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", false
	}

	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// bareCause strips the context a filesystem error carries so that it can be
// logged.
//
// An *fs.PathError renders the absolute path it failed on, and a library root
// is a mount point. Unwrapping leaves the errno — "no such file or directory",
// "permission denied" — which is the part an operator can act on; the library's
// configured name, logged alongside, is what identifies which root it was. This
// is the same treatment cmd/mediaserver gives the same class of error at
// startup.
func bareCause(err error) error {
	if unwrapped := errors.Unwrap(err); unwrapped != nil {
		return unwrapped
	}
	return err
}
