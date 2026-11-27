package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
)

// defaultThumbnailConcurrency is how many frames are extracted at once.
//
// One, where defaultProbeConcurrency is two, and the halving is deliberate.
// ffprobe reads a header; ffmpeg seeks into the file, decodes a frame and scales
// it, which costs an order more memory and CPU for a whole second rather than
// milliseconds. The deployment target is a Pi 4 with a gigabyte that may be
// range-serving a film while this runs, and a stuttering stream is a worse
// outcome than a first scan that takes longer.
//
// The work is also not the same shape as a probe's. A probe is dominated by SMB
// latency, so a second worker buys most of what parallelism has to offer; a
// decode is dominated by this machine's CPU, where a second worker buys the
// contention it causes.
const defaultThumbnailConcurrency = 1

// thumbnailExtension is what a cached frame's name ends in.
//
// A constant because two passes take it apart from opposite ends: thumbnailName
// builds a name out of an identifier and this, and the sweep recognises one by
// stripping it off again.
const thumbnailExtension = ".jpg"

// thumbnailFileMode is the permission on a cached image.
//
// 0640 rather than the 0600 the signing key takes: this is a cache of frames out
// of files the household can already read, so the group that internal/storage
// deliberately admits to the data directory may read these too. The bytes are
// not a credential. The name is, since ADR 0010 — it is the image id, which is
// the whole of getImage's authentication — and thumbnailDirMode already lets
// that same group list every name. Withholding the frame from a reader who can
// list its name would withhold nothing, because the id is a capability to
// exactly this file and no other; ADR 0012 accepts the listing on that
// argument. The argument runs one way only: this mode may stay group-readable
// while thumbnailDirMode admits the group, and narrowing it to 0600 without
// narrowing the directory to match would make the group a reader of names who
// is not a reader of frames, which reopens #354.
const thumbnailFileMode = 0o640

// thumbnailDirMode is the permission on the cache directory, and matches the
// floor internal/storage holds the data directory to. It is masked by the
// process umask like any other, which cmd/mediaserver sets, and it is only
// what os.MkdirAll is asked for — asking is not enough on a directory that
// already exists, which MkdirAll leaves exactly as it found. tightenThumbnailDir
// is what enforces the floor on that path too.
const thumbnailDirMode = 0o750

