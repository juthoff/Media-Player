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
// stay unplayable forever.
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
	// already holds for it alone. The failure said nothing about the file's
	// content, so it must not cost the household a title.
	keepFile disposition = iota
	// dropFile records the file in the report and lets the removal pass take
	// its index entry. ffprobe read the file and refused it: it is not a title.
	dropFile
	// forgetFile drops the file with no report entry. It disappeared between
	// the walk and the probe, which the removal pass already describes.
	forgetFile
	// abortRoot stops the scan of this root without removing anything. The
	// fault is in the machine rather than in any file.
	abortRoot
)

// classifyProbeFailure decides what one file's probe error means. path is the
// absolute path that was probed, which one branch has to check for itself.
//
// The whole policy is here rather than spread through the probe loop, because
// what separates these cases is not obvious from any one of them and getting one
// wrong is silent: the difference between dropFile and keepFile is the
// difference between a scan that tidies up after a deleted file and a scan that
// deletes a title because a mount was busy for a moment.
//
// The reason it returns is API text, persisted and served, so the only dynamic
// one is the message inside a *media.ProbeError — which internal/media composes
// from ffprobe's -show_error object precisely so that it is safe this far out.
// Every other reason is a constant, because every other error value in this
// switch renders with a Go package prefix.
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

	case errors.As(err, &probeErr):
		return dropFile, truncateReason(probeErr.Error())

	case errors.Is(err, media.ErrOutputTooLarge):
		// Attributable to the file — ffprobe read it and had that much to say —
		// but the file is kept rather than dropped. internal/media's package
		// documentation groups this with the machine-level failures while its
		// errors.go calls it a file crafted to exhaust memory; between two
		// readings, the one that does not delete a title the household may still
		// be able to watch is the safer to be wrong about.
		return keepFile, ReasonProbeOutputTooLarge

	case errors.Is(err, fs.ErrNotExist):
		// ENOENT is not only what a deleted file reports. An ffprobe binary
		// removed or replaced mid-scan surfaces the same way through exec, and
		// so does a mount collapsing under the walk, since ENOTDIR maps here
		// too — and this is the one disposition that deletes a row without
		// reporting anything, so getting it wrong would silently empty a root.
		// Confirm the file itself is gone before believing it.
		if _, statErr := os.Lstat(path); statErr == nil {
			return abortRoot, ""
		}
		return forgetFile, ""

	case errors.Is(err, fs.ErrPermission):
		return keepFile, ReasonUnreadableFile

	case errors.Is(err, context.DeadlineExceeded):
		// The per-probe deadline, not the scan's — a scan-wide cancellation
		// matches context.Canceled above. A wedged mount costs one timeout per
		// file rather than the library.
		return keepFile, ReasonProbeTimedOut

	case errors.Is(err, media.ErrMalformedOutput), errors.Is(err, media.ErrProbeInterrupted):
		// This ffprobe is not the one the package was written against, or the
		// OOM killer took it. internal/media's own documentation calls these
		// reasons to stop a scan rather than to blame a title.
		return abortRoot, ""

	default:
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

// probeAll runs ffprobe over every file in targets, bounded to
// Options.ProbeConcurrency at a time, and returns one result per file keyed by
// its relative path. The map is complete only when the error is nil; on either
// failure path it is discarded along with whatever it had reached.
//
// It returns an error only when the failure is the machine's rather than any
// file's, in which case the caller abandons the root without removing anything.
// A file that individually failed comes back as a probeResult saying so.
//
// The probes run concurrently and every database write happens afterwards on the
// caller's goroutine. The index has a single writer connection, so concurrent
// upserts would only queue behind each other; serialising them keeps the
// counters, the log and the report in path order instead.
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
		select {
		case slots <- struct{}{}:
		case <-probeCtx.Done():
			// Either the caller cancelled or a worker aborted. Either way there
			// is nothing to gain by queueing the rest.
		}
		// Both cases above can be ready at once, and Go picks between them at
		// random — so a slot may have just been taken and is then abandoned
		// here, with no worker started to give it back. Harmless rather than a
		// leak: nothing else waits on this channel, and it is dropped below.
		if probeCtx.Err() != nil {
			break
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()

			path := filepath.Join(root, filepath.FromSlash(target.relPath))

			// Re-checked here rather than trusted from the walk. The walk
			// classified this entry minutes ago on a share anyone can write to,
			// and internal/media re-opens by path — so between the two, a file
			// can become a symbolic link pointing outside the root, whose
			// contents would then be indexed under an in-root path. An lstat
			// immediately before the probe does not close the window, but it
			// narrows it from the length of a scan to the length of one open.
			if info, statErr := os.Lstat(path); statErr != nil || !info.Mode().IsRegular() {
				mu.Lock()
				defer mu.Unlock()

				if statErr != nil && errors.Is(statErr, fs.ErrNotExist) {
					results[target.relPath] = probeResult{}
					return
				}
				results[target.relPath] = probeResult{present: true, reason: ReasonNotRegularFile}
				return
			}

			info, err := s.prober.Probe(probeCtx, path)

			mu.Lock()
			defer mu.Unlock()

			if err == nil {
				results[target.relPath] = probeResult{info: info, indexed: true, present: true}
				return
			}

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
		}()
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
