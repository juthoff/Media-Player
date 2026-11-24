package scanner

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// subtitleExtension is what a cached WebVTT file's name ends in, on
// thumbnailExtension's terms: subtitleName builds a name out of an identifier
// and this, and the sweep recognises one by stripping it off again.
const subtitleExtension = ".vtt"

// subtitleTempGlob matches the half-written subtitles writeAtomically leaves
// behind when a process dies between its createTemp and its rename —
// thumbnailTempGlob for the subtitle cache, composed the same way and for the
// same reason.
const subtitleTempGlob = library.PrefixSubtitle + "_*" + subtitleExtension + ".*"

// conversionWriteGrace bounds the write that records a root's conversions
// once the scan's own context has been cancelled. A converted subtitle's name
// cannot be recomputed from its row — it is derived from the converted bytes —
// so a shutdown that lost the names would cost the next scan every conversion
// this one finished; the write is made under its own short deadline instead,
// which is a few row updates on the local disk.
const conversionWriteGrace = 10 * time.Second

// conversionFailedPrefix starts the unsupported_reason a track earns when
// ffmpeg refused it, to be told apart from a codec verdict's "unsupported
// subtitle codec" by anything that reads the column. Stored rows carry it and
// recordedFailure matches on it, so changing it retries every recorded failure
// once.
const conversionFailedPrefix = "conversion failed: "

// subtitleJob is one track the conversion pass has to see to: an embedded
// stream of a media file, or a sidecar file beside one.
type subtitleJob struct {
	// fileID and fileRelPath identify the media file the track belongs to.
	fileID, fileRelPath string
	// streamIndex is the embedded track's ffprobe stream number. Meaningless
	// when sidecarRelPath is set.
	streamIndex int
	// sidecarRelPath is the sidecar file's own root-relative path, and codec
	// the format its extension named. Both empty for an embedded track.
	sidecarRelPath, codec string
	// name is the cached file the row already names, or nil.
	name *string
}

// sidecar reports whether the job is a sidecar file rather than a stream.
func (j subtitleJob) sidecar() bool { return j.sidecarRelPath != "" }

// attrs are the log attributes that identify the job: the library, the media
// file's relative path, and the stream index or the sidecar's own path —
// whichever applies, never both. The mount is never among them, and neither
// is a cached name, which is the capability that fetches the file.
func (j subtitleJob) attrs(lib library.Library) []any {
	attrs := []any{"library", lib.Name, "file", j.fileRelPath}
	if j.sidecar() {
		return append(attrs, "sidecar", j.sidecarRelPath)
	}
	return append(attrs, "track", j.streamIndex)
}

// conversionFailure says whether a failed conversion is a fact about the
// track worth recording on its row, and if so what to record.
//
// Recorded: ffmpeg ran and refused the file (*media.ExtractError), it exited
// cleanly without writing WebVTT (ErrNoWebVTT), it wrote more than the cap
// (ErrConvertTooLarge), or the sidecar had grown past the size cap
// (ErrSidecarTooLarge). Each is what the bytes are, and would be the same next
// scan; retrying every scan would hand a file planted on the share a bounded
// but real cost per track per scan, multiplied by the tracks it carries. The
// row keeps the reason until its fingerprint moves, which is when the bytes
// have changed.
//
// Not recorded, so retried next scan: a deadline, a signal, the memory-limit
// trampoline failing to start ffmpeg, a file that could not be opened. Each is
// a fact about the machine or the mount on this run, and a wedged share must
// not mark a library's subtitles failed until every file is touched.
func conversionFailure(err error) *string {
	var extractErr *media.ExtractError
	switch {
	case errors.As(err, &extractErr),
		errors.Is(err, media.ErrNoWebVTT),
		errors.Is(err, media.ErrConvertTooLarge),
		errors.Is(err, media.ErrSidecarTooLarge):
		// The sentinels' text and ExtractError's status name no path, on the
		// rule media's own errors state, so the reason is safe to store beside
		// a track's row.
		reason := conversionFailedPrefix + err.Error()
		return &reason
	}
	return nil
}

// recordedFailure reports whether reason, as a track's row stores it, is a
// failed conversion conversionFailure recorded rather than a codec verdict.
// Only the former keeps a track off the work list on its row's say-so: a
// stored verdict reflects the convertible codecs of the build that probed it,
// so the pass asks media.WebVTTUnsupportedReason instead, and a track indexed
// before the list widened converts on the next scan of its unchanged file,
// the conversion's write clearing the stale reason (#676).
func recordedFailure(reason *string) bool {
	return reason != nil && strings.HasPrefix(*reason, conversionFailedPrefix)
}