// thumbnailAll makes sure every file in current has a cached thumbnail, and
// returns the image identifier of each one that does, keyed by media file
// identifier.
//
// Keyed by identifier rather than by relative path because the two title passes
// hold the file at the line where the image is assigned, and because the series
// path spells a relative path two ways — the root-relative key of current, and
// the folder-stripped form handed to the parser. A key with one spelling cannot
// be looked up with the other by mistake.
//
// The identifier is derived from the file's own identity — library, path, size
// and modification time — together with the recipe internal/media extracted it
// under. So it is computable from a row this pass already holds, without opening
// anything, and deciding whether the work is already done costs one stat. That
// is the whole of what "rescanning does not redo the work" means here: an
// unchanged file yields the identifier it yielded last time, the file behind it
// is found, and no ffmpeg runs.
//
// It is self-healing in the direction that matters, with one honest limit. A
// cache directory somebody emptied, or a single image deleted, is extracted
// again on the next scan — but only if that extraction succeeds. When it does
// not, the row keeps the identifier it had and does point at a file that is not
// there, which is the better of the two available wrongs: the alternative is
// clearing a picture that the next successful scan would put back.
//
// Nothing here removes a cached frame, and that is a division of labour rather
// than a gap. This pass only ever adds: it derives a name, and if no file stands
// at it, it makes one. sweepThumbnails only ever removes, reading the rows to
// find out what is still spoken for. The two never run at once — one scan runs
// at a time, and the sweep runs after the last root's extractions have been
// waited on — which is what lets each of them ignore the other entirely.
//
// A frame that could not be grabbed returns no error, and that is the policy
// rather than an omission: it costs its title a thumbnail and must never cost
// the household the title itself, let alone the root. Failures are logged and
// the path is simply absent from the map, which leaves whatever the index
// already held for it standing. The one error it does return is thumbnailID's,
// for a key it refuses: that is no single file's failure but every file's, and
// one this pass cannot even name a frame under, so the loop stops, the workers
// already started are waited on, and what they produced comes back with the
// error for the caller to fail the root on. New refuses any such key, so
// nothing reaches this in practice.
//
// A file whose container this server cannot demux is skipped before ffmpeg is
// forked at all, because a refusal caches nothing and would be repeated on every
// later scan.
//
// A file whose declared frame is larger than this server will decode is skipped
// on the same terms, and for a reason that is about the machine rather than the
// file: a geometry is read from a header without decoding anything, so a small
// file can ask for buffers a Pi cannot hold. "Larger" is measured in bytes
// rather than in pixels, so the row's pix_fmt and sample depth decide it
// alongside its width and height: two files declaring the identical frame are
// not equally expensive, and the deeper or less subsampled of them is admitted
// at fewer pixels. A row with no pix_fmt, or one internal/media does not
// recognise, is admitted at the pixel ceiling exactly as it was before those
// columns existed.
//
// Unlike the container skip above, this one is not silent, but it is not
// logged per file either: a mis-encode declaring an implausible frame, or a
// crafted file planted on the share, is worth a household's attention, and a
// per-file line or an unmatched_file row — the file is indexed, placed and
// playable, it simply has no cached frame — would both be the wrong grain for
// it. What each skip does instead is add to a running count this method logs
// once, in a single aggregated line for the whole root, after every file has
// been considered (#209).
//
// A file whose runtime cannot place a frame is skipped for the same reason it is
// not guessed at in internal/media: the runtime is what fixes the offset, and
// without a usable one there is nowhere honest to seek to. That covers a file
// nobody probed and one whose container reported a runtime no frame can sit in;
// runtimeOf draws the line. Unlike a failed extraction, a skip is silent — there
// is nothing an operator could do about a container that describes itself that
// way.
//
// A file with no selected video stream — no video track at all, or every video
// track the probe read as cover art — is skipped rather than handed to Extract
// with nothing for its -map to target. Before #207 there was no such row to
// distinguish: the extraction pass picked its own stream independently of the
// probe, so a file like this still reached ffmpeg, at a process and a warning
// every scan for an audio-only file, or a decode from a stream the probe had
// already excluded for a file whose "video" was cover art.
//
// The extractions run concurrently and every write to the map happens under the
// mutex. Nothing here touches the database — the identifiers are handed to the
// title passes, which are what write them.
//
// A cancelled scan stops the loop and returns what it has rather than erroring:
// the caller is shutting down, the titles it has already got are still worth
// writing, and a worker that was interrupted is deliberately not logged.
func (s *Scanner) thumbnailAll(
	ctx context.Context,
	lib library.Library,
	current map[string]library.MediaFile,
) (map[string]string, error) {
	images := make(map[string]string, len(current))
	if s.thumbnailer == nil {
		// This deployment has no ffmpeg. The scan indexes normally and generates
		// nothing; the warning was written once at startup rather than once per
		// file here.
		return images, nil
	}

	if err := os.MkdirAll(s.thumbnailDir, thumbnailDirMode); err != nil {
		// One line for the whole root rather than one per file: if the cache
		// directory cannot be created, every extraction below would fail
		// identically and the reason is the same for all of them.
		s.logger.WarnContext(ctx, "could not create the thumbnail cache directory",
			"error", err)
		return images, nil
	}
	// MkdirAll is a no-op on a directory that already exists, so a cache restored
	// from a snapshot, or created by an earlier build under a looser umask, keeps
	// whatever mode it carries — tightenThumbnailDir is what checks for that
	// rather than trusting the mode just asked for.
	cache := tightenThumbnailDir(ctx, s.logger, s.thumbnailDir)
	if cache == nil {
		// Warned about inside; one line for the whole root, as above.
		return images, nil
	}
	// Closed after wg.Wait below has returned: deferred calls run after the
	// function body, and every worker writing through cache is waited on there.
	defer cache.Close()

	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		slots = make(chan struct{}, s.thumbnailConcurrency)
		// oversizedGeometry counts files skipped by the DecodableGeometry check
		// below, for the one aggregated line logged after the loop rather than
		// a line per file (#209). Read only after the loop below has finished —
		// every increment happens on this method's own goroutine, before any
		// extraction worker is started, so no lock guards it the way images and
		// mu do.
		oversizedGeometry = 0
		// keyErr is thumbnailID's error if the key was refused, which ends the
		// loop. Written only on this method's own goroutine, like
		// oversizedGeometry.
		keyErr error
	)

	// Sorted so that two scans of one unchanged library extract and log in the
	// same order, the same reason reconcileSeries sorts its folders.
	for _, relPath := range slices.Sorted(maps.Keys(current)) {
		file := current[relPath]
		duration, usable := runtimeOf(file.DurationSeconds)
		if !usable {
			continue
		}
		// Asked before forking rather than discovered afterwards. internal/media
		// refuses to demux anything outside the MP4 family, and a refusal caches
		// nothing — so a file this scan cannot get a frame from would be tried
		// again on every scan for the life of the library, at a process and a
		// warning each time. A row this server will not play is still indexed and
		// still reported, which is what makes such a file ordinary rather than
		// exceptional.
		if !media.ExtractableContainer(file.Container) {
			continue
		}
		// And asked before the identifier is derived or the cache is stat'ed, so
		// a file this server will not decode costs no work at all rather than a
		// hash and a syscall. The argv's -max_pixels is the backstop behind this
		// rather than the same bound: it stays maxDecodePixels unscaled, so a
		// header that understates itself is still refused above the pixel
		// ceiling — but the pix_fmt and depth narrowing below it happens only
		// here (#205). The dishonest case pays the repeat cost the container skip
		// above describes, every scan, for ever (#194).
		//
		// Both new columns are nil for every row probed before migration 0003,
		// which backfills nothing: such a row is admitted at the unscaled pixel
		// ceiling until a full scan or a size/mtime change sends it back through
		// needsProbe. An untouched library therefore keeps the pre-#205 answer
		// for a while.
		//
		// A file already cached under a build that had no such bound, or a
		// narrower one, keeps its picture for as long as its row still names it —
		// #205 widened that class rather than changing the argument: nothing
		// produced an identifier for it this run, so carryImage leaves the row
		// alone and the sweep spares a frame a row names. The decode that was
		// dangerous already happened, safely, once. An index rebuilt from empty
		// against a surviving cache is the exception, and the right one — there
		// the bound is applied to a file being indexed for the first time, and
		// the frame it declines to vouch for is swept by the next scan
		// sweepable admits rather than adopted.
		//
		// oversizedGeometry is counted rather than logged here: a library with
		// many such files would turn scan logs into noise at file grain, and an
		// unmatched_file row would be actively wrong for a file that is indexed,
		// placed and playable — it only lacks a cached frame. The single
		// aggregated line the count feeds, after this loop, is what a household
		// is meant to notice instead (#209).
		if !media.DecodableGeometry(file.Width, file.Height, file.PixFmt, file.BitsPerRawSample) {
			oversizedGeometry++
			continue
		}
		// A row with no selected video stream at all — no video track, or every
		// video track read as cover art — has nothing for Extract's -map to
		// target, on the same rule isCoverArt states: such a file reads as
		// carrying no video stream, not as carrying one this pass declines to
		// bound. Before #207 this fell through instead, with -map 0:V:0 left to
		// pick a stream this package never vetted — an audio-only file forced a
		// process and a warning every scan for nothing it could ever produce,
		// and a file whose only "video" was cover art the probe missed as
		// artwork could be decoded and cached from anyway.
		//
		// A row that predates 0004 is nil here too, on the same terms 0003's
		// columns above were: nothing backfills it, so jpeg-v2 invalidates
		// nothing for such a row until it is re-probed — no identifier is
		// produced, carryImage keeps the jpeg-v1 one, and the sweep spares the
		// frame it names. A full scan is what completes the bump.
		if file.VideoStreamIndex == nil {
			continue
		}
		// Read once, beside the check it depends on, rather than dereferenced
		// again wherever Extract is called below — the same reason relPath and
		// duration are already locals here rather than repeated field reads.
		streamIndex := *file.VideoStreamIndex
		id, err := thumbnailID(s.imageIDKey, file)
		if err != nil {
			// A key fault fails every file alike, so there is no point trying
			// the next one. Kept rather than returned so the workers already
			// started are still waited on below.
			keyErr = err
			break
		}
		name := thumbnailName(id)

		// The cache hit, and the reason a rescan is nearly free. Checked before
		// a slot is taken, so a library that is entirely cached never blocks on
		// the extraction bound at all.
		//
		// Under the mutex even though this runs on the loop's own goroutine: a
		// worker started for an earlier file may still be recording its result,
		// and two goroutines writing one map is a fatal error rather than a
		// stale read.
		//
		// Through cache, the directory tightenThumbnailDir checked, never by
		// path: a frame planted in whatever now sits at the path is no hit (#709).
		if _, err := cache.Stat(name); err == nil {
			mu.Lock()
			images[file.ID] = id
			mu.Unlock()
			continue
		}

		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		// Both cases can be ready at once and Go picks at random, so a slot may
		// have been taken and is then abandoned here with no worker to give it
		// back. Harmless rather than a leak, for the reason probeAll gives:
		// nothing else waits on this channel and it is dropped below.
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()

			image, err := s.thumbnailer.Extract(ctx, lib.Path, relPath, duration, streamIndex)
			if err != nil {
				// Only Canceled is swallowed. It means Shutdown stopped the scan,
				// so every worker in flight would report the same thing and a
				// restart would write one line per file. A deadline is the
				// opposite — a fact about this one file, and worth saying.
				if !errors.Is(err, context.Canceled) {
					// No path, on the rule the reasons table states: the library
					// and the title's own relative path are what identify it,
					// and the mount point is never disclosed. This one is a log
					// line rather than an unmatched_file row, for the reason
					// this method's own documentation gives. That includes
					// media.ErrExtractMemoryLimitFailed: unlike its probe-side
					// counterpart, it does not stop this pass — see that error's
					// own comment for why an extraction that never happened only
					// costs a picture, not the title's row.
					s.logger.WarnContext(ctx, "could not generate a thumbnail",
						"library", lib.Name, "file", relPath, "error", err)
				}
				return
			}
			if err := writeAtomically(cache, name, image); err != nil {
				// withoutPath, not the raw error: writeAtomically's failures are
				// os.PathError-shaped and render the temp file's name, which
				// is id-derived — since ADR 0010 the id is getImage's whole
				// authentication, and the same "no path in the log" rule
				// media.Extract's own errors already follow above applies to
				// it too.
				s.logger.WarnContext(ctx, "could not write a thumbnail to the cache",
					"library", lib.Name, "file", relPath, "error", withoutPath(err))
				return
			}

			mu.Lock()
			defer mu.Unlock()
			images[file.ID] = id
		}()
	}

	wg.Wait()

	// One line for the whole root rather than one per file, on the same
	// reasoning the cache-directory failure above is logged once: a declared
	// frame this large is either a mis-encode worth a household member's
	// attention or evidence of a crafted file, and worth surfacing, but a
	// library with many of them would turn per-file detail nobody acts on
	// per-file into log noise (#209). Guarded on the count so a root with
	// nothing to report — the ordinary case — logs nothing at all.
	if oversizedGeometry > 0 {
		s.logger.WarnContext(ctx, "files declare a frame larger than this server will decode",
			"library", lib.Name, "count", oversizedGeometry)
	}

	return images, keyErr
}

