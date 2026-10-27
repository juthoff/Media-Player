package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// thumbnailTempGlob matches the half-written frames writeThumbnail leaves behind
// when a process dies between its os.CreateTemp and its rename.
//
// That call asks for the finished name plus ".*", so the residue is a complete
// frame name with a dot and a random run of digits after it — and the trailing
// dot is what keeps a finished frame out of this glob, exactly as the hyphen
// keeps stream-signing.key out of the signing key's equivalent.
//
// Composed from the two pieces it is made of rather than written out, so that a
// change to the prefix or to the extension carries the sweep with it. What it
// cannot follow on its own is a change to the "*" in writeThumbnail; that call
// site carries a note pointing back here.
const thumbnailTempGlob = library.PrefixImage + "_*" + thumbnailExtension + ".*"

// sweepable reports whether a finished run may sweep the thumbnail cache.
//
// Three conditions, and each closes a different way of deleting a frame a title
// still needs.
//
// everyRoot, because a scoped scan is deliberately not licensed to make a
// statement about the whole library. The rows of the roots it did not visit are
// in the index, so their frames are in the referenced set regardless — this
// clause buys no extra safety that the set does not already give, and is here so
// that the rule can be stated in one sentence rather than resting on that
// argument. The same argument is what lets "every root" mean every configured
// root: a row this boot was not configured with is never visited, and its
// titles' frames are protected by the referenced set exactly as a skipped
// root's are.
//
// No sweep-blocking failures — blocking is that narrower list, not every root
// failure the run had; scanAll keeps the two separately, and the wider one is
// what becomes Status.Error regardless of this. scanAll leaves a root out of
// this one when its failure is wrapped in rootUntouchedError, and every wrap
// is paired with protectIndexed sparing that root's cached-but-untitled
// frames — never one without the other, by construction (see untouched).
// That covers a walk that failed with its own index read still answering, the
// empty-root guard, and a probe pass, all of which precede any database write
// scanRoot can make. A root's index read failing on its own ordinary path is
// never one of these: it is the one thing every wrap needs in hand, so its
// own failure leaves nothing to protect by and still blocks, on the same
// footing as everything from applyProbes onward, which may have written
// something the referenced set has not caught up with.
//
// And a nil run error, which is not implied by the other two: a cancel landing
// after the last root has already succeeded leaves no failure behind at all, so
// the run records completed and would otherwise sweep on its way out of a
// process that is shutting down.
func sweepable(mode scanMode, blocking []string, runErr error) bool {
	return mode.everyRoot && len(blocking) == 0 && runErr == nil
}

// sweepBlockedBy names the first condition a run failed, for the log line that
// says the cache was left alone.
//
// blocking is the same sweep-blocking list sweepable is given, not the run's
// whole failure list — so its "a library root could not be scanned" arm below
// only ever names a root whose failure was not wrapped in rootUntouchedError.
//
// One reason rather than all of them: an operator reading it wants the thing to
// look at, and the clauses are checked in the order they are worth acting on.
// Interruption comes first because it is the one that needs no action and would
// otherwise be reported as something that does — a cancelled run records
// failureInterrupted among its failures, so it arrives here indistinguishable
// from a root that would not read unless it is asked about first. After that a
// scoped scan is a choice somebody made and can unmake, and a failed root is a
// fault they can go and find.
//
// The strings are diagnostic rather than API text — they reach a log and never
// Status.Error.
func sweepBlockedBy(mode scanMode, blocking []string, runErr error) string {
	switch {
	// Interruption is asked about first, and not last where sweepable checks it.
	// A cancelled run appends failureInterrupted to blocking on its way out, so a
	// shutdown reaches here looking exactly like a root that would not read —
	// and telling an operator to go and find a broken mount that does not exist
	// is worse than saying nothing.
	case runErr != nil || slices.Contains(blocking, failureInterrupted):
		return failureInterrupted
	case !mode.everyRoot:
		return "the scan covered only some of the configured libraries"
	case len(blocking) > 0:
		return "a library root could not be scanned"
	default:
		// Unreachable: the caller asks only when sweepable said no, and these are
		// its three clauses. Answered rather than panicked over, because a log
		// line is not worth a crash.
		return "unknown"
	}
}

