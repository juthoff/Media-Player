package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// thumbnailTempGlob matches the half-written frames writeAtomically leaves behind
// when a process dies between its createTemp and its rename.
//
// That call asks for the finished name plus ".*", so the residue is a complete
// frame name with a dot and a random run of digits after it — and the trailing
// dot is what keeps a finished frame out of this glob, exactly as the hyphen
// keeps stream-signing.key out of the signing key's equivalent.
//
// Composed from the two pieces it is made of rather than written out, so that a
// change to the prefix or to the extension carries the sweep with it. What it
// cannot follow on its own is a change to the "." and random digits in
// createTemp; that function carries a note pointing back here.
const thumbnailTempGlob = library.PrefixImage + "_*" + thumbnailExtension + ".*"

// sweepable reports whether a finished run may sweep the thumbnail and
// subtitle caches; one answer serves both.
//
// Three conditions, and each closes a different way of deleting a frame a title
// still needs — or a subtitle a track still names.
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
// cut runs no deferred call, so writeAtomically's own cleanup cannot reach the
// residue of the process that died, and every crashed run would otherwise leave
// another orphan that nothing collects. This package mints the name, so this
// package is where it is recognised — spelling the pattern out again in cmd
// would be two expressions of one shape, free to drift apart in silence.
//
// Call it before any scan can be admitted. Run alongside one it would unlink a
// temporary file writeAtomically is between creating and renaming, which costs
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
	return sweepLitter(dir, thumbnailTempGlob, foreignCacheDirOwner)
}

// sweepLitter lists dir and removes the half-written entries matching
// tempGlob, for SweepThumbnailLitter and SweepSubtitleLitter. A directory
// foreign reports owned by a third uid is left alone, as sweepCache leaves it
// (#708); foreign is a parameter rather than foreignCacheDirOwner itself only
// so an internal test can stand such a directory in.
func sweepLitter(dir, tempGlob string, foreign ownerPredicate) int {
	// Refused rather than resolved. A Scanner built without a thumbnailer or a
	// converter legally has no cache directory, and os.ReadDir("") happens to
	// error rather than listing anything — but resting on that would make the
	// refusal incidental where it should be stated.
	if dir == "" {
		return 0
	}

	root, entries, err := readOwnedCacheDir(dir, foreign)
	if err != nil {
		return 0
	}
	defer root.Close()
	return removeLitter(root, entries, tempGlob)
}

// foreignCacheDirError is what readOwnedCacheDir refuses a cache directory
// owned by a third uid with. uid is that owner.
type foreignCacheDirError struct {
	// uid is the directory's owner, neither this process's euid nor root.
	uid uint32
}

// Error names the owner's uid and not the path.
func (e *foreignCacheDirError) Error() string {
	return fmt.Sprintf("the cache directory is owned by uid %d, neither this server nor root", e.uid)
}

// readOwnedCacheDir opens dir as an *os.Root and lists it, sorted by name as
// os.ReadDir sorts it, unless foreign reports the directory's owner as a third
// uid, in which case it returns a *foreignCacheDirError and lists nothing
// (#708). The owner check, the listing and every unlink the caller makes
// through the returned root act on one directory descriptor, so the directory
// checked is the directory listed and the one unlinked from, whatever is
// renamed into place at dir in between (#769). On success the caller closes
// the root; on any error there is none. An error opening dir is returned as
// is, so fs.ErrNotExist still matches.
func readOwnedCacheDir(dir string, foreign ownerPredicate) (*os.Root, []os.DirEntry, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	entries, err := listOwnedRoot(root, foreign)
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, entries, nil
}