// thumbnailDirTightenMask is the set of bits tightenThumbnailDir reports and
// clears: group-write, plus everything belonging to anyone else. It is
// thumbnailDirMode read backwards, matching internal/storage's
// dataDirTightenMask for the same reason thumbnailDirMode itself matches
// dataDirMode — the two directories are held to the same floor.
//
// Not exported from internal/storage and not the same value by construction:
// this is thumbnailDirMode's complement, that package's is dataDirMode's, and
// the two only agree today because both modes are 0750. A change to either
// floor moves this mask on its own.
const thumbnailDirTightenMask fs.FileMode = 0o027

// tightenThumbnailDir reports a thumbnail cache directory the rest of the
// machine can get into, and then narrows it.
//
// os.MkdirAll cannot do this job: the mode it is given is masked by the
// process umask and ignored outright on a directory that already exists,
// which is the ordinary case for a data directory restored from a snapshot or
// carried over from an earlier build with a looser umask. Such a directory
// would otherwise keep a wide-open mode for the life of the install while
// thumbnailDirMode's comment claimed the opposite.
//
// This mirrors internal/storage's tightenDataDir — same floor, same mask, same
// warn-then-chmod shape — but does not refuse the scan the way that function
// can refuse a boot. A data directory anyone can write to lets a planted
// symlink or pipe stand in for the index or the signing key before this
// server ever opens them; a thumbnail cache anyone can write to only lets a
// household member with share access overwrite a frame under its own
// derivable name (see #202), which is content a later request would render
// rather than a path this process is about to follow. A cache anyone can
// read is the other half of the same exposure, and the newer finding (#354):
// since ADR 0010 each name in it is an image id, and an image id is
// getImage's whole authentication, so a listing is a list of live
// capabilities. ADR 0012 accepts that for the group the directory admits on
// purpose, because that group can read the frames the names fetch anyway; for
// anyone else the other-bits this function clears are what keeps the listing
// closed. Warning and narrowing what it can is the whole of the response a
// scan owes either risk; stopping the library from being indexed over them is
// not.
//
// Bits are cleared rather than the mode being forced to thumbnailDirMode, for
// the same reason tightenDataDir clears rather than forces: a directory an
// operator deliberately left narrower than 0750 is not a finding.
//
// It hands back the directory as an *os.Root to write through, or nil when the
// cache must not be written to: a directory owned by neither this process nor
// root (#705), whose owner keeps write through any chmod, or one that cannot
// be opened at all, which leaves no descriptor to write through (#709).
// thumbnailAll answers nil the way it answers a cache it could not create — a
// scan that produces no images rather than one that fails outright. A
// directory this process cannot chmod is logged, left as it is and still
// handed back: what stops a write there is the write itself. An open that
// fails still has the owner asked by path, since a foreign owner can withhold
// read on the directory, and that refusal is the line logged.
//
// Refusing to write is only a third of the answer to a foreign owner (#708):
// sweepCache will not list or unlink in such a directory either, and
// internal/api's openCachedFile will not serve from it, each asking its own
// copy of foreignCacheDirOwner.
func tightenThumbnailDir(ctx context.Context, logger *slog.Logger, dir string) *os.Root {
	return tightenCacheDir(ctx, logger, dir, thumbnailWords)
}