// SweepThumbnailLitter removes the half-written frames in dir, and reports how
// many it took.
//
// Exported because cmd/mediaserver runs it once at startup. A SIGKILL or a power
// cut runs no deferred call, so writeThumbnail's own cleanup cannot reach the
// residue of the process that died, and every crashed run would otherwise leave
// another orphan that nothing collects. This package mints the name, so this
// package is where it is recognised — spelling the pattern out again in cmd
// would be two expressions of one shape, free to drift apart in silence.
//
// Call it before any scan can be admitted. Run alongside one it would unlink a
// temporary file writeThumbnail is between creating and renaming, which costs
// that title its frame this time round — harmless, but confusing to chase.
// cmd/mediaserver calls it before the Scanner exists; the scan-wide sweep runs
// after the last root's extractions have been waited on.
//
// Every error is discarded, on the judgement the signing key's identical sweep
// already makes: a directory that will not list, or a file that will not unlink,
// is disk this run does not reclaim and nothing else at all.
//
// No context. A directory listing and a few unlinks on the local disk, with
// nothing to cancel and nothing to wait on.
func SweepThumbnailLitter(dir string) int {
	// Refused rather than resolved. A Scanner built without a thumbnailer legally
	// has no cache directory, and os.ReadDir("") happens to error rather than
	// listing anything — but resting on that would make the refusal incidental
	// where it should be stated.
	if dir == "" {
		return 0
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	return removeLitter(dir, entries)
}

// removeLitter unlinks the half-written frames among entries and reports how
// many went.
//
// The pattern is matched against the entry name rather than against a joined
// path, which is what keeps a cache directory whose own name contains a glob
// metacharacter — an operator is free to configure one — from silently matching
// nothing. filepath.Match on a bare name cannot see the directory at all.
func removeLitter(dir string, entries []os.DirEntry) int {
	var removed int
	for _, entry := range entries {
		// The same refusal the sweep's own loop makes, and for the same reason:
		// os.Remove would take a symbolic link and leave whatever it pointed at,
		// and a device node named like a half-written frame is not this package's
		// to unlink. Neither merely fails on its own.
		if !entry.Type().IsRegular() {
			continue
		}
		// The only error Match returns is ErrBadPattern, and the pattern is a
		// constant assembled from two other constants; a false match is the same
		// answer as an error here in any case.
		if ok, _ := filepath.Match(thumbnailTempGlob, entry.Name()); !ok {
			continue
		}
		if os.Remove(filepath.Join(dir, entry.Name())) == nil {
			removed++
		}
	}
	return removed
}

// sweepThumbnails deletes every cached frame no title refers to any more, and
// every half-written one it finds on the way.
//
// It is the one pass in this package that is not per root, and it could not be:
// no root can tell whether an identifier belongs to a title under another one,
// so the question "is this frame still spoken for" only has an answer once
// every root has either been reconciled or is known, via rootUntouchedError,
// to be exactly as the last successful scan left it. sweepable is what
// establishes that, and scanAll is where it is asked.
//
// A frame survives if a row names it or if this run produced it — the second
// including, for an untouched root, whatever protectIndexed added on its
// behalf, and, for a root that reconciled without ever confirming anything
// about one of its rows, whatever protectSurvivors added on that row's
// behalf: a file under a subtree the walk skipped, one the walk retained
// without stat-ing it, and, wherever scanRoot skipped the removal pass
// outright — a truncated walk, or a root whose pruned-byte budget ran out —
// every row this run did not carry forward, since nothing there was confirmed
// gone or deleted at all. The first is the whole of
// the safety for a title; the second is what stops the sweep from eating the
// frames of files the scan could not place, which are extracted for like any
// other indexed file and end up in no row at all.
//
// The referenced set is read from the movie, series and episode rows rather than
// from the maps thumbnailAll returned, and that is the whole of the safety here.
// carryImage and seriesImage both keep an identifier this run did not regenerate
// — a failed extraction, a deployment with no ffmpeg, a file with no runtime to
// place a frame in — so a set built from this run's own work would delete the
// picture of every title whose file nobody had touched.
//
// It returns nothing. A sweep that could not run breaks nothing: every title
// still has its picture, every row still points at a real file, and the index
// this run just wrote is entirely correct. What it costs is bytes on a
// store this tree calls disposable, which must never cost the household the
// scan — the same judgement thumbnailAll makes about a frame it could not grab,
// applied to one it could not delete.
func (s *Scanner) sweepThumbnails(ctx context.Context, produced map[string]struct{}) {
	if s.thumbnailDir == "" {
		return
	}

	// Read first, so that a failure here deletes nothing. The set is what makes
	// a frame live, and an index that would not answer presents as an empty one
	// — which, against the directory below, is every frame in the cache.
	referenced, err := s.db.Images().ReferencedIDs(ctx)
	if err != nil {
		s.logger.WarnContext(ctx,
			"could not read which thumbnails are still in use; the cache was not swept",
			"error", err)
		return
	}

	entries, err := os.ReadDir(s.thumbnailDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Only thumbnailAll creates the directory, so a deployment with no
		// ffmpeg — or one whose library holds nothing with a usable runtime —
		// has none. That is an ordinary state rather than a fault, and silence
		// is what says so.
		return
	case err != nil:
		s.logger.WarnContext(ctx,
			"could not read the thumbnail cache directory; the cache was not swept",
			"error", err)
		return
	}

	// Cancellation is honoured between files and never within one: an unlink is
	// atomic, so breaking leaves nothing half-done. The litter pass afterwards is
	// deliberately not gated on it — that work is a handful of unlinks over a
	// listing already in memory, and leaving it undone is what strands residue
	// nothing else collects.
	var removed, failed int
	for _, entry := range entries {
		// A regular file and nothing else. A socket or a device node somebody
		// named like a frame is not this package's to unlink, and a symlink is
		// refused rather than followed — os.Remove would take the link and leave
		// whatever it pointed at, which is safe but is not a thing to do
		// silently inside a cache.
		if !entry.Type().IsRegular() {
			continue
		}
		// A shutdown stops the loop rather than unlinking a whole cache into the
		// drain window. Every file left behind is still unreferenced, so the next
		// eligible scan collects it; nothing is lost by stopping early.
		if ctx.Err() != nil {
			break
		}
		id, ok := strings.CutSuffix(entry.Name(), thumbnailExtension)
		// Anything this package did not write is left exactly where it is. The
		// sweep's licence is over the cache it created, not over the directory
		// that holds it, and a name it does not recognise is not its business.
		//
		// A prefix and a suffix rather than the full identifier shape: what
		// makes a frame safe is membership in the referenced set, and matching
		// the digest width as well would quietly stop collecting orphans the
		// day that width moved — a leak rather than a deletion, but an unnoticed
		// one.
		if !ok || !strings.HasPrefix(id, library.PrefixImage+"_") {
			continue
		}
		if _, live := referenced[id]; live {
			continue
		}
		// Spared as well: a frame this run cached but that no title ended up
		// naming. Every indexed file is extracted from, and only one that
		// parses into a title gets a row — so a file the scan could not place has
		// a real frame and no reference, and collecting it here would mean
		// extracting it again on the next scan, and the one after that. The
		// household is already told about such a file through the unmatched set;
		// it should not also cost an ffmpeg every night.
		if _, justMade := produced[id]; justMade {
			continue
		}

		if os.Remove(filepath.Join(s.thumbnailDir, entry.Name())) != nil {
			failed++
			continue
		}
		removed++
	}

	// Over the listing already in hand rather than a second one. Litter is named
	// im_<digest>.jpg.<random>, so the CutSuffix above rejected it and every
	// temporary file fell straight through the loop untouched.
	litter := removeLitter(s.thumbnailDir, entries)

	if failed > 0 {
		// Counted and said once. A cache directory that has gone read-only would
		// otherwise write one line per entry, which is a thousand lines saying
		// one thing about the volume.
		s.logger.WarnContext(ctx, "some orphaned thumbnails could not be removed",
			"files", failed)
	}
	if removed > 0 || litter > 0 {
		// Only when something went. A swept cache is the steady state, and a line
		// every scan reporting that nothing happened is noise in a log an
		// operator reads to find out what did.
		s.logger.InfoContext(ctx, "swept the thumbnail cache",
			"orphaned", removed, "half-written", litter)
	}
}
