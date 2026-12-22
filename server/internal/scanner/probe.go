package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// defaultProbeConcurrency is how many files are probed at once.
//
// Two, not the machine's core count. Each probe forks an ffprobe and holds a
// file handle for as long as it runs, the deployment target is a Pi 4 with a
// gigabyte of memory that may be serving a film at the same time, and
// media.ErrProbeInterrupted exists precisely because the OOM killer is the
// realistic failure there. The work is dominated by SMB latency rather than by
// this machine's CPU, so a second worker buys most of what parallelism has to
// offer and a twelfth buys nothing.
const defaultProbeConcurrency = 2

// needsProbe reports whether a file has to be handed to ffprobe again.
//
// Size and modification time are compared as a pair because neither is
// trustworthy alone across SMB: a NAS-side copy can preserve mtime, and mtime
// granularity is coarse enough to hide two edits within one second. The
// comparison is on UnixNano rather than through time.Equal because that is the
// exact integer the column round-trips, so an untouched file compares two values
// written by the same code path.
//
// A row with no ProbedAt is probed however unchanged it looks. Nothing in this
// package writes such a row — a media_file row is only ever written from a
// successful probe — so the check is against a build that did, or one that will:
// the schema makes every probe-derived column nullable precisely so that a walk
// and a probe can be separate passes, and a row nobody ever inspected must not
// stay unplayable forever. A migration uses the same check to ask for a probe
// it needs: 0024 clears ProbedAt on every film's file, so the scan after it
// reads each one's cover-art stream once (#111). Such a file is probed like a
// changed one, with everything that follows from a probe: one that ffprobe
// now refuses with an explanation loses its title, and one whose probe fails
// for a passing reason keeps its row and is probed again by the next scan.
func needsProbe(stored library.MediaFile, found walkedFile, full bool) bool {
	return full ||
		stored.ProbedAt == nil ||
		stored.SizeBytes != found.size ||
		stored.ModTime.UnixNano() != found.modTime.UnixNano()
}

// disposition is what a probe failure does to the file it happened on.
type disposition int

const (
	// keepFile records the file in the report and leaves whatever the index
	// already holds for it alone: either the failure said nothing about the
	// file's content, or what it said cannot be told apart, on the evidence
	// available here, from an honest file the household can still watch.
	// Either way it must not cost a title.
	keepFile disposition = iota
	// dropFile records the file in the report and lets the removal pass take
	// its index entry. ffprobe read the file and explained why it refused it:
	// the explanation names the file rather than the machine, so it is not a
	// title.
	dropFile
	// forgetFile drops the file with no report entry. It disappeared between
	// the walk and the probe, which the removal pass already describes.
	forgetFile
	// abortRoot stops the scan of this root without removing anything. The
	// fault is in the machine rather than in any file.
	abortRoot
)