// cacheWords are the nouns tightenCacheDir's warnings name a cache by: the
// cache itself, one entry in it, and the identifier an entry is named with.
// Spelled out per cache rather than derived from one word, so a third cache
// cannot quietly inherit another's wording in a line two tests pin.
type cacheWords struct {
	// noun names the cache: "thumbnail" or "subtitle".
	noun string
	// entry names one cached file: "frame" or "subtitle".
	entry string
	// id names the identifier a file is stored under: "image id" or
	// "subtitle id".
	id string
}

// thumbnailWords and subtitleWords are the two caches' cacheWords.
var (
	thumbnailWords = cacheWords{noun: "thumbnail", entry: "frame", id: "image id"}
	subtitleWords  = cacheWords{noun: "subtitle", entry: "subtitle", id: "subtitle id"}
)

// tightenCacheDir is the warn-then-chmod tightenThumbnailDir documents, over
// either cache, with words naming the one it is given. The subtitle cache's
// exposure is the thumbnail cache's with the nouns changed — a name in it is
// the capability that fetches the file (ADR 0019 keeps a subtitle id keyed for
// exactly that reason), and a writer could replace a cached file under its
// name — so the two are held to the one floor and the one response.
//
// It returns the directory as an *os.Root, opened once and checked through that
// same descriptor, and every cache-hit stat and write of the pass goes through
// it (#709). A path re-resolved per write would follow whatever is renamed
// into place at dir after the check — a cache path that is a symlink into a
// parent another user can write is enough to swap the checked directory for
// theirs — where a descriptor stays on the directory that was checked. The
// sweep's readOwnedCacheDir and internal/api's openCachedFile hold the same
// line for listing, unlinking and serving.
//
// It returns nil, and the pass caches nothing, when the directory's owner is
// foreign (see foreignCacheDirOwner), when its descriptor cannot be stat-ed to
// learn the owner (#948), or when it cannot be opened at all. The last
// used to be reported usable, but there is no descriptor to write
// through, and a directory os.OpenRoot cannot open is one the sweep cannot
// list and getImage cannot serve from either. A failed chmod stays on the
// usable side; tightenThumbnailDir says why. The caller closes the root.
func tightenCacheDir(ctx context.Context, logger *slog.Logger, dir string, words cacheWords) *os.Root {
	// os.OpenRoot follows a dir that is itself a symlink, matching
	// tightenDataDir: a cache directory linked to another volume is an
	// ordinary deployment and the MkdirAll above has already followed it, so
	// refusing the link here would leave the real directory unusable to defend
	// a path this process trusts anyway. What the link resolves to is fixed
	// from here on — that is the point of holding the descriptor.
	root, err := os.OpenRoot(dir)
	if err != nil {
		// A foreign owner can withhold read (0333) so the open fails; stat
		// needs no read bit on dir itself, and the foreign warning is the more
		// useful of the two lines.
		if info, statErr := os.Stat(dir); statErr == nil {
			if uid, foreign := foreignCacheDirOwner(info.Sys()); foreign {
				warnForeignCacheDir(ctx, logger, dir, words, uid)
				return nil
			}
		}
		logger.WarnContext(ctx, "the "+words.noun+" cache directory could not be opened; nothing is "+
			"cached there this scan", "path", dir, "error", err)
		return nil
	}
	if !tightenCacheRoot(ctx, logger, root, dir, words) {
		root.Close()
		return nil
	}
	return root
}