// convertSubtitles makes sure every text subtitle track of every file in
// indexed has a cached WebVTT file or a recorded reason it has none, names it
// on its row, and adds every name it converted or found to produced for the
// sweep to spare (#607, ADR 0019).
//
// thumbnailAll's shape, with one difference that decides everything else: a
// subtitle's name is derived from the converted bytes rather than from the
// file's identity, so it cannot be computed from a row without converting.
// The cache hit is therefore "the row names a file and the file is there",
// one stat per row per scan, and the work list is every track whose row
// names nothing and records no failed conversion —a new file, a changed one whose name
// the storage layer cleared with its fingerprint, or one whose last attempt
// failed for a reason about the run rather than the track — plus every row
// whose named file has gone from the cache, which is the same self-healing
// thumbnailAll has. A bitmap track is never on the list: it is skipped on
// media.WebVTTUnsupportedReason's verdict from the codec, asked here rather
// than read from the row, so a row that predates that column is never forked
// for either; a stale stored verdict does not keep a track off the list (see
// recordedFailure). Nor is a track whose row records a failed conversion,
// until its file changes — see conversionFailure.
//
// It runs after discoverSubtitles, so the sidecar rows it reads are this
// scan's, and after the probe pass, so the track rows are too. The two reads
// are one query each per root; a root with nothing to convert costs those and
// a stat per named row, and never a write. Conversions share the thumbnail
// pass's concurrency bound and the same reasoning: a child that is CPU-bound
// on a Pi that may be range-serving a film.
//
// Failures are thumbnailAll's policy where the failure says nothing about the
// track, and a recorded reason where it does; either way a track that could
// not be converted is logged without its would-be name and without the mount,
// and is never a finding or a failed root. What does fail the root is an
// index that will not read or write, returned bare like every error past
// applyProbes' first write.
//
// A scan cancelled before the pass begins converts nothing, writes nothing
// and returns nil, since the caller is shutting down. One cancelled part way
// through starts no further conversion, waits for the workers in flight, and
// still records what they finished — under conversionWriteGrace rather than
// the scan's own context — because a name this run does not write is a
// conversion the next run repeats.
func (s *Scanner) convertSubtitles(
	ctx context.Context,
	lib library.Library,
	indexed map[string]library.MediaFile,
	produced map[string]struct{},
) error {
	if s.subtitleConverter == nil || ctx.Err() != nil {
		return nil
	}
	// New applies the same rule, so a refusal here is a Scanner built around
	// it; checked once rather than discovered per track inside a worker.
	if err := library.ValidateSubtitleIDKey(s.subtitleIDKey); err != nil {
		return err
	}

	tracks, err := s.db.SubtitleTracks().ListByLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}
	sidecars, err := s.db.SidecarSubtitles().ListByLibrary(ctx, lib.ID)
	if err != nil {
		return err
	}

	// Sorted so two scans of one unchanged library convert and log in the
	// same order: by file, then the embedded tracks in stream order, then the
	// sidecars in path order, which is how the two reads already return them.
	var jobs []subtitleJob
	for _, relPath := range slices.Sorted(maps.Keys(indexed)) {
		file := indexed[relPath]
		for _, track := range tracks[file.ID] {
			if media.WebVTTUnsupportedReason(track.Codec) != nil || recordedFailure(track.UnsupportedReason) {
				continue
			}
			jobs = append(jobs, subtitleJob{fileID: file.ID, fileRelPath: relPath,
				streamIndex: track.Index, name: track.WebVTTName})
		}
		for _, sub := range sidecars[file.ID] {
			if sub.UnsupportedReason != nil {
				continue
			}
			jobs = append(jobs, subtitleJob{fileID: file.ID, fileRelPath: relPath,
				sidecarRelPath: sub.RelativePath, codec: sub.Codec, name: sub.WebVTTName})
		}
	}
	if len(jobs) == 0 {
		return nil
	}

	if err := os.MkdirAll(s.subtitleDir, thumbnailDirMode); err != nil {
		// One line for the whole root, on thumbnailAll's reasoning.
		s.logger.WarnContext(ctx, "could not create the subtitle cache directory", "error", err)
		return nil
	}
	cache := tightenCacheDir(ctx, s.logger, s.subtitleDir, subtitleWords)
	if cache == nil {
		// A foreign owner or a directory that would not open, warned about
		// inside; nothing is converted into it.
		return nil
	}
	// Closed after wg.Wait below, on thumbnailAll's reasoning: every worker
	// writing through cache is waited on before the function returns.
	defer cache.Close()

	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, s.thumbnailConcurrency)
		// trackResults and sidecarResults collect this run's results for the
		// two writes after the loop, under mu like produced.
		trackResults   []library.TrackConversion
		sidecarResults []library.SidecarSubtitle
	)
	// record files one job's outcome — a name, or the reason there is none —
	// for the write after the loop.
	record := func(job subtitleJob, name, reason *string) {
		mu.Lock()
		defer mu.Unlock()
		if job.sidecar() {
			sidecarResults = append(sidecarResults, library.SidecarSubtitle{
				MediaFileID: job.fileID, RelativePath: job.sidecarRelPath,
				WebVTTName: name, UnsupportedReason: reason})
			return
		}
		trackResults = append(trackResults, library.TrackConversion{
			MediaFileID: job.fileID, StreamIndex: job.streamIndex,
			WebVTTName: name, UnsupportedReason: reason})
	}

	for _, job := range jobs {
		// The cache hit, and the reason a rescan is nearly free: the row names
		// a file and the file is there. Under the mutex for thumbnailAll's
		// reason — a worker may be recording its result.
		if job.name != nil {
			// Through cache, never by path, for thumbnailAll's reason (#709).
			if _, err := cache.Stat(subtitleName(*job.name)); err == nil {
				mu.Lock()
				produced[*job.name] = struct{}{}
				mu.Unlock()
				continue
			}
		}

		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		// A slot taken in the same instant as a cancel is abandoned here, which
		// is harmless on thumbnailAll's reasoning: nothing else waits on slots.
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()

			var out []byte
			var err error
			if job.sidecar() {
				out, err = s.subtitleConverter.ConvertSidecar(ctx, lib.Path, job.sidecarRelPath, job.codec)
			} else {
				out, err = s.subtitleConverter.ConvertTrack(ctx, lib.Path, job.fileRelPath, job.streamIndex)
			}
			if err != nil {
				// Only Canceled is swallowed, on thumbnailAll's rule.
				if errors.Is(err, context.Canceled) {
					return
				}
				s.logger.WarnContext(ctx, "could not convert a subtitle",
					append(job.attrs(lib), "error", withoutPath(err))...)
				if reason := conversionFailure(err); reason != nil {
					record(job, nil, reason)
				}
				return
			}
			name, err := library.SubtitleID(s.subtitleIDKey, media.WebVTTRecipe, out)
			if err != nil {
				// Unreachable after the check above: the key's length is all
				// SubtitleID tests, and the slice is the caller's to keep.
				s.logger.WarnContext(ctx, "could not name a converted subtitle",
					append(job.attrs(lib), "error", err)...)
				return
			}
			// Two workers minting one name — two identical sidecars — race
			// harmlessly here: each writes a temporary file and renames it over
			// the other's, and the bytes are the same bytes.
			if err := writeAtomically(cache, subtitleName(name), out); err != nil {
				s.logger.WarnContext(ctx, "could not write a subtitle to the cache",
					append(job.attrs(lib), "error", withoutPath(err))...)
				return
			}
			// Debug rather than info: a first scan writes one per track, which
			// is the grain an operator reads only when chasing one file.
			s.logger.DebugContext(ctx, "converted a subtitle", job.attrs(lib)...)

			mu.Lock()
			produced[name] = struct{}{}
			mu.Unlock()
			record(job, &name, nil)
		}()
	}

	wg.Wait()

	// The results are written after every worker is done rather than by each,
	// so a root costs at most one write per table and the single writer is
	// taken once. Under a context of their own, for conversionWriteGrace's
	// reason: a scan cancelled part way through has still finished what the
	// workers in flight were converting, and losing those names would repeat
	// the conversions next run.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), conversionWriteGrace)
	defer cancel()
	if err := s.db.SubtitleTracks().RecordConversions(writeCtx, trackResults); err != nil {
		return err
	}
	return s.db.SidecarSubtitles().RecordConversions(writeCtx, sidecarResults)
}