// listOwnedRoot is readOwnedCacheDir's check and listing over a root already
// open, so that function has one place to close it on failure.
func listOwnedRoot(root *os.Root, foreign ownerPredicate) ([]os.DirEntry, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if uid, refused := foreign(info.Sys()); refused {
		return nil, &foreignCacheDirError{uid: uid}
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

// removeLitter unlinks the half-written entries among entries — the ones
// matching tempGlob, thumbnailTempGlob or subtitleTempGlob — and reports how
// many went.
//
// The pattern is matched against the entry name rather than against a joined
// path, which is what keeps a cache directory whose own name contains a glob
// metacharacter — an operator is free to configure one — from silently matching
// nothing. filepath.Match on a bare name cannot see the directory at all. The
// unlinks go through root, the directory readOwnedCacheDir checked, never
// through a path that could since name another (#769).
func removeLitter(root *os.Root, entries []os.DirEntry, tempGlob string) int {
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
		if ok, _ := filepath.Match(tempGlob, entry.Name()); !ok {
			continue
		}
		if root.Remove(entry.Name()) == nil {
			removed++
		}
	}
	return removed
}

// cacheShape is what the sweep needs to know about one of the two caches it
// collects: where it is, which of its entries are still in use, what this
// package names an entry in it, and what to call one in a log line.
type cacheShape struct {
	// dir is the cache directory, or empty for a deployment that has none, in
	// which case sweepCache does nothing at all.
	dir string
	// referenced reads, from the index, the identifiers of the entries a row
	// still names: ImageRepo.ReferencedIDs for the thumbnail cache,
	// WebVTTRepo.ReferencedNames for the subtitle cache. sweepCache calls it
	// once, after the dir check and before the directory is listed.
	referenced func(ctx context.Context) (map[string]struct{}, error)
	// prefix is the identifier prefix every entry's name starts with, without
	// the underscore: library.PrefixImage or library.PrefixSubtitle.
	prefix string
	// extension is what a finished entry's name ends in.
	extension string
	// tempGlob matches the half-written entries writeAtomically leaves.
	tempGlob string
	// noun is the word for one entry in a log line: "thumbnail" or "subtitle".
	noun string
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
// gone or deleted at all. Neither protection covers a file an earlier scan
// already tombstoned and this one did not see come back (#374); its frame goes
// with the sweep, as its title's does from the referenced set. The first is the whole of
// the safety for a title; the second is what stops the sweep from eating the
// frames of files the scan could not place, which are extracted for like any
// other indexed file and end up in no row at all.
//
// The referenced set is read from the live movie, series and episode rows (a
// tombstoned file speaks for none of them, #374) rather than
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
	s.sweepCache(ctx, cacheShape{
		dir: s.thumbnailDir,
		referenced: func(ctx context.Context) (map[string]struct{}, error) {
			return s.db.Images().ReferencedIDs(ctx)
		},
		prefix: library.PrefixImage, extension: thumbnailExtension,
		tempGlob: thumbnailTempGlob, noun: "thumbnail",
	}, produced)
}

// ownerPredicate reports the uid owning a cache directory, from its
// fs.FileInfo.Sys(), and whether that owner is foreign: neither this process
// nor root. foreignCacheDirOwner is the real one.
type ownerPredicate func(sys any) (uid uint32, foreign bool)

// ownerCheck returns the owner predicate this Scanner holds its cache
// directories to: ownerCheckOverride when a test has set one,
// foreignCacheDirOwner otherwise.
func (s *Scanner) ownerCheck() ownerPredicate {
	if s.ownerCheckOverride != nil {
		return s.ownerCheckOverride
	}
	return foreignCacheDirOwner
}

// sweepCache is the pass sweepThumbnails and sweepSubtitles share, over the
// cache shape describes: every regular file named with shape's prefix and
// extension that is neither in the set shape.referenced reads nor in produced
// is unlinked, and the half-written entries matching shape's temp glob go
// with it. A shape with no directory is skipped without a word, and the rules
// below are the ones sweepThumbnails' own comment states.
func (s *Scanner) sweepCache(ctx context.Context, shape cacheShape, produced map[string]struct{}) {
	if shape.dir == "" {
		return
	}

	// Read first, so that a failure here deletes nothing. The set is what makes
	// an entry live, and an index that would not answer presents as an empty
	// one — which, against the directory below, is every entry in the cache.
	referenced, err := shape.referenced(ctx)
	if err != nil {
		s.logger.WarnContext(ctx,
			"could not read which "+shape.noun+"s are still in use; the cache was not swept",
			"error", err)
		return
	}

	root, entries, err := readOwnedCacheDir(shape.dir, s.ownerCheck())
	if err == nil {
		defer root.Close()
	}
	var refused *foreignCacheDirError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Only the pass that fills the cache creates the directory, so a
		// deployment with no ffmpeg — or one whose library holds nothing to
		// cache — has none. That is an ordinary state rather than a fault, and
		// silence is what says so.
		return
	case errors.As(err, &refused):
		// No path attribute: the uids are what an operator acts on, and
		// warnForeignCacheDir, which names the path, has already run for this
		// directory on any scan that tried to fill it.
		s.logger.WarnContext(ctx, "the "+shape.noun+" cache directory is owned by neither this "+
			"server nor root; the cache was not swept",
			"owner_uid", refused.uid, "server_uid", os.Geteuid())
		return
	case err != nil:
		s.logger.WarnContext(ctx,
			"could not read the "+shape.noun+" cache directory; the cache was not swept",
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
		id, ok := strings.CutSuffix(entry.Name(), shape.extension)
		// Anything this package did not write is left exactly where it is. The
		// sweep's licence is over the cache it created, not over the directory
		// that holds it, and a name it does not recognise is not its business.
		//
		// A prefix and a suffix rather than the full identifier shape: what
		// makes a frame safe is membership in the referenced set, and matching
		// the digest width as well would quietly stop collecting orphans the
		// day that width moved — a leak rather than a deletion, but an unnoticed
		// one.
		if !ok || !strings.HasPrefix(id, shape.prefix+"_") {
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

		if root.Remove(entry.Name()) != nil {
			failed++
			continue
		}
		removed++
	}

	// Over the listing already in hand rather than a second one. Litter is named
	// <id>.<extension>.<random>, so the CutSuffix above rejected it and every
	// temporary file fell straight through the loop untouched.
	litter := removeLitter(root, entries, shape.tempGlob)

	if failed > 0 {
		// Counted and said once. A cache directory that has gone read-only would
		// otherwise write one line per entry, which is a thousand lines saying
		// one thing about the volume.
		s.logger.WarnContext(ctx, "some orphaned "+shape.noun+"s could not be removed",
			"files", failed)
	}
	if removed > 0 || litter > 0 {
		// Only when something went. A swept cache is the steady state, and a line
		// every scan reporting that nothing happened is noise in a log an
		// operator reads to find out what did.
		s.logger.InfoContext(ctx, "swept the "+shape.noun+" cache",
			"orphaned", removed, "half-written", litter)
	}
}