// tightenCacheRoot opens a root tightenCacheDir already holds and runs
// checkCacheDir on the descriptor, so that function has one place to close the
// root on refusal. It reports whether the root may be written through.
func tightenCacheRoot(ctx context.Context, logger *slog.Logger, root *os.Root, dir string, words cacheWords) bool {
	noun := words.noun
	file, err := root.Open(".")
	if err != nil {
		// Unreachable short of a descriptor limit: OpenRoot has just opened the
		// same directory. Nothing was checked, so nothing is written.
		logger.WarnContext(ctx, "the "+noun+" cache directory could not be opened; nothing is "+
			"cached there this scan", "path", dir, "error", err)
		return false
	}
	defer file.Close()
	return checkCacheDir(ctx, logger, file, dir, words)
}

// cacheDirHandle is the part of the cache directory's open descriptor that
// checkCacheDir uses: *os.File in production, and a stub in the test that
// needs a Stat failure no real descriptor gives.
type cacheDirHandle interface {
	// Stat is fstat(2) on the descriptor.
	Stat() (fs.FileInfo, error)
	// Chmod is fchmod(2) on the descriptor.
	Chmod(mode fs.FileMode) error
}

// checkCacheDir is tightenCacheRoot's owner check and warn-then-chmod over the
// directory's own descriptor. It reports whether the root may be written
// through.
//
// A failed Stat is a refusal (#948): the owner was never checked, and an
// unchecked owner is not one that is fine — listOwnedRoot answers the same
// error in the sweep the same way. It is practically unreachable (a stat on a
// descriptor just opened), so refusing costs nothing. storage's tightenDataDir
// keeps its own, silent answer.
func checkCacheDir(ctx context.Context, logger *slog.Logger, file cacheDirHandle, dir string, words cacheWords) bool {
	noun := words.noun
	found, err := file.Stat()
	if err != nil {
		logger.WarnContext(ctx, "the "+noun+" cache directory could not be checked; nothing is "+
			"cached there this scan", "path", dir, "error", err)
		return false
	}
	// Ahead of the clean-mode return and the chmod, as in tightenDataDir: a
	// directory at 0700 owned by a third uid is clean by its mode and still
	// writable by its owner, and no chmod takes the owner's bits away.
	if uid, foreign := foreignCacheDirOwner(found.Sys()); foreign {
		warnForeignCacheDir(ctx, logger, dir, words, uid)
		return false
	}
	perm := found.Mode().Perm()
	if perm&thumbnailDirTightenMask == 0 {
		return true
	}
	// The prose is pinned by two tests: both select this record on its opening
	// clause, and thumbnail_test.go asserts the read half still contains "a reader
	// could have listed every image id" and "no other credential" (ADR 0012, #354).
	// A subtitle id fetches its file on the same terms, so the sentence holds
	// for both caches with its nouns swapped.
	logger.WarnContext(ctx, "the "+noun+" cache directory is open to the rest of this machine; "+
		"tightening it now, but treat what is in it as exposed — a writer with access to it could "+
		"have replaced a cached "+words.entry+" under its derivable name, and a reader could have listed "+
		"every "+words.id+", each of which fetches its "+noun+" with no other credential",
		"path", dir, "mode", fmt.Sprintf("%#o", perm))
	// The setuid, setgid and sticky bits are carried across rather than dropped,
	// matching tightenDataDir: Perm() masks them off, so narrowing the
	// permission bits alone would silently un-setgid a directory an operator
	// set up for group inheritance.
	keep := found.Mode() & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := file.Chmod(keep | (perm &^ thumbnailDirTightenMask)); err != nil {
		logger.WarnContext(ctx, "tightening the "+noun+" cache directory failed", "path", dir,
			"error", err)
	}
	return true
}