// subtitleName returns the name, within the subtitle cache, the WebVTT file
// with this identifier is cached under, on thumbnailName's terms: a flat
// directory reached through the root tightenCacheDir hands back, and a name
// that is safe only because every identifier reaching it was minted by
// library.SubtitleID.
func subtitleName(id string) string {
	return id + subtitleExtension
}

// sweepSubtitles deletes every cached subtitle no row names any more, and
// every half-written one it finds — sweepThumbnails for the subtitle cache,
// with the referenced set read from both subtitle tables through
// WebVTTRepo.ReferencedNames. Everything sweepThumbnails says about reading
// first, the produced set and never failing the scan holds here unchanged.
func (s *Scanner) sweepSubtitles(ctx context.Context, produced map[string]struct{}) {
	if s.subtitleDir == "" {
		return
	}
	referenced, err := s.db.WebVTTs().ReferencedNames(ctx)
	if err != nil {
		s.logger.WarnContext(ctx,
			"could not read which subtitles are still in use; the cache was not swept",
			"error", err)
		return
	}
	s.sweepCache(ctx, cacheShape{
		dir: s.subtitleDir, prefix: library.PrefixSubtitle, extension: subtitleExtension,
		tempGlob: subtitleTempGlob, noun: "subtitle",
	}, referenced, produced)
}

// SweepSubtitleLitter removes the half-written subtitles in dir and reports
// how many it took — SweepThumbnailLitter for the subtitle cache, called from
// cmd/mediaserver at the same point and for the same reason.
func SweepSubtitleLitter(dir string) int {
	return sweepLitter(dir, subtitleTempGlob, foreignCacheDirOwner)
}