// classifyProbeFailure decides what one file's probe error means. path is the
// absolute path the failure was about, composed by the caller for this function
// alone: internal/media takes a root and a relative name and never handles one,
// and the fs.ErrNotExist branch below is the only place that has to go back to
// the mount and ask.
//
// The whole policy is here rather than spread through the probe loop, because
// what separates these cases is not obvious from any one of them and getting one
// wrong is silent: the difference between dropFile and keepFile is the
// difference between a scan that tidies up after a deleted file and a scan that
// deletes a title because a mount was busy for a moment — or, since #213,
// because ffprobe refused it without saying why.
//
// The reason it returns is API text, persisted and served, so the only dynamic
// one is the message inside an explained *media.ProbeError — which internal/
// media composes from ffprobe's -show_error object precisely so that it is
// safe this far out. Every other reason is a constant: every other error
// value in this switch renders with a Go package prefix, and a ProbeError
// with nothing to pass through falls back to one of its own for the same
// reason.
func classifyProbeFailure(err error, path string) (disposition, string) {
	var probeErr *media.ProbeError

	switch {
	case errors.Is(err, context.Canceled):
		// Deliberately ahead of the deadline case below, and distinct from it.
		// internal/media derives its per-probe timeout from the context it is
		// given, so a file that outran its own deadline reports
		// context.DeadlineExceeded while a scan being shut down reports
		// context.Canceled — one is about a file, the other is not.
		return abortRoot, ""

	case errors.Is(err, media.ErrProbeDescriptorUnusable):
		// ffprobe could not open the descriptor this call already verified is
		// open and readable — not a fact about this file, which was fstat'd
		// successfully before ffprobe ever ran, but about the deployment's
		// /dev/fd support breaking after New's own construction-time check
		// passed. Every remaining probe in this root would fail identically,
		// so this must not read as a wave of per-file refusals the way an
		// explained *media.ProbeError below would (issue #324).
		//
		// A file whose mode the child identity cannot read used to land here
		// too, and stop its whole root over one chmod. internal/media now
		// refuses that file before forking, as media.ErrNotReadableByChild
		// below, so what still arrives here is the machine's fault (#780).
		// What a mode cannot show — an ACL, an idmapped check, a toggle the
		// re-fstat missed — internal/media sorts out by running its
		// descriptor self-check again: only a machine that fails it too
		// reaches this case, and the file it cleared arrives as
		// ErrNotReadableByChild or fs.ErrPermission below (#784).
		return abortRoot, ""

	case errors.Is(err, media.ErrProbeMemoryCeiling):
		// ffprobe explained this refusal, but what it explained is that it
		// ran out of the address space media.Options.MemoryLimit granted it:
		// a verdict about the ceiling, not the file, so it must not cost an
		// indexed title its row on a routine rescan (#741). internal/media
		// returns it in place of the *media.ProbeError below, never as one,
		// so this case does not depend on coming first; it is placed ahead of
		// that case anyway, so the two read side by side.
		return keepFile, ReasonProbeMemoryCeiling

	case errors.As(err, &probeErr):
		if probeErr.Unexplained() {
			// Unexplained tests Message alone, not Code too: Error() itself
			// branches on Message alone (errors.go), so a Code without a
			// Message would still render as the bare, unactionable "ffprobe
			// exited with status N" — no better a reason to blame the file
			// than the shape this guards against, so it would deserve the
			// same treatment. Testing Message alone costs nothing here:
			// internal/media sets Code and Message together from one
			// -show_error object, or leaves both zero, and never one
			// without the other (media.go's output).
			//
			// An empty Message is what -max_pixels and -max_alloc's own
			// refusal produces: the document ffprobe was printing is cut off
			// before -show_error's object, leaving nothing to parse (#206) —
			// verified against real ffprobe by TestIntegrationHonestOversizedFile
			// in internal/media/integration_test.go, not assumed. That shape
			// cannot be told apart from a crafted file tripping the same
			// ceiling, but it is also what an honestly oversized file — real
			// 8K content, not a fictional case — produces. The choice only
			// matters for a file the index already holds; for one it does
			// not, keepFile and dropFile write the same report entry and no
			// row either way (reconcile.go's applyProbes). Kept rather than
			// dropped, on the same "safer to be wrong about" rule as
			// ErrOutputTooLarge below: only a refusal ffprobe actually
			// explains, with something to say about it, still costs the file
			// its row.
			return keepFile, ReasonProbeRefusalUnexplained
		}
		return dropFile, truncateReason(probeErr.Error())

	case errors.Is(err, media.ErrOutputTooLarge):
		// Attributable to the file — ffprobe read it and had that much to say — but
		// kept rather than dropped: internal/media cannot tell a file crafted to
		// exhaust memory from one that honestly has that much to describe
		// (errors.go), and deleting a title the household may still be able to
		// watch is the worse thing to be wrong about. The empty-Message case above
		// is kept on this same rule.
		return keepFile, ReasonProbeOutputTooLarge

	case errors.Is(err, media.ErrNotRegularFile):
		// What the walk classified as a file has since become a symbolic link, a
		// named pipe, a device node or a directory — or a directory above it has
		// become a link out of the library root or a non-directory, either of
		// which os.Root refuses as it resolves and internal/media folds into
		// this same sentinel (#96 for the link, #326 for the non-directory).
		// The share is writable by the household, so this is an ordinary thing
		// to find rather than necessarily an attack; internal/media refuses it
		// on the descriptor it opened rather than on the name, so nothing
		// outside the root was read to reach here. Kept rather than dropped, on
		// the same rule as an unreadable file: a substitution says nothing
		// about the title that was there this morning.
		return keepFile, ReasonNotRegularFile

	case errors.Is(err, fs.ErrNotExist):
		// ENOENT is not only what a deleted file reports. An ffprobe binary
		// removed or replaced mid-scan surfaces the same way through exec — when
		// memlimit's trampoline isn't in front of it. With #212's trampoline
		// enabled, cmd.Start always succeeds (the process started is the
		// trampoline's own binary, which exists by definition), and a missing or
		// unexecutable ffprobe instead fails inside Dispatch's own exec and
		// arrives as ErrProbeMemoryLimitFailed, below — this branch is now only
		// reachable through a library root gone from under the walk. Either way
		// this is the one disposition that deletes a row without reporting
		// anything, so getting it wrong would silently empty a root. Confirm the
		// file itself is gone before believing it.
		//
		// Every deleted file now arrives here, where the lstat this pass used to
		// run before each probe would once have caught it first.
		if _, statErr := os.Lstat(path); statErr == nil {
			return abortRoot, ""
		}
		return forgetFile, ""

	case errors.Is(err, media.ErrNotReadableByChild):
		// Ahead of fs.ErrPermission, which internal/media wraps alongside it:
		// the narrower reason names the fix, a mode the media tools' identity
		// can read. Kept for the same reason as any unreadable file, and never
		// abortRoot: one file the household chmod'd is not the machine (#780).
		return keepFile, ReasonNotReadableByChild

	case errors.Is(err, fs.ErrPermission):
		return keepFile, ReasonUnreadableFile

	case errors.Is(err, context.DeadlineExceeded):
		// The per-probe deadline, not the scan's — a scan-wide cancellation
		// matches context.Canceled above. A wedged mount costs one timeout per
		// file rather than the library.
		return keepFile, ReasonProbeTimedOut

	case errors.Is(err, media.ErrUIDRangeQuarantined):
		// Every child uid of the configured range is quarantined: the kill helper
		// cannot clear what finished runs left under them, so no probe can be
		// given a uid and every remaining file in the root would fail the same
		// way. A fact about the machine, not the file, so it stops the root
		// instead of filing one unreadable-file report per file (#1206).
		return abortRoot, ""

	case errors.Is(err, media.ErrMalformedOutput), errors.Is(err, media.ErrProbeInterrupted),
		errors.Is(err, media.ErrProbeMemoryLimitFailed):
		// This ffprobe is not the one the package was written against, the
		// OOM killer took it, or #212's memory-limit trampoline could not run
		// it at all. internal/media's own documentation calls all three
		// reasons to stop a scan rather than to blame a title — the last one
		// especially: a mis-applied ceiling fails identically for every file
		// in the root, and reading that as a wave of refusals would empty the
		// whole library instead of the one root a bad deployment affects.
		return abortRoot, ""

	default:
		// Untested: reachable only through a Prober returning an error none
		// of the cases above recognises, which real ffprobe never does —
		// every failure internal/media reports classifies into one of them.
		// Forcing this arm from outside the package needs a fake Prober, and
		// the repo's convention is no test seams for production interfaces,
		// so this is left as the same safe default as the cases it echoes
		// rather than demonstrated directly.
		return keepFile, ReasonUnreadableFile
	}
}