// warnForeignCacheDir logs the refusal tightenCacheDir answers a foreign owner
// with, from either the descriptor's stat or the fallback stat by path.
//
// The path and both uids are attributes rather than a ready-made chown
// command, so a path with shell metacharacters needs no quoting here.
func warnForeignCacheDir(ctx context.Context, logger *slog.Logger, dir string, words cacheWords, uid uint32) {
	logger.WarnContext(ctx, "the "+words.noun+" cache directory is owned by neither this server nor "+
		"root, and its owner can replace any cached "+words.entry+" in it whatever its mode; "+
		"nothing is cached, served or swept there until it is chowned to server_uid",
		"path", dir, "owner_uid", uid, "server_uid", os.Geteuid())
}

// foreignCacheDirOwner reports the uid owning a cache directory and whether
// that owner is somebody other than this process and root.
//
// It mirrors internal/storage's foreignOwner, and is not that function
// exported, for the reason thumbnailDirTightenMask is not storage's mask: the
// two directories agree today and are free to diverge. The question is the one
// mode bits cannot answer — the owner's own write bit survives every chmod, so
// a third, unprivileged owner can replace a cached file under its derivable
// name (#202) and list every capability name in the directory (#354) however
// narrow the mode is.
//
// sys is fs.FileInfo.Sys(). It fails closed: an owner that cannot be read is
// not an owner that is fine, and on the platforms this builds for the
// assertion always holds. The uid returned with a failed assertion is zero and
// means nothing.
func foreignCacheDirOwner(sys any) (uid uint32, foreign bool) {
	stat, ok := sys.(*syscall.Stat_t)
	if !ok || stat == nil {
		return 0, true
	}
	return stat.Uid, stat.Uid != 0 && int(stat.Uid) != os.Geteuid()
}

// runtimeOf converts a probed runtime in seconds into a Duration, and reports
// whether it names one a frame can be placed in.
//
// A nil runtime is the ordinary case rather than an error: the column is
// nullable because a container need not report one, and a file nobody has
// probed has nothing here at all. It is not usable for the reason a zero is
// not — the runtime is what places the frame.
//
// The upper bound is not a judgement about how long a film may be — it is what stops
// the conversion itself from being undefined. Go leaves a float-to-integer
// conversion implementation-dependent when the value does not fit, and the two
// architectures this project builds for disagree: arm64 saturates to the largest
// Duration, amd64 wraps to the smallest. A container claiming an implausible
// runtime — and internal/media accepts any positive finite number, because a
// duration is not something it can second-guess — would therefore be skipped on
// a developer's machine and seeked to nonsense on the Pi.
//
// There are two bounds, and NaN is rejected by the lower one rather than by a
// test of its own: every ordering against NaN is false, so a runtime that is not
// a number fails "at least a nanosecond" the same way a negative one does.
func runtimeOf(seconds *float64) (time.Duration, bool) {
	if seconds == nil {
		return 0, false
	}
	// Checked in nanoseconds rather than in seconds, and the upper bound is
	// strict. float64 cannot hold math.MaxInt64 exactly — it rounds up to 2^63,
	// one past the largest Duration — so a seconds-side comparison against
	// MaxInt64/1e9 admits a value that then overflows on the multiply, which is
	// the conversion this function exists to keep defined. Every float64
	// strictly below 2^63 is representable as an int64, so "<" is the whole
	// difference between a bound that holds and one that is off by one.
	//
	// The lower bound is a nanosecond rather than "greater than zero seconds",
	// so that a runtime too short to round to one is refused here rather than
	// converting to a zero Duration that internal/media then rejects — one
	// warning per scan, for ever, for a file this function claimed was usable.
	// No container reports such a runtime, ffprobe printing six decimals, but
	// the claim in the name should be exact.
	//
	// Both comparisons are positive assertions rather than negated ones, and
	// the negation is around the pair: every ordering against NaN is false, so
	// NaN fails this and is rejected without a test of its own. Rewriting it as
	// two negative clauses joined by || would let NaN through.
	//
	// Computed before it is validated, which is safe and worth saying because it
	// reads like the defect this function exists to prevent. A float multiply
	// cannot trap: an overflow yields +Inf and NaN propagates, and both then
	// fail the bound below. Only the conversion afterwards is undefined out of
	// range, and nothing reaches it that has not passed.
	nanos := *seconds * float64(time.Second)
	if !(nanos >= 1 && nanos < float64(math.MaxInt64)) {
		return 0, false
	}
	return time.Duration(nanos), true
}

// thumbnailID returns the identifier the cached frame for file is, or would
// be, named under.
//
// The same size-and-mtime pair needsProbe compares on. The two definitions of
// "this file changed" have to move together: if change detection ever drops
// mtime, an identifier still keyed on it would regenerate every scan.
//
// This is the one place that derivation runs. protectIndexed and
// protectSurvivors (both reconcile.go) call this too, for a file whose row
// they hold but whose frame this run never extracts — a second copy of the
// formula there would only need to drift once for its protection to stop
// matching what the cache actually holds, silently: the frame it exists to
// spare would still be swept, and the next clean scan of that root would
// re-extract it with nothing in a log to explain why.
//
// key is a parameter rather than a field read, because those two callers are
// package-level functions with no Scanner in hand. Every call site passes
// s.imageIDKey, and the fixed formula above only holds the callers together
// while they do: the key is as much a part of the name as the tuple is, so two
// of them under different keys would drift exactly as two copies of the formula
// would.
//
// The error is library.ImageID's, for a key it refuses, passed through
// unwrapped so a caller can match library.ErrNoImageIDKey.
func thumbnailID(key []byte, file library.MediaFile) (string, error) {
	// UnixNano is the exact integer storage persists and needsProbe compares, so a
	// walked row and the same row read back from the index derive the same id.
	return library.ImageID(key, media.ThumbnailRecipe, file.LibraryID, file.RelativePath,
		file.SizeBytes, file.ModTime.UnixNano())
}

// thumbnailName returns the name, within the thumbnail cache, the image with
// this identifier is cached under.
//
// A flat directory rather than a sharded one. The identifier is the whole
// filename, so a household's few thousand titles are a few thousand entries —
// which every filesystem this could run on indexes, and which only the sweep
// ever lists. Sharding would buy a directory level to reason about and nothing
// else.
//
// The name is the capability ADR 0010 describes, not merely a name: since that
// record an image id is the whole of getImage's authentication, so a listing
// of this directory is a listing of every live capability in the library.
// ADR 0012 keeps it that way rather than storing frames under a second,
// undisclosed name, because everyone who can list the directory can already
// read the frames the names fetch — thumbnailFileMode says which way that
// coupling runs — or holds the key that mints the ids. That record also names
// the second derived name as the change to make if the coupling ever breaks.
//
// A name rather than a joined path: the cache is reached through the *os.Root
// tightenThumbnailDir hands back, never by path (#709). The name is safe by
// construction rather than by checking, but only for this caller: every id
// reaching this function was minted by thumbnailID, so it is already a prefix,
// an underscore and base32, and can contain neither a separator nor a
// traversal segment — and os.Root would refuse an escape anyway.
// api.imageIDPattern enforces exactly the shape thumbnailID mints on the
// serving side of getImage, against an id that arrives from a URL rather than
// from thumbnailID — a caller there must not read this comment as license to
// use an externally-supplied id the way this function uses one it minted
// itself.
func thumbnailName(id string) string {
	return id + thumbnailExtension
}

// withoutPath returns a filesystem error without the path or paths it
// carries, so that a log line naming the path (or the id) in its own
// attribute does not render it a second time embedded in the error.
//
// internal/storage's errors.go carries a same-named helper for the identical
// reason, duplicated rather than exported: what each package's caller needs
// stripped is a detail of that package's own error shapes, not a shared type.
// Type assertions rather than errors.As, deliberately — see internal/storage's
// copy for why: errors.As would find a match at any wrapping depth and
// discard every layer above it, where a type assertion only strips one that
// is already bare.
//
// Both shapes writeAtomically can produce are handled: *fs.PathError, which
// createTemp, Write, Chmod, Sync and Close all return and which renders one
// path, and *os.LinkError, which os.Root's Rename returns and which renders two
// — the temporary name and the entry's own name, both id-derived. Missing the second
// would leave this function's whole reason for existing half done.
func withoutPath(err error) error {
	if pathErr, ok := err.(*fs.PathError); ok { //nolint:errorlint // bare only, see above
		return pathErr.Err
	}
	if linkErr, ok := err.(*os.LinkError); ok { //nolint:errorlint // bare only, see above
		return linkErr.Err
	}
	return err
}