// probeResult is what the probe pass learned about one file.
type probeResult struct {
	// info is what ffprobe read, valid only when indexed is true.
	info media.Info
	// indexed is whether this file gets a media_file row written from info.
	indexed bool
	// present is whether the file counts as still on the mount. A file that is
	// present but not indexed keeps whatever row it already had.
	present bool
	// reason is why it could not be probed, and is empty when it was.
	reason string
}

// acquireSlot waits until it can put a token into slots, the channel that
// bounds how many of a pass's workers run at once, or until ctx is done, and
// reports whether the caller may start a worker. A worker started on true gives
// its slot back with <-slots when it finishes; on false the caller starts no
// worker and stops queueing. The probe, thumbnail and subtitle passes all
// launch their workers through it.
//
// Both cases of the select can be ready at once, and Go picks between them at
// random — so a slot may have just been taken when ctx is already done, and is
// then abandoned, with no worker started to give it back. That is why ctx.Err
// is asked after the select rather than read from whichever case fired.
// Harmless rather than a leak: nothing else waits on slots, and each pass
// drops the channel once its workers have been waited on.
func acquireSlot(ctx context.Context, slots chan<- struct{}) bool {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
	}
	return ctx.Err() == nil
}

// probeAll runs ffprobe over every file in targets, bounded to
// Options.ProbeConcurrency at a time, and returns one result per file keyed by
// its relative path. The map is complete only when the error is nil; on either
// failure path it is discarded along with whatever it had reached.
//
// It returns an error only when the failure is the machine's rather than any
// file's, in which case the caller abandons the root without removing anything.
// A file that individually failed comes back as a probeResult saying so.
//
// A target is taken as the walk left it and is not re-examined before it is
// handed over, so a file deleted or substituted since then is discovered by its
// probe failing. That is the only place the distinction can be drawn honestly:
// internal/media rules on either the descriptor it opened or, for a component
// above the last that has become a link out of the root, os.Root's own refusal
// to resolve the name at all — where anything decided here would be a
// statement about a name that was true the moment before.
//
// The probes run concurrently and every database write happens afterwards on the
// caller's goroutine. The index has a single writer connection, so concurrent
// upserts would only queue behind each other; serialising them keeps the
// counters and the writes in one fixed order instead of a racing one.
//
// That order is the walk's own, and the walk does not sort: walkRoot visits
// entries in whatever order the filesystem returns them, so the fan-out here —
// which file a child is forked for first, and the order the probes' own log
// lines come out in — follows the mount rather than the alphabet. The report is
// put in path order later, by dedupeFindings, and not by anything here.
func (s *Scanner) probeAll(ctx context.Context, root string, targets []walkedFile) (map[string]probeResult, error) {
	results := make(map[string]probeResult, len(targets))

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		aborted error
		slots   = make(chan struct{}, s.probeConcurrency)
	)

	// Derived so that the first machine-level failure stops the workers that
	// have not started yet, rather than paying a timeout per remaining file on
	// an ffprobe that is already known to be broken.
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	for _, target := range targets {
		// A refusal means either the caller cancelled or a worker aborted.
		// Either way there is nothing to gain by queueing the rest. The slot a
		// refusal may leave taken is acquireSlot's to explain.
		//
		// Untested: a refusal while waiting, from a black-box test, means
		// holding every one of probeConcurrency's slots full until an
		// abortRoot classification lands and calls cancel(), which needs
		// control over goroutine scheduling this package has no seam for. A
		// fixed delay in a fake Prober would only make the race more likely,
		// not deterministic.
		if !acquireSlot(probeCtx, slots) {
			break
		}

		wg.Go(func() {
			defer func() { <-slots }()

			// The walk's classification is not trusted, and it is not
			// re-checked here either. internal/media opens the file beneath the
			// root itself, decides on the descriptor it got rather than on the
			// name, and cannot be made to wait on a named pipe — so the check
			// lives in the one place that also does the open, instead of being
			// asserted twice and closed nowhere.
			info, err := s.prober.Probe(probeCtx, root, target.relPath)

			mu.Lock()
			defer mu.Unlock()

			if err == nil {
				results[target.relPath] = probeResult{info: info, indexed: true, present: true}
				return
			}

			// Composed only here: classifyProbeFailure is the one consumer of an
			// absolute path, and only on its fs.ErrNotExist branch.
			path := filepath.Join(root, filepath.FromSlash(target.relPath))

			disposition, reason := classifyProbeFailure(err, path)
			switch disposition {
			case abortRoot:
				if aborted == nil {
					aborted = err
					cancel()
				}
			case dropFile:
				results[target.relPath] = probeResult{reason: reason}
			case forgetFile:
				results[target.relPath] = probeResult{}
			case keepFile:
				results[target.relPath] = probeResult{present: true, reason: reason}
			}
		})
	}

	wg.Wait()

	switch {
	case aborted != nil:
		return nil, aborted
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	return results, nil
}