// writeAtomically puts a cache entry — a frame, or a converted subtitle — at
// name within root, atomically.
//
// Every step goes through root, the directory tightenCacheDir checked, so the
// entry lands there whatever has been renamed into place at the cache's path
// since (#709).
//
// Written to a temporary name in the same directory, flushed, and renamed into
// place, so that a crash or a full disk leaves either no file or a complete one.
// The flush is half of that guarantee rather than a refinement of it: a rename
// is atomic with respect to the name and says nothing about whether the bytes
// behind it reached the disk. It costs one fsync per newly generated entry and
// none at all on a rescan, which does not reach this function. It cannot
// leave a truncated file, which matters more here than it looks: the stat in
// thumbnailAll and convertSubtitles treats any file at that name as the
// finished work, so a partial write would be cached as though it were whole
// and never regenerated.
//
// Same directory rather than the system temporary one, because a rename is only
// atomic within a filesystem and the data directory is routinely a mount of its
// own.
func writeAtomically(root *os.Root, name string, data []byte) error {
	temp, tempName, err := createTemp(root, name)
	if err != nil {
		return err
	}
	// Removed on every path that does not reach the rename, so a failure leaves
	// no litter behind for a later scan to find. Harmless once the rename has
	// succeeded: the name no longer exists, and the error that reports so is
	// the one discarded here.
	defer func() { _ = root.Remove(tempName) }()

	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	// createTemp makes the file 0600, which is narrower than this cache is meant
	// to be; the mode is set explicitly rather than left to the umask, which
	// would only ever remove bits.
	if err := temp.Chmod(thumbnailFileMode); err != nil {
		temp.Close()
		return err
	}
	// Flushed before the rename, not merely closed. A rename is atomic with
	// respect to the name rather than to the bytes behind it, so a power cut on
	// the Pi can otherwise leave a zero-length file at the final name — and the
	// stat above treats any file there as finished work, so with a derived and
	// stable identifier nothing would ever regenerate it. That is the same
	// permanent poisoning the rename exists to prevent, one layer down.
	//
	// One fsync per newly generated entry, never on a rescan: a library that
	// is already cached does not reach this function at all.
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	// Checked, unlike the closes on the paths above, which have the deferred
	// remove behind them. A write error can surface here rather than at Write,
	// and renaming after one publishes a short file that the next scan's stat
	// calls done.
	if err := temp.Close(); err != nil {
		return err
	}
	// The containing directory is deliberately not synced after this, which is
	// the fifth step of the durable-replace idiom and the one left out. Losing
	// the rename to a power cut costs a cache entry, and a missing cache entry
	// is exactly the case the stat in thumbnailAll regenerates — where a
	// half-written file at the final name is the case it cannot.
	return root.Rename(tempName, name)
}

// createTempAttempts bounds createTemp's retries on a name already taken,
// matching the bound os.CreateTemp uses for the same loop.
const createTempAttempts = 10000

// createTemp is os.CreateTemp(dir, name+".*") over a root: a new file, opened
// for writing at 0600, under name, a dot and random digits, created with
// O_EXCL so a name already there is retried rather than reused. It returns the
// file and the name it has in root.
//
// The shape is os.CreateTemp's on purpose. It is the other half of
// thumbnailTempGlob and subtitleTempGlob, which is what collects the file when
// a process dies before writeAtomically's rename; changing it here without
// changing those strands litter nothing sweeps. os.Root has no CreateTemp of
// its own, which is the only reason this exists.
//
// Every error is an *fs.PathError, as os.CreateTemp's are, so withoutPath
// still strips the id-derived name.
func createTemp(root *os.Root, name string) (*os.File, string, error) {
	for range createTempAttempts {
		candidate := name + "." + strconv.FormatUint(uint64(rand.Uint32()), 10) //nolint:gosec // only spreads temp names apart; O_EXCL, not unpredictability, is what makes the create safe
		file, err := root.OpenFile(candidate, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return file, candidate, nil
	}
	return nil, "", &fs.PathError{Op: "createtemp", Path: name + ".*", Err: fs.ErrExist}
}

// carryImage decides what image identifier a title row should hold.
//
// This scan's identifier when it produced one, and otherwise whatever the row
// already had. The fallback is what keeps a title's picture through a run that
// could not regenerate it — an ffmpeg that failed, a deployment that lost its
// ffmpeg, a file skipped for want of a probed duration — on the same judgement
// keepFile encodes for the row itself: a failure that says nothing about the
// file must not cost the household something it already had.
//
// It is also what makes the no-op rescan invariant hold. An unchanged file
// yields the identifier it yielded last time, so the value compares equal to the
// stored one through samePtr and the title is not rewritten.
//
// descriptions.resolve is this function's counterpart for a title's
// description and falls back to the stored value only for a sidecar that is
// there but could not be read: a missing thumbnail may be a failed
// extraction, a missing description means the sidecar is gone. See its own
// doc for the reasoning.
func carryImage(images map[string]string, mediaFileID string, stored *string) *string {
	if id, ok := images[mediaFileID]; ok {
		return &id
	}
	return stored
}
