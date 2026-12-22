// Tests for the thumbnails a scan generates: the frame cached for every file,
// the identifier the title rows carry, and — above all — the ffmpeg a rescan of
// an untouched library does not fork.
//
// This is the file behind issue #8's done-when. The claim is that a household's
// first scan grabs one frame per file and every scan after it grabs none, and
// "none" is asserted rather than described: a second fake binary stands in for
// ffmpeg beside the fake ffprobe scanner_test.go already stands up, records one
// line per invocation, and a rescan that generates nothing is a log that gained
// no lines. The cache directory is the other instrument — a real directory in a
// t.TempDir(), holding real (tiny) files whose bytes, names and modes are all
// asserted on.
//
// Which file each invocation was about, the fake reads out of the file itself
// rather than off its command line: #95 left every argv naming the same
// /dev/fd/3, so the fixtures carry their own names — see scanner_test.go's
// fixtureNameOffset, which both fakes read the same way.
//
// Neither binary is real, so `make test` stays green on a machine with neither
// installed. internal/media's integration_test.go is where a real ffmpeg is
// asked to produce a real frame, and it skips when there is none.
//
// Package scanner_test: see scanner_test.go for the index, the tree and the fake
// ffprobe, and for why nothing here is a mock.
//
// Scenarios:
//  1. a first scan gives every title a picture and caches one frame per file —
//     checks: the number of ffmpeg invocations, Movie.ImageID, Episode.ImageID
//     and Series.ImageID against library.ImageID recomputed from the stored
//     row, the cache directory's entries, and the bytes of each cached file
//  2. a rescan of an untouched library forks no ffmpeg and rewrites nothing —
//     checks: the lines the fake ffmpeg's log gained, every cache file's name,
//     size and modification time, and Movie.UpdatedAt, Series.UpdatedAt and
//     Episode.UpdatedAt against the first run's
//  3. a file that changed gets a new identifier and a new cached frame —
//     checks: which file ffmpeg was run for, Movie.ImageID against the first
//     run's, and that a file exists at the new identifier's name
//  4. a cached frame deleted by hand is regenerated — checks: which file ffmpeg
//     was run for, Movie.ImageID across the two runs, and the restored file's
//     bytes
//  5. a library indexed before there were thumbnails is backfilled without a
//     re-probe — checks: the lines the fake ffprobe's log gained, the number of
//     ffmpeg invocations, and Movie.ImageID before and after
//  6. a file with no probed runtime gets no frame and no report entry — checks:
//     the number of ffmpeg invocations, Movie.ImageID, and the root's
//     unmatched_file rows
//  7. an ffmpeg that refuses one file costs that file its picture and nothing
//     else — checks: Status.State, the refused title's ImageID, its
//     neighbours', the cache directory's entries, and the root's unmatched_file
//     rows
//  8. a deployment with no ffmpeg scans normally and keeps the pictures it has
//     — checks: Status.State, Movie.DurationSeconds after a re-probe,
//     Movie.ImageID across the two runs, and that ffmpeg was never run. Its
//     sibling: a scan with no thumbnailer mints no image id for a title new to
//     the index — checks: Status.State and that Movie.ImageID stays nil
//  9. a series keeps its picture when a whole scan generates none — checks:
//     Series.ImageID and every Episode.ImageID across a rescan with no ffmpeg,
//     and the number of ffmpeg invocations
//  10. a series carries its earliest episode's picture and keeps it — checks:
//     Series.ImageID against each episode's, and across a rescan
//  11. a series indexed before there were thumbnails gains a picture — checks:
//     Series.ImageID before and after, Series.UpdatedAt, the lines the fake
//     ffprobe's log gained, and the number of ffmpeg invocations
//  12. a series keeps its picture when the episode it came from cannot be
//     regenerated — checks: Series.ImageID against the earliest episode's and
//     the later one's, and Series.UpdatedAt
//  13. a series moves on when the episode it borrowed from leaves — checks:
//     Series.ImageID against the remaining episode's, and the episode count
//  14. a container this server cannot demux is skipped before ffmpeg is forked
//     — checks: MediaFile.Container and MediaFile.DurationSeconds, which base
//     names ffmpeg was run for across two scans, the cache directory's
//     entries, both films' Movie.ImageID, the root's unmatched_file rows and
//     Status.State. The Matroska document is staged for one file only, its
//     ordinary neighbour left on the default MP4 one, so that the scenario is
//     falsifiable against an over-broad pre-check — a single library-wide
//     document would make "ffmpeg was never run" hold regardless of which
//     container triggered the skip (#197, flagged in review of #8)
//  15. a series lets go of a picture whose episode has left — checks:
//     Series.ImageID before and after, Series.UpdatedAt, the surviving
//     episode's ImageID, and the episode count
//  16. the cache is written where only this household can read it — checks: the
//     mode of every cached file and of the directory holding them
//  17. a cached frame is complete or absent, and leaves no litter — checks: the
//     name of every entry in the cache directory and its bytes, and for a cache
//     directory that cannot be written: Status.State, Movie.ImageID and that
//     the directory is empty
//  18. a thumbnailer with nowhere to cache is refused at construction — checks:
//     the error from scanner.New, its message, and that no Scanner came back
//  19. a superseded frame is swept and its untouched neighbour is not — checks:
//     the cache directory's entries against the two current identifiers, and
//     the size and modification time of the neighbour's frame
//  20. a picture this run could not regenerate is not swept — checks: the bytes
//     read back at the identifier the row still carries, Movie.ImageID, and
//     that no file exists at the identifier the changed file would derive
//  21. a root that fails before it wrote anything does not stop the sweep for
//     the roots that reconciled — checks: Status.State, the cache directory's
//     entries, that the superseded frame under the healthy root is gone, and
//     the failed root's own Movie.ImageID and the size and modification time of
//     the frame it names
//  22. only a run that reconciled every root sweeps — checks, for a request
//     naming one of two roots and for one naming both: Status.State and whether
//     the superseded frame survived
//  23. an episode that left releases its frame as soon as its file is
//     tombstoned, and one two rows name does not — checks: the presence of each
//     episode's cached frame after the tombstoning scan and after the reap,
//     Series.ImageID and the episode count (#374 moved the release from the
//     reap to the tombstone)
//  24. a half-written frame left by an earlier process is collected — checks:
//     that the staged temporary name is gone, and every remaining entry against
//     the identifier pattern
//  25. a file this package did not write is left alone — checks: the presence
//     of a file with no image name and of one with the wrong extension
//  26. a series picture this run could not regenerate is not swept — checks:
//     the bytes at the identifier the episode and series rows carry,
//     Episode.ImageID, Series.ImageID, and that no frame exists at the
//     identifier the replaced file derives
//  27. a frame for a file the scan could not place is not collected — checks:
//     the root's unmatched_file rows, the cache directory's entries across
//     three scans, and the ffmpeg invocations the rescans added
//  28. a cache directory that cannot be written costs the scan nothing —
//     checks: Status.State, Status.Error, and that the orphan is still there
//  29. a file declaring a frame this server will not decode is skipped before
//     ffmpeg is forked, and its neighbour is not — checks: MediaFile.Width,
//     MediaFile.Height, MediaFile.Container and MediaFile.DurationSeconds for
//     both files, the base names ffmpeg was run for across two scans, the cache
//     directory's entries, both films' Movie.ImageID, the root's unmatched_file
//     rows and Status.State
//  30. a file that declares no geometry is extracted anyway — checks:
//     MediaFile.Width and MediaFile.Height, the base names ffmpeg was run for,
//     Movie.ImageID and the bytes cached under it
//  31. the geometry the gate reads is the track the probe chose, not the one
//     ffmpeg would decode — checks: MediaFile.Width and MediaFile.Height for a
//     file whose second picture track is the default one, the base names ffmpeg
//     was run for, both films' Movie.ImageID and the cache directory's entries
//     (scenario 36 below is the same gate's other arm — the file with no such
//     track at all)
//  32. a file whose extraction failed is asked again on the next scan — checks:
//     the base names ffmpeg was run for on each of two scans, Movie.ImageID
//     before and after, and the cache directory's entries
//  33. a root that walked to nothing keeps the frame of a file no row names —
//     checks: Status.State, that Status.Error names the empty-root refusal, the
//     cache directory's entries after the failed run, that the healthy root's
//     superseded frame is gone, and that the unplaceable file's frame — absent
//     from Images().ReferencedIDs before the run — is still there
//  34. a root that would not be read keeps the frame of a file no row names —
//     checks: the same set, with Status.Error naming the unreachable root, so
//     that the protection is the walk's own fallback rather than the empty-root
//     guard's
//  35. two files of identical frame size are separated by what a pixel costs —
//     checks: MediaFile.Width, MediaFile.Height, MediaFile.PixFmt and
//     MediaFile.BitsPerRawSample for both files, the base names ffmpeg was run
//     for, the cache directory's entries, both films' Movie.ImageID, the root's
//     unmatched_file rows and Status.State
//  36. a file with no video stream is never handed to ffmpeg at all — checks:
//     MediaFile.VideoStreamIndex, MediaFile.VideoCodec, MediaFile.Container,
//     MediaFile.DurationSeconds, MediaFile.Width and MediaFile.Height for an
//     audio-only file and for one whose only picture track is cover art; the
//     base names ffmpeg was run for across a scan and a rescan, and that the
//     one run for the cover-art file is its embedded portrait's (#111) and no
//     extraction; the cache directory's entries; every film's Movie.ImageID;
//     the root's unmatched_file rows; and Status.State
//  37. a frame for an unplaceable file under a skipped subtree survives every
//     scan — checks: the root's unmatched_file rows, the presence of that
//     file's cached frame after the first scan and after each of two further
//     scans with its own directory unreadable, Status.State on each of those
//     two, and that its media_file row is still standing. It sits beside
//     scenario 27 in the file, being that scenario's skipped-subtree half, and
//     is numbered last only because other files cite these numbers by value
//  38. a thumbnail cache directory that cannot be created costs the scan
//     nothing — checks: Status.State, that the file it would have pictured is
//     still indexed with no ImageID, that ffmpeg was never forked, and that
//     the root's unmatched_file rows stay empty. Distinct from scenario 17's
//     unwritable cache: there the directory exists and os.MkdirAll is a no-op
//     that succeeds, so only the write inside it fails; here the directory's
//     own parent has no write bit, so os.MkdirAll itself is what refuses,
//     before any file is even looked at (#197)
//  39. a scan cancelled mid-extraction neither caches a frame nor logs a
//     warning for the worker it interrupted — checks: Status.State and
//     Status.Error, that the cache gained no file for the extraction in
//     flight, and that the log recorded no "could not generate a thumbnail"
//     line — the one thing that would otherwise fire for every worker a
//     shutdown interrupts, on the rule thumbnailAll's own comment states:
//     only Canceled is swallowed, because a restart would otherwise write one
//     line per file (#197)
//  40. extracting with more than one worker at a time still gives every file
//     the right picture — checks: every title's ImageID against
//     library.ImageID recomputed from its own row, and the cache directory's
//     entries, for a library wider than ThumbnailConcurrency so that more
//     than one worker is in flight together; run with -race, this is what
//     exercises the mutex thumbnailAll's own comment says guards the shared
//     images map — the worker-vs-worker window a comment on #20 flagged while
//     #8 was being implemented, found by inspection rather than by tooling
//     because nothing before this scenario ever put two of these workers in
//     flight together at all (#197)
//  41. a series does not desert a later episode's picture for an earlier one
//     that only just became extractable — checks: Series.ImageID against the
//     later episode's own, across a scan where the earliest episode starts
//     out refused (so the series borrows the later one's picture) and then
//     starts extracting cleanly. Every sticky-picture
//     scenario above has the stored image belong to the *first* episode the
//     walk finds a picture for, so a `break` right after seriesImage's own
//     `pick = effective` would still pass them all; this is the one case
//     where the stored image belongs to a later episode, which is what makes
//     "no break once a pick is found" load-bearing rather than decorative
//     (#197, flagged in review of #8)
//  42. a thumbnail cache directory restored group- or other-writable is warned
//     about and tightened — checks: the warning the scan logs, that the warning
//     names the read half as well as the write half (a reader could have listed
//     every image id, each of which fetches its thumbnail with no other
//     credential — ADR 0012), and the cache directory's mode afterwards (#202,
//     #354)
//  43. every frame past a truncated walk's cut survives the scan — checks:
//     Status.State, Report.Truncated, the presence of a row seeded past the
//     cut and of its cached frame, all after one scan of a root large enough
//     to truncate the walk. It sits beside scenario 37, being that
//     scenario's truncated-walk half of protectSurvivors's three real
//     causes, and is numbered last for the same reason scenario 37 is (#287)
//  44. a film whose file is tombstoned loses its cached frame to the next
//     clean scan, and a live film keeps its own — checks: Status.State of each
//     of the three scans, MediaFile.DeletedAt on the vanished film's row, and
//     whether each film's cached frame is present after the scan that
//     tombstones the file has been followed by a further clean scan of every
//     root (#374)
//  45. a tombstoned film that comes back at the same path gets a frame again —
//     checks: Status.State, the base names ffmpeg was run for on the scan that
//     brings it back, Movie.ImageID against the identifier derived from the
//     resurrected row, and the bytes cached under it (#374, a guard: the
//     resurrection must not be left without a picture by a sweep that took
//     the old one)
//
// Out of scope:
//   - What the frame looks like, and the argv ffmpeg is given, both of which are
//     internal/media's. This package's subject is which files are extracted from
//     and where the result goes.
//   - Which stream ffmpeg really decodes out of a file that carries several.
//     What this package owns is that the index the probe recorded is the index
//     handed to Extract, which scenarios 31 and 36 cover from the row's side;
//     the fake ffmpeg here decodes nothing and would accept any -map at all, so
//     proving the frame is made of that stream's pixels needs a real decoder.
//     internal/media's TestIntegrationExtractTargetsSelectedStream is where it
//     is asked (#207).
//   - The precondition on the sweep as a rule of its own. sweepable is a
//     conjunction of three clauses and one of them cannot be produced from
//     outside the package; sweep_internal_test.go tables all eight combinations
//     and says why it lives inside.
//   - The other half of scenario 21's rule: a root that failed *after* it had
//     begun writing — mid-removal, mid-extraction or mid-title-write — does
//     still block the sweep, and there is no way to provoke one of those from
//     outside the package, because every root a request can reach is one
//     storage minted a row for and so one whose writes succeed.
//     scanner_internal_test.go drives that arm against a root whose identifier
//     names no library row, so its very first write is a foreign-key violation;
//     sweepable's own table covers the rule it is judged by.
//   - A thumbnail served over HTTP. getImage reads these files back off disk
//     (#196), but what it needs from this package is only the name a frame was
//     written under, which both sides take from internal/cachefile and
//     cacheserve_test.go checks with a real scan and the real handler; the
//     serving half is internal/api's subject.
//   - Whether a file resurrected through walkResult.retained (#98's
//     retained/present asymmetry, see reconcile.go's toResurrect pass and
//     internal/scanner's own TestScanRootResurrectsATombstonedRowWhoseWalkedPathIsOnlyRetained)
//     keeps its cached frame through the sweep. It does: a retained path never
//     gets a current entry (applyProbes only ever populates current from
//     walked.files), and protectSurvivors, which since #374 skips a tombstoned
//     survivor, still protects one whose path is in present — the stale
//     DeletedAt the snapshot carries notwithstanding. Producing a retained
//     path needs a walk race this suite does not stage, so that branch is
//     pinned at unit level instead, by reconcile_internal_test.go's
//     TestProtectSkipsTombstonedFiles.
package scanner_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// cannedJPEG is what the fake ffmpeg prints for every file it is not told to
// refuse: the JPEG start-of-image marker, a payload, and the end-of-image
// marker.
//
// internal/media checks the marker and hands the bytes on without decoding them,
// so a fixture with real entropy coding in it would prove nothing this package
// is about and would not be tiny. What matters here is that the bytes are
// distinctive, so that a cached file can be compared against them exactly.
var cannedJPEG = append(append(
	[]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10},
	[]byte("JFIF a frame out of Der Schuh des Manitu")...),
	0xFF, 0xD9)

// cachedImageName is the shape every entry in the cache directory has to have:
// an identifier from library.ImageID, and the extension the scanner appends.
//
// It is what the litter assertions turn on. A half-written frame lives at a
// temporary name of the form "<identifier>.jpg.1234567", which this pattern
// rejects — so an entry that does not match is either a partial write that was
// never cleaned up or a file this package did not mean to create.
var cachedImageName = regexp.MustCompile(`^im_[a-z2-7]{26}\.jpg$`)

// The canned ffprobe document for a file whose container reports no runtime and
// whose tracks report none either.
//
// It is the one probe result that stops a thumbnail from being generated, and it
// is not exotic: the runtime is what places the frame, and a container that does
// not carry one leaves no honest offset to seek to.
const (
	// undatedFormat is an MP4 container with no duration field.
	undatedFormat = `{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","size":"112","bit_rate":"222536"}`
	// undatedH264Stream is a picture track that reports no duration either, so
	// there is no fallback for the format's missing one.
	undatedH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// undatedAACStream is the matching sound track.
	undatedAACStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
)

// fakeFFmpeg is a shell script standing in for ffmpeg, together with the canned
// frame it prints, the markers that make it refuse a file, and the log it
// records every invocation in.
//
// A child process rather than an injected interface, for the reason fakeFFprobe
// is one: what the scanner drives is a process, and the failure worth covering —
// a non-zero exit on one file out of a library — is a process's failure.
//
// The log is the instrument behind this file's central claim. It does not exist
// until the first extraction, and its length is the number of times ffmpeg has
// been forked since the fake was built.
type fakeFFmpeg struct {
	// dir holds the script, the canned frame, the refusal markers and the log.
	dir string
	// binary is the script itself, for media.ThumbnailOptions{Binary: ...}.
	binary string
	// argvLog is the file the script appends one line to per invocation, naming
	// the file it was asked to grab a frame from — the base name it recovered
	// from the descriptor, since #95 left nothing in the argv that could say
	// which file that was.
	argvLog string
	// refusedDir holds one marker file per base name the fake should refuse.
	refusedDir string
	// framePath holds the bytes the fake prints on its standard output.
	framePath string
	// delayPath, when it exists, holds the whole number of seconds every
	// invocation sleeps before it answers. See dawdles.
	delayPath string
	// portraitRefusedDir holds one marker file per base name whose portrait
	// composition alone the fake should refuse. See refusesPortrait.
	portraitRefusedDir string
	// portraitKilledDir holds one marker file per base name whose portrait
	// composition alone the fake should die of a signal in. See
	// killedComposingPortrait.
	portraitKilledDir string
	// embeddedLog is the file the script appends one line to per
	// embedded-portrait composition (#111), "<-map value> <base name>": the
	// stream the run was told to decode and the video it read. It does not
	// exist until the first such run. Every run is still in argvLog as well.
	// See embeddedRuns.
	embeddedLog string
	// embeddedRefusedDir holds one marker file per base name whose
	// embedded-portrait composition alone the fake should refuse. See
	// refusesEmbedded.
	embeddedRefusedDir string
	// embeddedKilledDir holds one marker file per base name whose
	// embedded-portrait composition alone the fake should die of a signal in.
	// See killedComposingEmbedded.
	embeddedKilledDir string
}

// portraitGraphMarker is the piece of the portrait's filter graph the fake
// recognises a portrait composition by: its scale to 480x720, which no cover
// graph and no frame graph carries (internal/media's poster_test.go pins the
// size). The fake cannot tell the runs apart by the file, which both read.
const portraitGraphMarker = "scale=480:720"

// newFFmpeg stands ffmpeg up as a shell script that logs what it was asked
// about and prints a canned frame.
//
// Everything it needs lives in the test's own temporary directory, so two fakes
// in one test cannot see each other's files. The frame is kept in its own file
// rather than inside the script, because it is not text and no amount of quoting
// would survive being one.
func newFFmpeg(t *testing.T) *fakeFFmpeg {
	t.Helper()

	dir := t.TempDir()
	fake := &fakeFFmpeg{
		dir:        dir,
		binary:     filepath.Join(dir, "ffmpeg"),
		argvLog:    filepath.Join(dir, "argv.log"),
		refusedDir: filepath.Join(dir, "refused"),
		framePath:  filepath.Join(dir, "frame.jpg"),
		delayPath:  filepath.Join(dir, "delay"),

		portraitRefusedDir: filepath.Join(dir, "refused-portrait"),
		portraitKilledDir:  filepath.Join(dir, "killed-portrait"),

		embeddedLog:        filepath.Join(dir, "embedded.log"),
		embeddedRefusedDir: filepath.Join(dir, "refused-embedded"),
		embeddedKilledDir:  filepath.Join(dir, "killed-embedded"),
	}
	for _, marker := range []string{
		fake.refusedDir, fake.portraitRefusedDir, fake.portraitKilledDir,
		fake.embeddedRefusedDir, fake.embeddedKilledDir,
	} {
		if err := os.Mkdir(marker, 0o755); err != nil {
			t.Fatalf("staging the fake ffmpeg: %v", err)
		}
	}
	writeFile(t, fake.framePath, cannedJPEG)

	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	// ffmpeg takes its input as the operand of -i rather than as a trailing
	// argument the way ffprobe does, so the operand is the word after that flag
	// and the last argument is "-" — the standard output it writes the frame to.
	// Since #95 that operand is /dev/fd/3 whatever file is behind it, and it is
	// read here only to be repeated in the diagnostic below, where a real ffmpeg
	// would put its own input argument.
	script.WriteString("previous=\n")
	script.WriteString("target=\n")
	// portrait is set when the argv carries the portrait's filter graph, so
	// refusesPortrait and killedComposingPortrait reach that run alone.
	script.WriteString("portrait=\n")
	// mapped is the operand of -map, which a frame extraction and an
	// embedded-portrait composition carry and a poster's composition does not:
	// with portrait set it marks the embedded run (#111).
	script.WriteString("mapped=\n")
	script.WriteString("for arg in \"$@\"; do\n")
	script.WriteString("\tif [ \"$previous\" = \"-i\" ]; then target=\"$arg\"; fi\n")
	script.WriteString("\tif [ \"$previous\" = \"-map\" ]; then mapped=\"$arg\"; fi\n")
	fmt.Fprintf(&script, "\tcase \"$arg\" in *%s*) portrait=1 ;; esac\n", portraitGraphMarker)
	script.WriteString("\tprevious=\"$arg\"\n")
	script.WriteString("done\n")
	// Which file that operand stands for comes out of the descriptor itself, on
	// the terms scanner_test.go's fixtureNameOffset sets out and with the same
	// dd the fake ffprobe uses. The two fakes read the same field of the same
	// fixtures, so a scenario driving both sees one name for one file.
	fmt.Fprintf(&script, "name=$(dd if=%s bs=1 skip=%d count=%d 2>/dev/null | LC_ALL=C tr -d '\\000')\n",
		fixtureDescriptorPath, fixtureNameOffset, fixtureNameLength)
	fmt.Fprintf(&script, "[ -n \"$name\" ] || name='%s'\n", unnamedFixture)
	fmt.Fprintf(&script, "printf '%%s\\n' \"$name\" >> '%s'\n", fake.argvLog)
	// The portrait's graph over a mapped stream is the embedded cover's run,
	// logged with the stream it was told to decode before anything can refuse
	// it, so a refused run is counted too.
	fmt.Fprintf(&script, "if [ -n \"$portrait\" ] && [ -n \"$mapped\" ]; then printf '%%s %%s\\n' \"$mapped\" \"$name\" >> '%s'; fi\n",
		fake.embeddedLog)
	// Read after the name is resolved and logged, so a scenario using dawdles
	// can still tell which file the slow invocation was about; mirrors
	// fakeFFprobe's own "delay" file and dawdles method.
	fmt.Fprintf(&script, "if [ -f '%s' ]; then sleep \"$(cat '%s')\"; fi\n", fake.delayPath, fake.delayPath)
	fmt.Fprintf(&script, "if [ -f '%s'/\"$name\" ]; then\n", fake.refusedDir)
	// Real ffmpeg has no -show_error and glues its input argument into every
	// stderr line it writes — a path once, /dev/fd/3 since #95, and something
	// carrying a separator either way. Staging that here is what makes the
	// scenarios asserting that no path is stored or reported worth anything.
	script.WriteString("\tprintf '%s: Output file does not contain any stream\\n' \"$target\" >&2\n")
	script.WriteString("\texit 3\n")
	script.WriteString("fi\n")
	fmt.Fprintf(&script, "if [ -n \"$portrait\" ] && [ -f '%s'/\"$name\" ]; then\n", fake.portraitRefusedDir)
	script.WriteString("\tprintf '%s: Output file does not contain any stream\\n' \"$target\" >&2\n")
	script.WriteString("\texit 3\n")
	script.WriteString("fi\n")
	// A signal rather than an exit status: what internal/media reads as
	// ErrExtractInterrupted, a failure that says nothing about the file.
	fmt.Fprintf(&script, "if [ -n \"$portrait\" ] && [ -f '%s'/\"$name\" ]; then\n", fake.portraitKilledDir)
	script.WriteString("\tkill -KILL $$\n")
	script.WriteString("fi\n")
	// The embedded cover's run alone, by the video's name: its frame
	// extraction, which reads the same file, still succeeds.
	fmt.Fprintf(&script, "if [ -n \"$portrait\" ] && [ -n \"$mapped\" ] && [ -f '%s'/\"$name\" ]; then\n",
		fake.embeddedRefusedDir)
	script.WriteString("\tprintf '%s: Output file does not contain any stream\\n' \"$target\" >&2\n")
	script.WriteString("\texit 3\n")
	script.WriteString("fi\n")
	fmt.Fprintf(&script, "if [ -n \"$portrait\" ] && [ -n \"$mapped\" ] && [ -f '%s'/\"$name\" ]; then\n",
		fake.embeddedKilledDir)
	script.WriteString("\tkill -KILL $$\n")
	script.WriteString("fi\n")
	fmt.Fprintf(&script, "cat '%s'\n", fake.framePath)
	script.WriteString("exit 0\n")

	fakeexec.WriteScript(t, fake.binary, []byte(script.String()))
	return fake
}

// thumbnailer returns a media.Thumbnailer that runs the fake.
func (f *fakeFFmpeg) thumbnailer(t *testing.T) *media.Thumbnailer {
	t.Helper()

	thumbnailer, err := media.NewThumbnailer(media.ThumbnailOptions{
		Binary: f.binary,
		Logger: storagetest.DiscardLogger(),
		// This fake logs what it was asked about to prove which files were
		// extracted from and which were not; the argv self-check's own
		// synthetic invocation would log an extra call against no real
		// file. See media.Options.SkipArgvSelfCheck's own comment.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewThumbnailer() with the fake ffmpeg = %v, want nil", err)
	}
	return thumbnailer
}

// refuses makes the fake reject one file by base name, exiting non-zero after
// printing the kind of diagnostic a real ffmpeg prints for a file it cannot
// decode.
//
// Keyed on the base name because that is what a shell script can match on
// cheaply; a scenario using it therefore gives the file a name no sibling
// shares.
func (f *fakeFFmpeg) refuses(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.refusedDir, baseName), []byte("refused\n"))
}

// refusesPortrait makes the fake reject the portrait composition of one file by
// base name, as refuses rejects every run for it, while the cover's run and a
// frame's still succeed: a poster whose cover is made and whose portrait is
// refused for its content.
func (f *fakeFFmpeg) refusesPortrait(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.portraitRefusedDir, baseName), []byte("refused\n"))
}

// killedComposingPortrait makes the fake die of SIGKILL in the portrait
// composition of one file by base name, while the cover's run still succeeds:
// a portrait that could not be judged this scan, as an out-of-memory kill on
// the Pi leaves one.
func (f *fakeFFmpeg) killedComposingPortrait(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.portraitKilledDir, baseName), []byte("killed\n"))
}

// refusesEmbedded makes the fake reject the embedded-portrait composition of
// one video by base name (#111), as refuses rejects every run for it, while
// the video's frame extraction still succeeds: a cover stream ffmpeg will not
// decode.
func (f *fakeFFmpeg) refusesEmbedded(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.embeddedRefusedDir, baseName), []byte("refused\n"))
}

// killedComposingEmbedded makes the fake die of SIGKILL in the
// embedded-portrait composition of one video by base name, while its frame
// extraction still succeeds: a portrait that could not be judged this scan,
// as killedComposingPortrait stages for a poster's.
func (f *fakeFFmpeg) killedComposingEmbedded(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.embeddedKilledDir, baseName), []byte("killed\n"))
}

// embeddedRun is one embedded-portrait composition the fake ran (#111).
type embeddedRun struct {
	// mapped is the operand the run's -map carried, "0:<stream index>".
	mapped string
	// name is the base name of the video the run read, from its descriptor.
	name string
}

// embeddedRuns returns the embedded-portrait compositions the fake ran, in
// the order it recorded them, and nil when it ran none. A run is one whose
// argv carries both the portrait's graph (portraitGraphMarker) and a -map: a
// frame extraction carries no portrait graph, and a poster's portrait no -map.
func (f *fakeFFmpeg) embeddedRuns(t *testing.T) []embeddedRun {
	t.Helper()

	raw, err := os.ReadFile(f.embeddedLog)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the fake ffmpeg's embedded-portrait log: %v", err)
	}
	var runs []embeddedRun
	for line := range strings.Lines(string(raw)) {
		mapped, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !ok {
			t.Fatalf("the fake ffmpeg's embedded-portrait log holds %q, want \"<map> <name>\"", line)
		}
		runs = append(runs, embeddedRun{mapped: mapped, name: name})
	}
	return runs
}

// stopsRefusing lifts a refusal set by refuses, so that a scenario can say "the
// same file, on a build that can now decode it".
//
// Which is what every fix to an extraction failure looks like from a scan's
// point of view — a raised decode bound, a repaired argv, a codec the image
// gained — and none of them is something a fake can stage directly. Removing the
// marker is.
func (f *fakeFFmpeg) stopsRefusing(t *testing.T, baseName string) {
	t.Helper()

	if err := os.Remove(filepath.Join(f.refusedDir, baseName)); err != nil {
		t.Fatalf("lifting the fake ffmpeg's refusal of %s: %v", baseName, err)
	}
}

// dawdles makes every extraction sleep for the given whole number of seconds
// before it answers, which is how a scenario keeps a scan's thumbnail pass
// going long enough to interrupt it — mirroring fakeFFprobe.dawdles for the
// probe pass.
func (f *fakeFFmpeg) dawdles(t *testing.T, seconds int) {
	t.Helper()

	writeFile(t, f.delayPath, []byte(fmt.Sprintf("%d", seconds)))
}

// extractions returns the base names the fake was asked about, in the order it
// recorded them, and nil when it never ran.
//
// Base names rather than the absolute paths this used to return, for the reason
// fakeFFprobe.probes gives: #95 took the path out of ffmpeg's argv, so what the
// fake records is what it read out of the file. Every caller either counts the
// lines or takes the base name of each.
func (f *fakeFFmpeg) extractions(t *testing.T) []string {
	t.Helper()

	raw, err := os.ReadFile(f.argvLog)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the fake ffmpeg's log: %v", err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// extractedNames returns the base names the fake was asked about, sorted, so
// that a scenario can say which files a frame was grabbed from without
// depending on the order the workers happened to finish in.
func (f *fakeFFmpeg) extractedNames(t *testing.T) []string {
	t.Helper()

	var names []string
	for _, path := range f.extractions(t) {
		names = append(names, filepath.Base(path))
	}
	slices.Sort(names)
	return names
}

// extractionsAfter returns the names the fake was asked about since a scenario
// took the earlier log, which is how a rescan's extractions are told apart from
// the first scan's.
func extractionsAfter(t *testing.T, fake *fakeFFmpeg, earlier []string) []string {
	t.Helper()

	all := fake.extractions(t)
	if len(all) < len(earlier) {
		t.Fatalf("the fake ffmpeg's log went from %d lines to %d; it only ever grows",
			len(earlier), len(all))
	}
	return all[len(earlier):]
}

// newCacheDir returns a path for the thumbnail cache that does not exist yet.
//
// Deliberately absent rather than created: the scanner is what creates it, at
// the mode scenario 16 asserts on, and handing it one this test made would take
// that assertion away.
func newCacheDir(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "thumbnails")
}

// thumbnailingScanner builds a Scanner that generates thumbnails with the fake
// ffmpeg into cacheDir, and shuts it down when the test ends.
func thumbnailingScanner(t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeFFmpeg, cacheDir string) *scanner.Scanner {
	t.Helper()

	return scannerFrom(t, scanner.Options{
		DB:           db,
		Prober:       probe.prober(t),
		Extensions:   indexedExtensions,
		Logger:       storagetest.DiscardLogger(),
		Thumbnailer:  ffmpeg.thumbnailer(t),
		ThumbnailDir: cacheDir,
	})
}

// recordingThumbnailingScanner builds a Scanner exactly like thumbnailingScanner,
// except its log can be read back — the instrument scenario 38 needs to prove a
// cancelled extraction logged no warning, on the same terms recordingScanner
// gives the probe pass.
func recordingThumbnailingScanner(t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeFFmpeg, cacheDir string) (*scanner.Scanner, *logRecorder) {
	t.Helper()

	recorder := &logRecorder{}
	logger := slog.New(slog.NewJSONHandler(recorder, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return scannerFrom(t, scanner.Options{
		DB:           db,
		Prober:       probe.prober(t),
		Extensions:   indexedExtensions,
		Logger:       logger,
		Thumbnailer:  ffmpeg.thumbnailer(t),
		ThumbnailDir: cacheDir,
	}), recorder
}

// oversizedGeometryWarningMessage is the message thumbnailAll logs once per
// root for every scan that skips one or more files on DecodableGeometry,
// exactly as it appears in the log (#209). A constant here rather than a
// literal at each call site, so the scenarios that assert on it and the ones
// that assert its absence read the same string.
const oversizedGeometryWarningMessage = "files declare a frame larger than this server will decode"

// oversizedGeometryWarnings returns every warning recorder holds whose
// message is oversizedGeometryWarningMessage, in the order they were
// written — one entry per scan that skipped at least one file on
// DecodableGeometry, since thumbnailAll logs the line at most once per call
// and only when its count is non-zero.
func oversizedGeometryWarnings(t *testing.T, recorder *logRecorder) []logRecord {
	t.Helper()

	var found []logRecord
	for _, w := range recorder.warnings(t) {
		if w.Message == oversizedGeometryWarningMessage {
			found = append(found, w)
		}
	}
	return found
}

// checkOversizedGeometryWarning fails the test unless recorder holds exactly
// one oversized-geometry warning, for wantLibrary, counting wantCount files.
func checkOversizedGeometryWarning(t *testing.T, recorder *logRecorder, wantLibrary string, wantCount int) {
	t.Helper()

	warnings := oversizedGeometryWarnings(t, recorder)
	if len(warnings) != 1 {
		t.Fatalf("the log recorded %d %q warnings, want 1 — one aggregated line for the whole "+
			"root is the entire point of #209", len(warnings), oversizedGeometryWarningMessage)
	}
	if warnings[0].Library != wantLibrary {
		t.Errorf("the aggregated warning named library %q, want %q", warnings[0].Library, wantLibrary)
	}
	if warnings[0].Count != wantCount {
		t.Errorf("the aggregated warning counted %d files, want %d", warnings[0].Count, wantCount)
	}
}

// concurrentThumbnailingScanner builds a Scanner exactly like
// thumbnailingScanner, except it extracts thumbnailConcurrency frames at once
// instead of the package default of one — the setting scenario 40 needs in
// order to put two extraction workers in flight together at all.
func concurrentThumbnailingScanner(
	t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeFFmpeg, cacheDir string, thumbnailConcurrency int,
) *scanner.Scanner {
	t.Helper()

	return scannerFrom(t, scanner.Options{
		DB:                   db,
		Prober:               probe.prober(t),
		Extensions:           indexedExtensions,
		Logger:               storagetest.DiscardLogger(),
		Thumbnailer:          ffmpeg.thumbnailer(t),
		ThumbnailDir:         cacheDir,
		ThumbnailConcurrency: thumbnailConcurrency,
	})
}

// cacheEntries returns the names of the files in the thumbnail cache, sorted,
// and nil when the directory is not there at all.
func cacheEntries(t *testing.T, cacheDir string) []string {
	t.Helper()

	entries, err := os.ReadDir(cacheDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("listing the thumbnail cache: %v", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}

// cachedFile is what a rescan must leave untouched about one cached frame.
type cachedFile struct {
	// size is the file's length in bytes.
	size int64
	// modTime is when it was last written, which is what a regeneration moves
	// even when the bytes it writes are identical.
	modTime time.Time
}

// statCache describes every frame in the cache directory, keyed by file name.
//
// A listing of names is not enough for the rescan scenario. A frame regenerated
// for a file nobody touched lands under the identifier it already had, so the
// directory looks unchanged from the outside; the size and the modification time
// are what catch it. Comparing the bytes would catch it too, and would be slower
// and no more certain — one file extracted twice yields the same frame.
func statCache(t *testing.T, cacheDir string) map[string]cachedFile {
	t.Helper()

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("reading the cache directory: %v", err)
	}

	cached := make(map[string]cachedFile, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatalf("stating the cached frame %q: %v", entry.Name(), err)
		}
		cached[entry.Name()] = cachedFile{size: info.Size(), modTime: info.ModTime()}
	}
	return cached
}

// cachedFrame reads back the bytes cached under one image identifier, failing
// the test when there is no such file.
func cachedFrame(t *testing.T, cacheDir, imageID string) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(cacheDir, imageID+".jpg"))
	if err != nil {
		t.Fatalf("reading the cached frame %q: %v", imageID, err)
	}
	return raw
}

// stagedImageID is an identifier no scan will ever mint: the prefix and the
// width a real one has, over a digest of nothing but "a".
//
// It is what the litter scenarios stage a file under. Deriving one from a
// fixture would work and would be worse — the day that fixture's size changed,
// the staged name could become a live frame's and the scenario would silently
// stop being about an orphan.
var stagedImageID = library.PrefixImage + "_" + strings.Repeat("a", 26)

// stageCache creates the thumbnail cache directory and writes each named file
// into it, which is how a scenario puts something in front of the sweep that no
// scan ever wrote.
//
// The directory is normally the scanner's to create — see newCacheDir — so this
// is the one helper that makes it first, and it uses the mode the scanner would
// have used so that scenario 16's claim is not quietly weakened from here.
func stageCache(t *testing.T, cacheDir string, names ...string) {
	t.Helper()

	if err := os.MkdirAll(cacheDir, 0o750); err != nil {
		t.Fatalf("staging the thumbnail cache: %v", err)
	}
	for _, name := range names {
		writeFile(t, filepath.Join(cacheDir, name), []byte("stale\n"))
	}
}

// cachedFrameExists reports whether a file stands at one image identifier's
// name. It is the question every sweep scenario asks, and it is separate from
// cachedFrame because an absent file is an answer here rather than a failure.
func cachedFrameExists(t *testing.T, cacheDir, imageID string) bool {
	t.Helper()

	_, err := os.Stat(filepath.Join(cacheDir, imageID+".jpg"))
	switch {
	case err == nil:
		return true
	case errors.Is(err, fs.ErrNotExist):
		return false
	}
	t.Fatalf("stat on the cached frame %q: %v", imageID, err)
	return false
}

// tombstonedFilm is the staged tree scenarios 44 and 45 start from: a film root
// scanned with thumbnails, one of its two films then removed from disk, and
// two more clean scans of every root run — the first tombstoning the file, the
// second the "later clean scan" #374 is about.
type tombstonedFilm struct {
	// db is the index the scans wrote.
	db *storage.DB
	// scanner is the Scanner that ran all three scans, ready for a fourth.
	scanner *scanner.Scanner
	// ffmpeg is the fake the Scanner extracts with.
	ffmpeg *fakeFFmpeg
	// cacheDir is where its frames are.
	cacheDir string
	// root is the film root's directory on disk.
	root string
	// libraryID is the film root's identifier.
	libraryID string
	// goneFile is the media_file row of the film removed from disk, as the
	// first scan wrote it.
	goneFile library.MediaFile
	// goneImage is the identifier of the frame the first scan cached for the
	// removed film.
	goneImage string
	// liveImage is the identifier of the frame the first scan cached for the
	// film that stayed.
	liveImage string
}

// departingFilmFile and stayingFilmFile are the two files under the root
// stageTombstonedFilm builds: the one that leaves the mount, and the one that
// stays.
const (
	// departingFilmFile is removed from disk after the first scan.
	departingFilmFile = "Casablanca.mp4"
	// stayingFilmFile stays, so the root never walks to nothing and the
	// empty-root guard never refuses it.
	stayingFilmFile = "Metropolis.mp4"
)

// stageTombstonedFilm builds that tree, failing t unless every scan completes
// and the removed film's row ends up tombstoned rather than deleted.
//
// Every scan names no root, so each one covers every root and is allowed to
// sweep: the frame's fate is decided by the referenced and produced sets alone.
func stageTombstonedFilm(t *testing.T) tombstonedFilm {
	t.Helper()

	db := openIndex(t)
	probe := newFFprobe(t)
	ffmpeg := newFFmpeg(t)
	cacheDir := newCacheDir(t)
	root := writeTree(t, departingFilmFile, stayingFilmFile)
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
	s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

	staged := tombstonedFilm{db: db, scanner: s, ffmpeg: ffmpeg, cacheDir: cacheDir, root: root, libraryID: roots[0].ID}

	runScan(t, s, scanner.Request{})
	staged.goneFile = liveFile(t, db, staged.libraryID, departingFilmFile)
	staged.goneImage = derivedImageID(t, db, staged.libraryID, departingFilmFile)
	staged.liveImage = derivedImageID(t, db, staged.libraryID, stayingFilmFile)
	for _, id := range []string{staged.goneImage, staged.liveImage} {
		if !cachedFrameExists(t, cacheDir, id) {
			t.Fatalf("the first scan cached no frame at %q, so there is nothing for the sweep to "+
				"take or keep", id)
		}
	}

	removeUnder(t, root, departingFilmFile)
	for _, label := range []string{"the scan that tombstones the film", "the later clean scan"} {
		if status := runScan(t, s, scanner.Request{}); status.State != scanner.StateCompleted {
			t.Fatalf("%s ended %q (%s), want %q", label, status.State, status.Error, scanner.StateCompleted)
		}
	}
	tombstonedFile(t, db, staged.goneFile.ID)
	return staged
}

// scopedSweep is the staged tree scenario 22's two halves are each judged
// against: two roots, both already scanned and cached, with one file under the
// first replaced so that the frame it used to have is superseded and no row
// names it any more.
type scopedSweep struct {
	// scanner is the Scanner that ran the first scan, ready for a second.
	scanner *scanner.Scanner
	// cacheDir is where its frames are.
	cacheDir string
	// roots are the two library roots, in the order they were configured.
	roots []library.Library
	// superseded is the identifier of the frame nothing refers to any more.
	superseded string
}

// stageScopedSweep builds that tree.
//
// A helper rather than a shared fixture, because each half needs its own index,
// its own cache and its own two roots: the two rescans differ only in the
// request that drives them, and sharing anything between them would make the
// second half's result depend on the first half's having run.
func stageScopedSweep(t *testing.T) scopedSweep {
	t.Helper()

	db := openIndex(t)
	probe := newFFprobe(t)
	ffmpeg := newFFmpeg(t)
	cacheDir := newCacheDir(t)
	films := writeTree(t, "Casablanca.mp4")
	shorts := writeTree(t, "Metropolis.mp4")
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Kurzfilme", Type: library.TypeMovie, Path: shorts},
	)
	s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

	runScan(t, s, scanner.Request{})
	superseded := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
	if !cachedFrameExists(t, cacheDir, superseded) {
		t.Fatalf("the first scan cached no frame at %q; neither half of this scenario would "+
			"prove anything", superseded)
	}
	// The edit that strands it: a new size means a new identifier, so after the
	// rescan below no movie, series or episode row names this frame.
	writeFile(t, filepath.Join(films, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))

	return scopedSweep{scanner: s, cacheDir: cacheDir, roots: roots, superseded: superseded}
}

// untouchedProtection is the staged pair of roots that scenarios 33 and 34 are
// each judged against: a series root holding one episode the parser places and
// one file it cannot, a movie root whose own frame an edit has just stranded,
// and one scan already run over both so that every frame is in the cache.
//
// The unplaceable file is the whole point of it. Every indexed file is
// extracted from, and only one that parses into a title gets a row to name the
// result — so that file's frame is in the cache and in no image_id column
// anywhere, and the only thing that can spare it from the sweep is the produced
// set. A root that fails before thumbnailAll never reaches the pass that fills
// that set, which is why protectIndexed exists and why both scenarios stage
// exactly this file.
type untouchedProtection struct {
	// scanner is the Scanner that ran the first scan, ready for a second.
	scanner *scanner.Scanner
	// db is the index behind it, for reading rows back.
	db *storage.DB
	// cacheDir is where its frames are.
	cacheDir string
	// roots are the movie root and the series root, in that order.
	roots []library.Library
	// seriesRoot is the mount of the series root, which each scenario breaks in
	// its own way.
	seriesRoot string
	// stray is the identifier of the unplaceable file's cached frame: the one no
	// movie, series or episode row names.
	stray string
	// episode is the identifier of the placeable episode's frame, which both the
	// episode row and the series row name and which is therefore safe from the
	// sweep however the run goes. It is here so that the cache can be compared
	// whole rather than one file at a time.
	episode string
	// superseded is the identifier of the movie root's frame that the edit below
	// stranded: gone once the sweep runs, still there if a failed root held the
	// sweep back.
	superseded string
}

// stageUntouchedProtection builds that pair and leaves the series root intact,
// for the caller to break.
//
// A helper rather than a shared fixture, for stageScopedSweep's reason: the two
// scenarios fail the same root in two different ways, and each needs its own
// index, its own cache and its own mount to do it to.
func stageUntouchedProtection(t *testing.T) untouchedProtection {
	t.Helper()

	db := openIndex(t)
	probe := newFFprobe(t)
	ffmpeg := newFFmpeg(t)
	cacheDir := newCacheDir(t)
	films := writeTree(t, "Casablanca.mp4")
	series := writeTree(t,
		"Dark/Staffel 01/01 - Geheimnisse.mp4",
		"lost in the root.mp4",
	)
	roots := seedRoots(t, db,
		library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
		library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
	)
	s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

	runScan(t, s, scanner.Request{})

	staged := untouchedProtection{
		scanner:    s,
		db:         db,
		cacheDir:   cacheDir,
		roots:      roots,
		seriesRoot: series,
		stray:      derivedImageID(t, db, roots[1].ID, "lost in the root.mp4"),
		episode:    derivedImageID(t, db, roots[1].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
		superseded: derivedImageID(t, db, roots[0].ID, "Casablanca.mp4"),
	}

	// The preconditions, all four of them load-bearing: without any one, both
	// scenarios below would pass against a scanner that never learned to
	// protect anything.
	if entries := unmatchedFor(t, db, roots[1].ID); len(entries) != 1 ||
		entries[0].Path != "lost in the root.mp4" {
		t.Fatalf("the first scan reported %v as unplaceable, want exactly the stray file — "+
			"a file the parser placed after all would have a row naming its frame, and the "+
			"sweep would spare it for a reason these scenarios are not about",
			unmatchedPairs(entries))
	}
	for _, id := range []string{staged.stray, staged.episode, staged.superseded} {
		if !cachedFrameExists(t, cacheDir, id) {
			t.Fatalf("the first scan cached no frame at %q; there is nothing for the second "+
				"one to keep or collect", id)
		}
	}
	referenced, err := db.Images().ReferencedIDs(t.Context())
	if err != nil {
		t.Fatalf("reading which frames the rows name: %v", err)
	}
	if _, named := referenced[staged.stray]; named {
		t.Fatalf("a row names the stray file's frame %q, so the sweep would spare it whatever "+
			"produced held — the scenarios below would then prove nothing about "+
			"protectIndexed", staged.stray)
	}
	if _, named := referenced[staged.episode]; !named {
		t.Fatalf("no row names the placed episode's frame %q, so the cache comparison below "+
			"would be asserting the wrong shape", staged.episode)
	}

	// The edit that strands the movie root's frame: a new size means a new
	// identifier, so after the second scan no row names this one and it is an
	// orphan the sweep must collect — which is how each scenario tells a sweep
	// that ran from one that was held back.
	writeFile(t, filepath.Join(films, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))

	return staged
}

// checkUntouchedProtection asserts what a run whose series root failed
// untouched must have left on disk: the healthy root's orphan collected, and
// the failed root's unreferenced frame kept.
//
// Shared by scenarios 33 and 34 because the claim really is the same one — the
// two differ only in where inside scanRoot the series root gives up, and each
// asserts that difference itself before calling this.
func checkUntouchedProtection(t *testing.T, staged untouchedProtection) {
	t.Helper()

	current := derivedImageID(t, staged.db, staged.roots[0].ID, "Casablanca.mp4")
	if current == staged.superseded {
		t.Fatalf("the replaced film still derives %q; nothing was superseded, so the sweep "+
			"had no orphan to collect and half of this scenario would pass on a scanner "+
			"that sweeps nothing", staged.superseded)
	}

	want := []string{current + ".jpg", staged.episode + ".jpg", staged.stray + ".jpg"}
	slices.Sort(want)
	if got := cacheEntries(t, staged.cacheDir); !slices.Equal(got, want) {
		t.Errorf("the cache holds %v, want %v", got, want)
	}
	if cachedFrameExists(t, staged.cacheDir, staged.superseded) {
		t.Errorf("the sweep left %q, the frame of an encode no row names any more — the root "+
			"that failed wrote nothing, so it stranded nothing and must not hold the sweep "+
			"back for the root that did reconcile", staged.superseded)
	}
	// The assertion the fix is for. This frame belongs to a file the failed root
	// has indexed and could not place, so no row names it and the run that
	// failed never reached the pass that would have put it in produced.
	// protectIndexed is the only thing standing between it and the sweep.
	if !cachedFrameExists(t, staged.cacheDir, staged.stray) {
		t.Errorf("the sweep took %q, the frame of a file the failed root has indexed and "+
			"could not place — no row names it and that root never reached thumbnailAll, so "+
			"without protectIndexed it looks like an orphan; collecting it costs a full "+
			"ffmpeg the next time that root scans cleanly, on demand, to anyone who can "+
			"take the root away and give it back", staged.stray)
	}
}

// derivedImageID recomputes the identifier of one file's thumbnail from the row
// the index holds for it.
//
// Recomputed here rather than read back out of the title, because that is the
// property under test: the scanner has to be able to work out what a file's
// cached frame is called from a row it already has, without opening anything.
// Spelling the derivation out in the test is what would catch the scanner
// deriving it from something else — a probe timestamp, say — which would look
// right until the first rescan.
//
// It derives under testImageIDKey, the key scannerFrom gives every Scanner a
// scenario leaves unkeyed, so its answer only matches a Scanner built that
// way; a scenario that sets its own key has to recompute under that key
// instead. A refusal from library.ImageID fails t, since testImageIDKey is a
// valid key and one is a fault in the test.
func derivedImageID(t *testing.T, db *storage.DB, libraryID, relPath string) string {
	t.Helper()

	file := mediaFileAt(t, db, libraryID, relPath)
	id, err := library.ImageID(testImageIDKey, media.ThumbnailRecipe, libraryID, relPath,
		file.SizeBytes, file.ModTime.UnixNano())
	if err != nil {
		t.Fatalf("library.ImageID(%q) = %v, want an identifier", relPath, err)
	}
	return id
}

// movieNamed returns the one film under a root with the given title, failing
// the test when the index does not hold it.
func movieNamed(t *testing.T, db *storage.DB, libraryID, title string) library.Movie {
	t.Helper()

	for _, film := range moviesUnder(t, db, libraryID) {
		if film.Title == title {
			return film
		}
	}
	t.Fatalf("the index holds no film titled %q", title)
	return library.Movie{}
}

// checkImageID compares a title's image identifier against an expectation,
// rendering both as text so that a nil on either side reads as what it is.
func checkImageID(t *testing.T, subject string, got *string, want string) {
	t.Helper()

	if got == nil || *got != want {
		t.Errorf("%s.ImageID = %s, want %q — this is the name the cached frame is stored "+
			"under, so a wrong one is a tile with no picture", subject, show(got), want)
	}
}

// TestThumbnails checks what a scan generates, what it caches and what a second
// scan declines to do again. See the file header for the scenario list.
func TestThumbnails(t *testing.T) {
	t.Parallel()

	t.Run("a first scan gives every title a picture and caches one frame per file", func(t *testing.T) {
		// Attributes checked: the number of ffmpeg invocations and which files they
		// were for; Movie.ImageID, Episode.ImageID and Series.ImageID against
		// library.ImageID recomputed from the stored row; the cache directory's
		// entries; and the bytes of each cached file.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, "Casablanca.mp4", "Der Schuh des Manitu (2001).mp4")
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		want := []string{
			"01 - Geheimnisse.mp4", "02 - Lügen.mp4",
			"Casablanca.mp4", "Der Schuh des Manitu (2001).mp4",
		}
		if got := ffmpeg.extractedNames(t); !slices.Equal(got, want) {
			t.Fatalf("ffmpeg was run for %v, want once for each of %v — a title with no frame "+
				"grabbed is a tile the household sees as a grey rectangle", got, want)
		}

		// Recomputed rather than read back, because "the identifier is derivable
		// from a row the scanner already holds" is the whole reason a rescan can be
		// free. See derivedImageID.
		casablanca := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		manitu := derivedImageID(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4")
		first := derivedImageID(t, db, roots[1].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		second := derivedImageID(t, db, roots[1].ID, "Dark/Staffel 01/02 - Lügen.mp4")

		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID, casablanca)
		checkImageID(t, "Movie{Der Schuh des Manitu}",
			movieNamed(t, db, roots[0].ID, "Der Schuh des Manitu").ImageID, manitu)

		dark := seriesNamed(t, db, roots[1].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes, want 2", len(episodes))
		}
		checkImageID(t, "Episode{1}", episodes[0].ImageID, first)
		checkImageID(t, "Episode{2}", episodes[1].ImageID, second)
		// A series has no media file of its own, so it borrows its earliest
		// episode's. Two rows holding one identifier point at one cached frame,
		// which is a saving rather than a conflict.
		checkImageID(t, "Series{Dark}", dark.ImageID, first)

		cached := []string{casablanca + ".jpg", manitu + ".jpg", first + ".jpg", second + ".jpg"}
		slices.Sort(cached)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, cached) {
			t.Fatalf("the cache holds %v, want %v — one file per frame and nothing else", got, cached)
		}
		for _, id := range []string{casablanca, manitu, first, second} {
			if got := cachedFrame(t, cacheDir, id); !slices.Equal(got, cannedJPEG) {
				t.Errorf("the frame cached at %q is %d bytes, want the %d ffmpeg printed",
					id, len(got), len(cannedJPEG))
			}
		}
	})

	t.Run("a rescan of an untouched library forks no ffmpeg and rewrites nothing", func(t *testing.T) {
		// Attributes checked: the lines the fake ffmpeg's log gained; every cache
		// file's name, size and modification time; and Movie.UpdatedAt,
		// Series.UpdatedAt, Season.UpdatedAt and Episode.UpdatedAt across the two
		// runs.
		t.Parallel()

		// THE DONE-WHEN of issue #8. Generating thumbnails must not turn a rescan
		// of a library nobody touched into an hour of a Pi decoding frames it
		// already has — which is what any design keying the cache on something the
		// scanner cannot recompute would do. The identifier is derived from the
		// file's own identity, so the work is skipped after a stat.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, "Casablanca.mp4")
		series := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Serien", Type: library.TypeSeries, Path: series},
		)
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		firstExtractions := ffmpeg.extractions(t)
		if len(firstExtractions) != 3 {
			t.Fatalf("the first scan grabbed %d frames, want 3; the rest of this scenario would "+
				"prove nothing", len(firstExtractions))
		}

		// The cache is compared file by file rather than by count: a frame rewritten
		// under the name it already had is invisible to a listing and is exactly the
		// work this scenario says must not happen.
		cachedBefore := statCache(t, cacheDir)
		filmsBefore := moviesUnder(t, db, roots[0].ID)
		seriesBefore := seriesUnder(t, db, roots[1].ID)
		seasonsBefore := seasonsOf(t, db, seriesBefore[0].ID)
		episodesBefore := episodesOf(t, db, seriesBefore[0].ID)

		// Timestamps are stored to the second, so two scans inside one second would
		// compare equal whatever the second one wrote. One second is the whole cost
		// of making the assertions below mean something.
		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan grabbed frames from %v, want none — an unchanged file yields "+
				"the identifier it yielded last time, the cached frame is found with one stat, "+
				"and no ffmpeg is forked", gained)
		}

		cachedAfter := statCache(t, cacheDir)
		if !slices.Equal(slices.Sorted(maps.Keys(cachedBefore)), slices.Sorted(maps.Keys(cachedAfter))) {
			t.Errorf("the cache holds %v after the rescan, want the %v it held before",
				slices.Sorted(maps.Keys(cachedAfter)), slices.Sorted(maps.Keys(cachedBefore)))
		}
		for name, before := range cachedBefore {
			after, still := cachedAfter[name]
			if !still {
				// A frame that vanished is already reported by the key
				// comparison above; skipping it keeps one missing file from
				// failing twice with two different messages.
				continue
			}
			if !after.modTime.Equal(before.modTime) || after.size != before.size {
				t.Errorf("the cached frame %q was rewritten: %d bytes at %v, was %d bytes at %v — "+
					"a frame regenerated for a file nobody touched is the whole cost this design "+
					"exists to avoid", name, after.size, after.modTime, before.size, before.modTime)
			}
		}

		filmsAfter := moviesUnder(t, db, roots[0].ID)
		if len(filmsAfter) != 1 || !filmsAfter[0].UpdatedAt.Equal(filmsBefore[0].UpdatedAt) {
			t.Errorf("Movie.UpdatedAt moved from %v to %v across a no-op rescan — an image "+
				"identifier recomputed to a different value would rewrite the row every time",
				filmsBefore[0].UpdatedAt, filmsAfter[0].UpdatedAt)
		}
		seriesAfter := seriesUnder(t, db, roots[1].ID)
		if len(seriesAfter) != 1 || !seriesAfter[0].UpdatedAt.Equal(seriesBefore[0].UpdatedAt) {
			t.Errorf("Series.UpdatedAt moved from %v to %v across a no-op rescan",
				seriesBefore[0].UpdatedAt, seriesAfter[0].UpdatedAt)
		}
		seasonsAfter := seasonsOf(t, db, seriesBefore[0].ID)
		if len(seasonsAfter) != 1 || !seasonsAfter[0].UpdatedAt.Equal(seasonsBefore[0].UpdatedAt) {
			t.Errorf("Season.UpdatedAt moved from %v to %v across a no-op rescan",
				seasonsBefore[0].UpdatedAt, seasonsAfter[0].UpdatedAt)
		}
		episodesAfter := episodesOf(t, db, seriesBefore[0].ID)
		if len(episodesAfter) != len(episodesBefore) {
			t.Fatalf("the series holds %d episodes after the rescan, want %d",
				len(episodesAfter), len(episodesBefore))
		}
		for i := range episodesBefore {
			if !episodesAfter[i].UpdatedAt.Equal(episodesBefore[i].UpdatedAt) {
				t.Errorf("Episode{%s}.UpdatedAt moved from %v to %v across a no-op rescan",
					episodesBefore[i].Title, episodesBefore[i].UpdatedAt, episodesAfter[i].UpdatedAt)
			}
		}
	})

	t.Run("a file that changed gets a new identifier and a new cached frame", func(t *testing.T) {
		// Attributes checked: which file ffmpeg was run for on the rescan,
		// Movie.ImageID against the first run's and against the recomputed
		// identifier, and the presence and bytes of the file at the new name.
		t.Parallel()

		// The other half of the derivation: the identifier folds in the size and the
		// modification time, so a file replaced by a different encode gets a new
		// frame rather than keeping a picture of the film it used to be.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		firstExtractions := ffmpeg.extractions(t)
		before := movieNamed(t, db, roots[0].ID, "Casablanca")

		writeFile(t, filepath.Join(root, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))

		runScan(t, s, scanner.Request{})

		regrabbed := extractionsAfter(t, ffmpeg, firstExtractions)
		if len(regrabbed) != 1 || filepath.Base(regrabbed[0]) != "Casablanca.mp4" {
			t.Fatalf("the rescan grabbed frames from %v, want only the file that changed — "+
				"regrabbing its siblings would make one edit cost a whole library", regrabbed)
		}

		after := movieNamed(t, db, roots[0].ID, "Casablanca")
		if equal(before.ImageID, after.ImageID) {
			t.Errorf("Movie{Casablanca}.ImageID is still %s after the file was replaced; the "+
				"tile would keep showing a frame from the encode that is gone", show(after.ImageID))
		}
		checkImageID(t, "Movie{Casablanca}", after.ImageID,
			derivedImageID(t, db, roots[0].ID, "Casablanca.mp4"))
		if got := cachedFrame(t, cacheDir, *after.ImageID); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the frame cached under the new identifier is %d bytes, want the %d ffmpeg "+
				"printed", len(got), len(cannedJPEG))
		}
	})

	t.Run("a cached frame deleted by hand is regenerated", func(t *testing.T) {
		// Attributes checked: which file ffmpeg was run for on the rescan,
		// Movie.ImageID across the two runs, and the restored file's bytes.
		t.Parallel()

		// The self-healing direction that matters: somebody clearing the data
		// directory, or a partial restore, must not leave a row pointing at a file
		// that is not there — which no amount of database consistency would fix,
		// because the cache is not in the database.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		firstExtractions := ffmpeg.extractions(t)
		before := movieNamed(t, db, roots[0].ID, "Casablanca")
		if before.ImageID == nil {
			t.Fatal("the first scan left Movie{Casablanca}.ImageID nil; there is nothing to delete")
		}
		if err := os.Remove(filepath.Join(cacheDir, *before.ImageID+".jpg")); err != nil {
			t.Fatalf("deleting a cached frame by hand: %v", err)
		}

		runScan(t, s, scanner.Request{})

		regrabbed := extractionsAfter(t, ffmpeg, firstExtractions)
		if len(regrabbed) != 1 || filepath.Base(regrabbed[0]) != "Casablanca.mp4" {
			t.Fatalf("the rescan grabbed frames from %v, want only the one whose cached frame "+
				"was deleted", regrabbed)
		}

		after := movieNamed(t, db, roots[0].ID, "Casablanca")
		checkImageID(t, "Movie{Casablanca}", after.ImageID, *before.ImageID)
		if got := cachedFrame(t, cacheDir, *before.ImageID); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the restored frame is %d bytes, want the %d ffmpeg printed",
				len(got), len(cannedJPEG))
		}
	})

	t.Run("a library indexed before there were thumbnails is backfilled without a re-probe", func(t *testing.T) {
		// Attributes checked: the lines the fake ffprobe's log gained, the number of
		// ffmpeg invocations, and Movie.ImageID before and after.
		t.Parallel()

		// This is why the extraction pass runs over every file still present rather
		// than only the ones this scan probed. A library indexed by a build that had
		// no thumbnails has unchanged rows and an empty cache, and not one of its
		// files is ever a probe target — so tying the two passes together would make
		// a backfill cost a full re-probe of the whole library over SMB, which is
		// the one thing an incremental scan exists to avoid.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		runScan(t, newScanner(t, db, probe), scanner.Request{})
		probesBefore := probe.probes(t)
		if len(probesBefore) != 2 {
			t.Fatalf("the first scan probed %d files, want 2", len(probesBefore))
		}
		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Fatalf("Movie{Casablanca}.ImageID = %s after a scan with no ffmpeg, want nil; "+
				"there would be nothing to backfill", show(got))
		}
		if entries := cacheEntries(t, cacheDir); len(entries) != 0 {
			t.Fatalf("the cache holds %v before any thumbnailer existed, want nothing", entries)
		}

		// An ordinary incremental request, not a full one: the backfill has to come
		// for free with the scan a household already runs.
		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the backfilling scan ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}

		if reprobed := probesAfter(t, probe, probesBefore); len(reprobed) != 0 {
			t.Errorf("the backfilling scan probed %v, want nothing — nothing about these files "+
				"changed, and re-reading their headers over SMB to find that out is exactly "+
				"what an incremental scan is for", reprobed)
		}
		want := []string{"Casablanca.mp4", "Metropolis.mp4"}
		if got := ffmpeg.extractedNames(t); !slices.Equal(got, want) {
			t.Fatalf("ffmpeg was run for %v, want %v — every file present is a candidate for a "+
				"frame, not only the ones this scan probed", got, want)
		}
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID,
			derivedImageID(t, db, roots[0].ID, "Casablanca.mp4"))
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[0].ID, "Metropolis").ImageID,
			derivedImageID(t, db, roots[0].ID, "Metropolis.mp4"))
	})

	t.Run("a file with no probed runtime gets no frame and no report entry", func(t *testing.T) {
		// Attributes checked: MediaFile.DurationSeconds, the number of ffmpeg
		// invocations, Movie.ImageID, and the root's unmatched_file rows.
		t.Parallel()

		// The runtime is what places the frame — a tenth of the way in — so without
		// one there is no honest offset to seek to, and frame zero is a black
		// lead-in or a distributor card on most titles. A file this happens to is
		// still a perfectly good film, which is why it is not reported: the
		// unmatched list is what a household reads to find out what the scan could
		// not place, and a title with no picture is not one of those.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocument(t, probeJSON(undatedFormat, undatedH264Stream, undatedAACStream))
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		checkCounts(t, status.Counts, counts{seen: 2, added: 2})

		if got := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4").DurationSeconds; got != nil {
			t.Fatalf("MediaFile.DurationSeconds = %s, want nil; this scenario is about the file "+
				"that has none", show(got))
		}
		if grabbed := ffmpeg.extractions(t); grabbed != nil {
			t.Errorf("ffmpeg was run for %v, want never — there is no runtime to place a frame "+
				"in, and guessing at one caches a black rectangle under an identifier that says "+
				"the work is done", grabbed)
		}
		if entries := cacheEntries(t, cacheDir); len(entries) != 0 {
			t.Errorf("the cache holds %v, want nothing", entries)
		}
		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Errorf("Movie{Casablanca}.ImageID = %s, want nil", show(got))
		}
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — the film is indexed "+
				"and playable, it just has no picture", unmatched)
		}
	})

	t.Run("an ffmpeg that refuses one file costs that file its picture and nothing else", func(t *testing.T) {
		// Attributes checked: Status.State, the refused title's ImageID and that it
		// is still indexed, its neighbours' ImageID, the cache directory's entries,
		// and the root's unmatched_file rows.
		t.Parallel()

		// A failed extraction is not a verdict on the file the way a failed probe
		// is: it costs a thumbnail, never the title and never the root. Nothing in
		// this server branches on why one failed, which is why the reason is logged
		// and not stored.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		ffmpeg.refuses(t, "Casablanca.mp4")
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4", "Der Schuh des Manitu (2001).mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — one file's frame must not take the root "+
				"down with it", status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 3, added: 3})

		casablanca := movieNamed(t, db, roots[0].ID, "Casablanca")
		if casablanca.ImageID != nil {
			t.Errorf("Movie{Casablanca}.ImageID = %s, want nil — ffmpeg refused the file, so "+
				"there is no frame and the row must not claim one", show(casablanca.ImageID))
		}
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[0].ID, "Metropolis").ImageID,
			derivedImageID(t, db, roots[0].ID, "Metropolis.mp4"))
		checkImageID(t, "Movie{Der Schuh des Manitu}",
			movieNamed(t, db, roots[0].ID, "Der Schuh des Manitu").ImageID,
			derivedImageID(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4"))

		if entries := cacheEntries(t, cacheDir); len(entries) != 2 {
			t.Errorf("the cache holds %v, want the two frames that were grabbed and nothing for "+
				"the file that was refused", entries)
		}
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — a film without a "+
				"picture is not a file the household has to do anything about", unmatched)
		}
	})

	t.Run("a deployment with no ffmpeg scans normally and keeps the pictures it has", func(t *testing.T) {
		// Attributes checked: Status.State, Counts, MediaFile.DurationSeconds and
		// Movie.DurationSeconds after a re-probe, Movie.ImageID across the two runs,
		// and the number of ffmpeg invocations.
		t.Parallel()

		// Weaker than a nil Prober, deliberately: a scan with no ffprobe is refused
		// outright because nothing can be indexed without one, while a scan with no
		// ffmpeg indexes and reports exactly as it otherwise would. The half that is
		// easy to get wrong is the second run — Upsert writes every column it is
		// given, so a row rebuilt for an unrelated reason would throw the picture
		// away unless the stored identifier is carried forward.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		before := movieNamed(t, db, roots[0].ID, "Casablanca")
		if before.ImageID == nil {
			t.Fatal("the first scan left Movie{Casablanca}.ImageID nil; there is nothing to keep")
		}
		firstExtractions := ffmpeg.extractions(t)

		// The film is edited and re-probed, so its row is genuinely rewritten. A
		// rescan that changed nothing would skip the write altogether and prove
		// nothing about what the write carries forward.
		writeFile(t, filepath.Join(root, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))
		const rerunDuration = 2400.0
		probe.printsDocument(t, playableMP4JSON(rerunDuration))

		status := runScan(t, newScanner(t, db, probe), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan with no ffmpeg ended %q (%s), want %q — a library without "+
				"pictures is still a library the household can watch",
				status.State, status.Error, scanner.StateCompleted)
		}
		checkCounts(t, status.Counts, counts{seen: 2, updated: 1})

		after := movieNamed(t, db, roots[0].ID, "Casablanca")
		if !equal(after.DurationSeconds, new(rerunDuration)) {
			t.Fatalf("Movie{Casablanca}.DurationSeconds = %s, want %v — the row was not "+
				"rewritten, so what it kept says nothing", show(after.DurationSeconds), rerunDuration)
		}
		checkImageID(t, "Movie{Casablanca}", after.ImageID, *before.ImageID)
		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("ffmpeg was run for %v by a Scanner that has none", gained)
		}
	})

	t.Run("a scan with no thumbnailer mints no image id for a title new to the index", func(t *testing.T) {
		// Attributes checked: Status.State and Movie.ImageID for a title the index
		// has never held.
		t.Parallel()

		// The other half of keeping what it has. cmd/mediaserver withholds the
		// thumbnailer under a signing key too short to sign with, because every
		// id is keyed from it and is on the wire in every list response (#352);
		// that only holds if a nil Thumbnailer mints nothing at all.
		db := openIndex(t)
		probe := newFFprobe(t)
		root := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, newScanner(t, db, probe), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan with no thumbnailer ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}

		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Errorf("Movie{Casablanca}.ImageID = %q, want nil: a Scanner with no thumbnailer "+
				"has no frame to name, and an id it minted anyway would be keyed from a "+
				"secret the caller chose not to publish anything under", *got)
		}
	})

	t.Run("a series keeps its picture when a whole scan generates none", func(t *testing.T) {
		// Attributes checked: Series.ImageID and every Episode.ImageID across a
		// rescan by a Scanner with no ffmpeg, and the number of ffmpeg invocations.
		t.Parallel()

		// The series half of the scenario above, and the one that is easy to get
		// wrong. An episode reaches its stored identifier through carryImage, which
		// falls back to the row; a series does not — it recomputes its pick from
		// this run's results, and a run that produced nothing at all has no pick to
		// offer. Without a fallback of its own, seriesImage returns nil, Upsert
		// writes every column it is given, and a household that lost its ffmpeg
		// package comes back to a library whose every series tile has gone blank
		// while the episodes underneath still have pictures.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})

		runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})

		before := seriesNamed(t, db, roots[0].ID, "Dark")
		if before.ImageID == nil {
			t.Fatal("the first scan left Series{Dark}.ImageID nil; there is nothing to keep")
		}
		episodesBefore := episodesOf(t, db, before.ID)
		firstExtractions := ffmpeg.extractions(t)

		// An episode is edited and re-probed, so the series is genuinely rewritten:
		// a rescan that changed nothing would take upsertSeries' early return and
		// prove nothing about what a write carries forward.
		writeFile(t, filepath.Join(root, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
			minimalMP4(t, "01 - Geheimnisse.mp4", defaultFiller*4))
		probe.printsDocument(t, playableMP4JSON(2400.0))

		status := runScan(t, newScanner(t, db, probe), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan with no ffmpeg ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark}", after.ImageID, *before.ImageID)

		// The episodes are asserted too, because the failure this guards against is
		// asymmetric: they keep their pictures through carryImage whatever the
		// series does, so a suite that checked only them would stay green.
		episodesAfter := episodesOf(t, db, after.ID)
		if len(episodesAfter) != len(episodesBefore) {
			t.Fatalf("Dark holds %d episodes after the rescan, want %d",
				len(episodesAfter), len(episodesBefore))
		}
		for i, episode := range episodesAfter {
			if episodesBefore[i].ImageID == nil {
				continue
			}
			checkImageID(t, fmt.Sprintf("Episode{%s}", episode.Title),
				episode.ImageID, *episodesBefore[i].ImageID)
		}

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("ffmpeg was run for %v by a Scanner that has none", gained)
		}
	})

	t.Run("a series carries its earliest episode's picture and keeps it", func(t *testing.T) {
		// Attributes checked: Series.ImageID against each of the three episodes'
		// ImageID, and across a rescan.
		t.Parallel()

		// The pick is the earliest episode that has a frame — lowest season, then
		// lowest episode number — and it is sticky: without that rule an
		// intermittently failing extraction on the first episode would move the
		// series onto the second's picture, write the row, move its updated_at and
		// move back on the next scan, which a client watching for changes would see
		// as the library churning every night.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 02/01 - Anfänge.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		episodes := episodesOf(t, db, dark.ID)
		if len(episodes) != 3 {
			t.Fatalf("Dark holds %d episodes, want 3", len(episodes))
		}
		earliest := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		checkImageID(t, "Series{Dark}", dark.ImageID, earliest)
		// Named individually rather than only "not the others", so that a series
		// which picked season two's first episode fails with the reason visible.
		for _, other := range []string{
			"Dark/Staffel 01/02 - Lügen.mp4",
			"Dark/Staffel 02/01 - Anfänge.mp4",
		} {
			if id := derivedImageID(t, db, roots[0].ID, other); dark.ImageID != nil && *dark.ImageID == id {
				t.Errorf("Series{Dark}.ImageID is %q, the frame from %q, want the one from the "+
					"earliest episode", id, other)
			}
		}

		time.Sleep(1100 * time.Millisecond)
		runScan(t, s, scanner.Request{})

		again := seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark} after a rescan", again.ImageID, earliest)
		if !again.UpdatedAt.Equal(dark.UpdatedAt) {
			t.Errorf("Series{Dark}.UpdatedAt moved from %v to %v across a rescan that changed "+
				"nothing", dark.UpdatedAt, again.UpdatedAt)
		}
	})

	t.Run("a series indexed before there were thumbnails gains a picture", func(t *testing.T) {
		// Attributes checked: Series.ImageID before and after, Series.UpdatedAt,
		// the lines the fake ffprobe's log gained, and the number of ffmpeg
		// invocations.
		t.Parallel()

		// The series counterpart of the backfill above, and the one that catches
		// upsertSeries' third comparison term. That function returns early on a
		// series whose title and year have not moved, which is exactly a series
		// that has only just acquired a picture — so without ImageID in the
		// comparison the image is computed and then dropped, on every scan, for
		// ever, and no assertion about a movie can see it.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})

		// The first scan stands in for a build that had no thumbnails: it indexes
		// the library and leaves every image_id null.
		runScan(t, newScanner(t, db, probe), scanner.Request{})
		before := seriesNamed(t, db, roots[0].ID, "Dark")
		if before.ImageID != nil {
			t.Fatalf("Series{Dark}.ImageID = %s after a scan with no ffmpeg, want nil; there is "+
				"nothing to backfill", show(before.ImageID))
		}
		firstProbes := probesAfter(t, probe, nil)

		time.Sleep(1100 * time.Millisecond)

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the backfilling scan ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark}", after.ImageID,
			derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"))
		if !after.UpdatedAt.After(before.UpdatedAt) {
			t.Errorf("Series{Dark}.UpdatedAt is still %v after it gained a picture; the row was "+
				"not written, so the image was computed and thrown away", before.UpdatedAt)
		}
		// The whole point of running the pass over every present file rather than
		// over this scan's probe targets: nothing had to be re-read over the mount.
		if reprobed := probesAfter(t, probe, firstProbes); len(reprobed) != 0 {
			t.Errorf("the backfilling scan re-probed %v, want none — a backfill must not cost a "+
				"full re-read of the library over the network", reprobed)
		}
	})

	t.Run("a series keeps its picture when the episode it came from cannot be regenerated", func(t *testing.T) {
		// Attributes checked: Series.ImageID against the earliest episode's and
		// against the later one's, and Series.UpdatedAt.
		t.Parallel()

		// The stickiness rule, which nothing else reaches. It only bites when the
		// episode the series borrowed from has no image *this run* while a later
		// one does — so the cached frame has to be deleted as well as the
		// extraction made to fail, or the cache hit would re-supply the identifier
		// and the ordinary first-wins pick would return it anyway.
		//
		// Without the rule the series adopts episode two's picture and writes the
		// row; the next scan, with episode one extracting cleanly again, moves it
		// back and writes again — a library that churns every night untouched.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		before := seriesNamed(t, db, roots[0].ID, "Dark")
		earliest := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		later := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		checkImageID(t, "Series{Dark}", before.ImageID, earliest)

		// Both are needed: the refusal alone would still find the cached frame.
		ffmpeg.refuses(t, "01 - Geheimnisse.mp4")
		if err := os.Remove(filepath.Join(cacheDir, earliest+".jpg")); err != nil {
			t.Fatalf("removing the earliest episode's cached frame: %v", err)
		}

		// Timestamps are stored to the second, so a rescan inside one second
		// compares equal to the first whatever it wrote — as in the rescan
		// scenario above. It is what makes the UpdatedAt assertion below mean
		// anything.
		time.Sleep(1100 * time.Millisecond)
		runScan(t, s, scanner.Request{})

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		if after.ImageID != nil && *after.ImageID == later {
			t.Errorf("Series{Dark}.ImageID moved to %q, the later episode's frame, because the "+
				"earlier one could not be regenerated this run; it would move back on the next "+
				"scan and the tile would change for no reason anybody can see", later)
		}
		checkImageID(t, "Series{Dark}", after.ImageID, earliest)
		if !after.UpdatedAt.Equal(before.UpdatedAt) {
			t.Errorf("Series{Dark}.UpdatedAt moved from %v to %v though nothing about the series "+
				"changed", before.UpdatedAt, after.UpdatedAt)
		}
	})

	t.Run("a series does not desert a later episode's picture for an earlier one that only just became extractable", func(t *testing.T) {
		// Attributes checked: Series.ImageID against the later episode's own.
		t.Parallel()

		// seriesImage's own comment calls out the mistake this scenario exists
		// to catch: "No break once a pick is found" — because the stored image
		// may belong to an episode further down the walk, and stopping as soon
		// as any pick is found would never reach it. Every other series
		// scenario in this file has the stored image match the *first*
		// extractable episode the walk visits, so a `break` right after
		// `pick = effective` would still pass all of them; this is the one
		// case where the stored image belongs to a later episode than the
		// first one this run finds a picture for, which is exactly what makes
		// the rule load-bearing rather than decorative (#197, flagged in
		// review of #8).
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		// The earliest episode refuses from the very first scan, so the series
		// has nothing to pick from it and borrows the later one's picture
		// instead — the opposite starting point from every sticky-picture
		// scenario above, where the earliest episode is the one that succeeds.
		ffmpeg.refuses(t, "01 - Geheimnisse.mp4")
		runScan(t, s, scanner.Request{})
		later := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		checkImageID(t, "Series{Dark}", seriesNamed(t, db, roots[0].ID, "Dark").ImageID, later)

		// Now the earliest episode can extract cleanly, which is what a build
		// gaining a codec or a raised decode bound looks like from a scan's
		// point of view. It yields a picture of its own — a new one, since the
		// file itself was never touched and jpeg-v2 has not changed — and the
		// walk meets it before it ever reaches the episode the series already
		// points at.
		ffmpeg.stopsRefusing(t, "01 - Geheimnisse.mp4")
		runScan(t, s, scanner.Request{})

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		earliest := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		if after.ImageID != nil && *after.ImageID == earliest {
			t.Errorf("Series{Dark}.ImageID moved to %q, the earliest episode's brand-new frame — "+
				"the later episode's picture, %q, is still current and still one of this series' "+
				"own, so stopping the walk at the first pick found abandoned it for no reason "+
				"anybody asked for", earliest, later)
		}
		checkImageID(t, "Series{Dark}", after.ImageID, later)
	})

	t.Run("a series moves on when the episode it borrowed from leaves", func(t *testing.T) {
		// Attributes checked: Series.ImageID against the remaining episode's, and
		// that the departed episode's row is gone.
		t.Parallel()

		// The other half of the stickiness rule, and the reason it is written as
		// "still one of its own" rather than "keep whatever is stored". A series
		// that held on unconditionally would point at a cached frame for a file
		// that is no longer in the library, which nothing prunes and nothing would
		// ever correct.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		earliest := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		later := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		checkImageID(t, "Series{Dark}", seriesNamed(t, db, roots[0].ID, "Dark").ImageID, earliest)

		removeUnder(t, root, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		runScan(t, s, scanner.Request{})

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		if episodes := episodesOf(t, db, after.ID); len(episodes) != 1 {
			t.Fatalf("Dark holds %d episodes after one was removed, want 1", len(episodes))
		}
		checkImageID(t, "Series{Dark}", after.ImageID, later)
	})

	t.Run("a container this server cannot demux is skipped before ffmpeg is forked", func(t *testing.T) {
		// Attributes checked: MediaFile.Container and MediaFile.DurationSeconds,
		// the number of ffmpeg invocations across two scans, the cache
		// directory's entries, Movie.ImageID, the root's unmatched_file rows and
		// Status.State.
		t.Parallel()

		// A Matroska behind an .mp4 name is the case: ffprobe reads it, so it is
		// indexed with a runtime and a title, and ADR 0005 requires exactly that
		// rather than dropping it. What it cannot do is yield a frame — ffmpeg is
		// given a format whitelist — and a refusal caches nothing, so without a
		// check before the fork this file would cost a process and a warning on
		// every scan for the life of the library.
		//
		// The duration is deliberately present and ordinary, so that what this
		// scenario proves is the container test rather than the runtime one.
		//
		// Only Casablanca is given the Matroska document — Metropolis keeps
		// newFFprobe's own default, an ordinary playable MP4 — so that this
		// scenario is falsifiable against an over-broad pre-check. A single
		// library-wide document would make every file in the root a Matroska,
		// and "ffmpeg was never run" would then hold regardless of which
		// container triggered the skip: inverting media.ExtractableContainer's
		// predicate, or emptying the list library.IndexedContainer answers
		// from, would leave the scenario green either way (#197, flagged in
		// review of #8).
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocumentFor(t, "Casablanca.mp4",
			probeJSON(matroskaFormat(defaultDuration), h264Stream, aacStream))
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q — a file this server will not "+
				"play is still indexed", status.State, status.Error, scanner.StateCompleted)
		}

		file := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		if file.Container == nil || *file.Container != "matroska,webm" {
			t.Fatalf("MediaFile.Container = %s, want \"matroska,webm\"; the scenario would "+
				"otherwise be about something else", show(file.Container))
		}
		if !equal(file.DurationSeconds, new(defaultDuration)) {
			t.Fatalf("MediaFile.DurationSeconds = %s, want %v — with no runtime the skip "+
				"would be runtimeOf's rather than the container's",
				show(file.DurationSeconds), defaultDuration)
		}

		// Exactly Metropolis, not "none at all": the neighbour is what makes
		// this falsifiable, on the same rule scenario 35's own comment states
		// for the pixel-cost gate — a skip that applied to both containers
		// would satisfy an assertion of zero extractions while taking every
		// picture in the household away.
		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Metropolis.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want only Metropolis.mp4 — the Matroska is refused "+
				"by the format whitelist and its neighbour is not", got)
		}
		metropolis := derivedImageID(t, db, roots[0].ID, "Metropolis.mp4")
		if entries := cacheEntries(t, cacheDir); !slices.Equal(entries, []string{metropolis + ".jpg"}) {
			t.Errorf("the cache holds %v, want just %q", entries, metropolis+".jpg")
		}
		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Errorf("Movie{Casablanca}.ImageID = %s, want nil", show(got))
		}
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[0].ID, "Metropolis").ImageID, metropolis)
		// Not an unmatched file: it was placed, it has a title, and the household
		// can see why it will not play from the media details rather than from
		// the scan report.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %d unmatched files, want none", len(unmatched))
		}

		// The second act, and the reason the check sits before the fork rather
		// than being left to ffmpeg: a refusal writes nothing, so a design that
		// discovered this by failing would discover it again on every scan.
		//
		// extractionsAfter is what this needs now that the first act does
		// extract from Metropolis: a bare count would keep passing even if the
		// rescan re-extracted every file, Casablanca included.
		firstExtractions := ffmpeg.extractions(t)
		runScan(t, s, scanner.Request{})
		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want nothing — Metropolis is unchanged and "+
				"already cached, and Casablanca can never yield a frame, so both must cost a "+
				"skip rather than a process", gained)
		}
	})

	t.Run("a series lets go of a picture whose episode has left", func(t *testing.T) {
		// Attributes checked: Series.ImageID before and after, Series.UpdatedAt,
		// the surviving episode's ImageID, and the episode count.
		t.Parallel()

		// The other end of the stickiness rule. A series holds an image only
		// while some episode of its own still carries it, so when the episode it
		// borrowed from leaves and no survivor has a picture, the series lets go
		// rather than keeping an identifier that names a frame nothing refers to
		// — nothing prunes the cache, so a row that kept it would point at that
		// file for ever.
		//
		// Episode two is refused from the start, so it never has an image to
		// offer as a replacement. Without that the series would simply move to
		// it and this would be "a series moves on when the episode it borrowed
		// from leaves" again.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		ffmpeg.refuses(t, "02 - Lügen.mp4")
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})

		before := seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark}", before.ImageID,
			derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4"))
		episodes := episodesOf(t, db, before.ID)
		if len(episodes) != 2 {
			t.Fatalf("Dark holds %d episodes, want 2; the precondition below would pass "+
				"without episode two existing at all", len(episodes))
		}
		if episodes[1].ImageID != nil {
			t.Fatalf("Episode{2}.ImageID = %s, want nil; it has a picture to offer, so the "+
				"series would simply move to it and the second act would prove nothing",
				show(episodes[1].ImageID))
		}

		removeUnder(t, root, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		// Timestamps are stored to the second, so a rescan inside one second
		// compares equal whatever it wrote — which the UpdatedAt check needs
		// ruled out.
		time.Sleep(1100 * time.Millisecond)
		runScan(t, s, scanner.Request{})

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		if after.ImageID != nil {
			t.Errorf("Series{Dark}.ImageID = %s after the episode it borrowed from left, "+
				"want nil — a row that kept it would pin a dead frame in the cache, "+
				"because a referenced identifier is what the sweep will not collect",
				show(after.ImageID))
		}
		if !after.UpdatedAt.After(before.UpdatedAt) {
			t.Errorf("Series{Dark}.UpdatedAt is still %v; the row was not written, so the "+
				"cleared image was computed and thrown away", before.UpdatedAt)
		}
		survivors := episodesOf(t, db, after.ID)
		if len(survivors) != 1 {
			t.Fatalf("Dark holds %d episodes after one was removed, want 1", len(survivors))
		}
		// What makes "the series has nothing left to borrow" an assertion rather
		// than an assumption: a refusal that quietly stopped working would leave
		// this episode with a picture and the series clearing for the wrong
		// reason.
		if survivors[0].ImageID != nil {
			t.Errorf("Episode{2}.ImageID = %s, want nil", show(survivors[0].ImageID))
		}
	})

	t.Run("the cache is written where only this household can read it", func(t *testing.T) {
		// Attributes checked: the permission bits of every cached file, and of the
		// directory holding them.
		t.Parallel()

		// The frames are of files the household can already read, so this is not a
		// credential and does not take the signing key's 0600. What it must not be
		// is world-readable: the data directory is held to the same floor by
		// internal/storage, and a cache that widened it would be a hole opened by
		// the least important thing in the server.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4")
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})

		entries := cacheEntries(t, cacheDir)
		if len(entries) != 1 {
			t.Fatalf("the cache holds %v, want the one frame that was grabbed", entries)
		}
		// Exactly 0640, because writeAtomically chmods the file explicitly rather
		// than leaving it to the umask — which would only ever subtract, and would
		// make this assertion depend on whoever ran the test.
		//
		// The group-read bit is load-bearing beyond the mode itself: ADR 0012
		// accepts that the frame's name is an image id the same group can list
		// on the strength of that group being able to read the frame too. A
		// narrowing to 0600 is therefore not a tightening but a reopening of
		// #354, and this is where it should fail with that said.
		info, err := os.Stat(filepath.Join(cacheDir, entries[0]))
		if err != nil {
			t.Fatalf("stat on the cached frame: %v", err)
		}
		if got := info.Mode().Perm(); got != 0o640 {
			t.Errorf("the cached frame is mode %o, want 640 — createTemp makes it 600, which "+
				"is narrower than the group internal/storage deliberately admits to the data "+
				"directory, and ADR 0012 accepts the frame's name being a listable image id only "+
				"because that group can read the frame as well", got)
		}

		// The directory is created with MkdirAll, whose mode the umask does mask, so
		// what is asserted is the part that has to hold whatever the umask is: no
		// bit beyond the 0750 that was asked for, and nothing at all for others.
		dirInfo, err := os.Stat(cacheDir)
		if err != nil {
			t.Fatalf("stat on the cache directory: %v", err)
		}
		mode := dirInfo.Mode().Perm()
		if mode&^0o750 != 0 {
			t.Errorf("the cache directory is mode %o, want no bit beyond 750", mode)
		}
		if mode&0o007 != 0 {
			t.Errorf("the cache directory is mode %o, want no permissions for others", mode)
		}
	})

	t.Run("a cached frame is complete or absent, and leaves no litter", func(t *testing.T) {
		t.Parallel()

		// The stat in the extraction pass treats any file at the cached name as the
		// finished work, so a truncated JPEG would be cached as though it were an
		// image and — because the identifier is derived and stable — never
		// regenerated. writeAtomically therefore writes to a temporary name in the
		// same directory and renames it into place, and removes the temporary file
		// on every path that does not reach the rename.
		t.Run("a completed scan leaves one whole frame per file and nothing else", func(t *testing.T) {
			// Attributes checked: the name of every entry in the cache directory
			// against the identifier pattern, and the bytes of each.
			t.Parallel()

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			cacheDir := newCacheDir(t)
			root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4", "Der Schuh des Manitu (2001).mp4")
			seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

			runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})

			entries := cacheEntries(t, cacheDir)
			if len(entries) != 3 {
				t.Fatalf("the cache holds %v, want one frame per file", entries)
			}
			for _, name := range entries {
				// A temporary file left behind is named "<identifier>.jpg.1234567",
				// which this pattern rejects.
				if !cachedImageName.MatchString(name) {
					t.Errorf("the cache holds %q, which is not an identifier and an extension — "+
						"a leftover temporary file is a partial JPEG nothing will ever clean up",
						name)
				}
				raw, err := os.ReadFile(filepath.Join(cacheDir, name))
				if err != nil {
					t.Fatalf("reading %q: %v", name, err)
				}
				if !slices.Equal(raw, cannedJPEG) {
					t.Errorf("the frame cached at %q is %d bytes, want the %d ffmpeg printed — a "+
						"short one would be served as an image and never regenerated",
						name, len(raw), len(cannedJPEG))
				}
			}
		})

		t.Run("a cache that cannot be written leaves nothing behind", func(t *testing.T) {
			// Attributes checked: Status.State, Movie.ImageID, the entries in the
			// cache directory, and the root's unmatched_file rows.
			t.Parallel()

			if os.Geteuid() == 0 {
				t.Skip("skipping: running as root, which can write into a directory with no write bit")
			}

			db := openIndex(t)
			probe := newFFprobe(t)
			ffmpeg := newFFmpeg(t)
			root := writeTree(t, "Casablanca.mp4")
			roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

			// A full disk is the case this stands in for. The directory is there and
			// can be stat'ed through, so the extraction runs and only the write
			// fails, which is the path that must leave neither a partial file at the
			// final name nor a temporary one beside it.
			cacheDir := filepath.Join(t.TempDir(), "thumbnails")
			if err := os.Mkdir(cacheDir, 0o500); err != nil {
				t.Fatalf("staging an unwritable cache directory: %v", err)
			}
			t.Cleanup(func() {
				// Restored so that the temporary directory can be removed at the end;
				// a cleanup that failed here would bury the scenario's own result.
				if err := os.Chmod(cacheDir, 0o700); err != nil {
					t.Errorf("restoring the cache directory's mode: %v", err)
				}
			})

			status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
			if status.State != scanner.StateCompleted {
				t.Fatalf("Status.State = %q (%s), want %q — a cache that cannot be written costs "+
					"pictures, not the library", status.State, status.Error, scanner.StateCompleted)
			}

			if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
				t.Errorf("Movie{Casablanca}.ImageID = %s, want nil — nothing was cached, so a row "+
					"claiming a frame would point at a file that is not there", show(got))
			}
			if entries := cacheEntries(t, cacheDir); len(entries) != 0 {
				t.Errorf("the cache holds %v after a failed write, want nothing at all: neither a "+
					"truncated frame at the final name nor a temporary file beside it", entries)
			}
			if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
				t.Errorf("the scan reported %v as unplaceable, want nothing", unmatched)
			}
		})
	})

	t.Run("a thumbnailer with nowhere to cache is refused at construction", func(t *testing.T) {
		// Attributes checked: the error scanner.New returns, its message, and that
		// no Scanner came back with it.
		t.Parallel()

		// Caught at startup rather than at the first scan, for the reason the other
		// three requirements are: by the time a scan runs, the household has already
		// pressed the button — and a Thumbnailer with an empty directory would grab
		// every frame in the library and write each one into the process's working
		// directory.
		s, err := scanner.New(scanner.Options{
			DB:          openIndex(t),
			Prober:      newFFprobe(t).prober(t),
			Extensions:  indexedExtensions,
			Logger:      storagetest.DiscardLogger(),
			Thumbnailer: newFFmpeg(t).thumbnailer(t),
		})
		if err == nil {
			t.Fatal("New() = nil, want an error for a thumbnailer with no cache directory")
		}
		if s != nil {
			t.Error("New() returned a Scanner alongside the error")
		}
		if !strings.Contains(err.Error(), "thumbnail") {
			t.Errorf("New() = %v, want the message to name the thumbnail cache directory so "+
				"that an operator can see which option was missing", err)
		}
	})

	t.Run("a superseded frame is swept and its untouched neighbour is not", func(t *testing.T) {
		// Attributes checked: the cache directory's entries against the two
		// current identifiers, and the size and modification time of the
		// untouched film's cached frame across the rescan.
		t.Parallel()

		// THE DONE-WHEN of issue #193. Every edit to a file used to leave the
		// frame of the encode that is gone in the cache for ever, so a library
		// that is re-encoded once a year grows a second copy of itself in
		// pictures on a disk the Pi has little of.
		//
		// The neighbour is half the scenario rather than a control: a sweep that
		// reached the right answer by regenerating everything would leave the
		// cache looking correct and would have cost exactly the hour of decoding
		// issue #8's done-when exists to prevent. Its modification time is what
		// says no ffmpeg ran.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		superseded := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		metropolis := derivedImageID(t, db, roots[0].ID, "Metropolis.mp4")
		before := statCache(t, cacheDir)
		if len(before) != 2 {
			t.Fatalf("the first scan cached %v, want one frame per file", slices.Sorted(maps.Keys(before)))
		}

		writeFile(t, filepath.Join(root, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		current := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		if current == superseded {
			t.Fatalf("the replaced film still derives %q; nothing was superseded and the "+
				"assertion below would pass on a scanner that sweeps nothing", superseded)
		}

		want := []string{current + ".jpg", metropolis + ".jpg"}
		slices.Sort(want)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, want) {
			t.Errorf("the cache holds %v, want %v — exactly the frames the rows name, with "+
				"the picture of the encode that is gone collected", got, want)
		}

		// The neighbour, byte for byte and to the nanosecond: a rewrite lands
		// under the name it already had, so a listing cannot see it.
		after := statCache(t, cacheDir)
		kept, still := after[metropolis+".jpg"]
		was := before[metropolis+".jpg"]
		if !still {
			t.Fatalf("the sweep took %q, the frame of a film nobody touched", metropolis)
		}
		if kept.size != was.size || !kept.modTime.Equal(was.modTime) {
			t.Errorf("the cached frame %q is %d bytes at %v, was %d bytes at %v — the sweep "+
				"provoked a regeneration, which is the whole cost a derived identifier exists "+
				"to avoid", metropolis, kept.size, kept.modTime, was.size, was.modTime)
		}
	})

	t.Run("a picture this run could not regenerate is not swept", func(t *testing.T) {
		// Attributes checked: the bytes read back at the identifier the row still
		// carries, Movie.ImageID, and that no file exists at the identifier the
		// replaced file would derive.
		t.Parallel()

		// The decisive one. carryImage and seriesImage both keep an identifier a
		// run did not regenerate — a failed extraction, a deployment that lost its
		// ffmpeg, a file with no runtime to place a frame in — so the referenced
		// set has to be read from the movie, series and episode rows and not from
		// the maps thumbnailAll returned. An implementation that built it from
		// this run's own work deletes the picture of every title whose file
		// nobody touched, and would look right on a library where every
		// extraction succeeds.
		//
		// Both halves are needed. The refusal alone leaves the identifier
		// unchanged, so the frame is still named by this run's map; replacing the
		// file alone succeeds and supersedes it honestly. Together they are the
		// state the fallback exists for: the row keeps the old identifier, the
		// old file is the only picture the film has, and no new one was written.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		kept := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID, kept)

		ffmpeg.refuses(t, "Casablanca.mp4")
		writeFile(t, filepath.Join(root, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q — a refused extraction costs a picture, "+
				"never the root", status.State, status.Error, scanner.StateCompleted)
		}

		wouldBe := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		if wouldBe == kept {
			t.Fatalf("the replaced film still derives %q, so this run had nothing new to fail "+
				"at and the scenario is not the one it claims to be", kept)
		}
		if cachedFrameExists(t, cacheDir, wouldBe) {
			t.Fatalf("a frame was cached at %q though ffmpeg refused the file; the row would "+
				"then name a picture that exists and the assertion below would be free", wouldBe)
		}

		// The whole point: the row still names the old frame, so the old frame
		// has to still be there.
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID, kept)
		if !cachedFrameExists(t, cacheDir, kept) {
			t.Fatalf("the sweep deleted %q, which Movie{Casablanca}.ImageID still names — the "+
				"referenced set was built from what this run extracted rather than from the "+
				"rows, so every title whose file nobody touched loses its picture", kept)
		}
		if got := cachedFrame(t, cacheDir, kept); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the kept frame is %d bytes, want the %d ffmpeg printed", len(got), len(cannedJPEG))
		}
	})

	t.Run("a root that fails before it wrote anything does not stop the sweep for the roots that reconciled", func(t *testing.T) {
		// Attributes checked: Status.State, that the superseded frame under the
		// root that did reconcile is gone, and that the unreadable root's own
		// frame is still there at the size and modification time it had, with
		// Movie.ImageID on its row unchanged.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// The narrow reading of the rule, and issue #201. A root whose walk
		// never got off the ground wrote nothing at all — no probe applied, no
		// row removed, no title reconciled — so every identifier its half of the
		// library refers to is exactly the one the last successful scan left
		// there, and its half of the referenced set is complete. The rows under
		// the roots that did reconcile are complete too, because those roots
		// finished. Between them the set is a true statement about the whole
		// library, and refusing to sweep on it meant a household with one drive
		// unplugged never reclaimed a byte for as long as it stayed unplugged.
		//
		// So both halves are asserted here, and they are the two halves of the
		// claim: the dead frame under the healthy root goes, and the live frame
		// under the failed root — which this run could not have regenerated,
		// nor even re-derived an identifier for — stays exactly where it is.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		films := writeTree(t, "Casablanca.mp4")
		shorts := writeTree(t, "Metropolis.mp4")
		roots := seedRoots(t, db,
			library.Library{Name: "Filme", Type: library.TypeMovie, Path: films},
			library.Library{Name: "Kurzfilme", Type: library.TypeMovie, Path: shorts},
		)
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		superseded := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		if !cachedFrameExists(t, cacheDir, superseded) {
			t.Fatalf("the first scan cached no frame at %q", superseded)
		}
		// The frame of the root that is about to fail, and the one the sweep
		// must not confuse for an orphan just because this run learned nothing
		// new about it.
		stranded := derivedImageID(t, db, roots[1].ID, "Metropolis.mp4")
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[1].ID, "Metropolis").ImageID, stranded)
		before := statCache(t, cacheDir)
		if _, ok := before[stranded+".jpg"]; !ok {
			t.Fatalf("the first scan cached no frame at %q, so the second root has nothing to "+
				"keep and half of this scenario would pass on any scanner", stranded)
		}

		writeFile(t, filepath.Join(films, "Casablanca.mp4"), minimalMP4(t, "Casablanca.mp4", defaultFiller*4))
		if err := os.Chmod(shorts, 0o000); err != nil {
			t.Fatalf("making the second library root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(shorts, 0o700)
		})

		status := runScan(t, s, scanner.Request{})
		// Unchanged by the fix, and deliberately so: what a walk that would not
		// run costs is still the whole run's verdict. Only the sweep's licence
		// was ever at stake.
		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q — the scenario needs a run that failed",
				status.State, status.Error, scanner.StateFailed)
		}

		current := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		if current == superseded {
			t.Fatalf("the replaced film still derives %q; nothing was superseded and the "+
				"assertion below would pass on a scanner that sweeps nothing", superseded)
		}

		want := []string{current + ".jpg", stranded + ".jpg"}
		slices.Sort(want)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, want) {
			t.Errorf("the cache holds %v, want %v — a root that failed at its walk wrote no row "+
				"and so stranded no frame, and holding the sweep back for it leaves the dead "+
				"picture of a root that did reconcile in the cache for as long as that root "+
				"stays unreadable", got, want)
		}
		if cachedFrameExists(t, cacheDir, superseded) {
			t.Errorf("the sweep left %q, the frame of an encode no row names any more, because "+
				"another root could not be read — the failing root wrote nothing, so it stranded "+
				"nothing and takes nothing with it", superseded)
		}

		// The other half. Nothing under the failed root was re-read, so its row
		// still names the frame it named before, and that frame has to be
		// untouched — byte length and mtime, since a deletion and a
		// regeneration are both visible there and neither may happen.
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[1].ID, "Metropolis").ImageID, stranded)
		after := statCache(t, cacheDir)
		kept, still := after[stranded+".jpg"]
		if !still {
			t.Fatalf("the sweep took %q, which Movie{Metropolis}.ImageID still names — the run "+
				"could not read that root, so it learned nothing that makes the frame an orphan",
				stranded)
		}
		was := before[stranded+".jpg"]
		if kept.size != was.size || !kept.modTime.Equal(was.modTime) {
			t.Errorf("the cached frame %q is %d bytes at %v, was %d bytes at %v — the run rewrote "+
				"the picture of a root it never read", stranded, kept.size, kept.modTime,
				was.size, was.modTime)
		}
	})

	t.Run("only a run that reconciled every root sweeps", func(t *testing.T) {
		t.Parallel()

		// The scoped half of the same rule, and the reason the flag is computed in
		// resolveRoots rather than read off the Request: a request that names
		// every root covers the library exactly as completely as one that names
		// none, and two requests that scan the same library have to do the same
		// thing. The second half below is the only cover for that arm.
		t.Run("a request naming one of two roots leaves the superseded frame", func(t *testing.T) {
			// Attributes checked: Status.State, and whether the superseded frame
			// is still in the cache.
			t.Parallel()

			staged := stageScopedSweep(t)

			status := runScan(t, staged.scanner, scanner.Request{
				LibraryIDs: []string{staged.roots[0].ID},
			})
			if status.State != scanner.StateCompleted {
				t.Fatalf("the scoped rescan ended %q (%s), want %q",
					status.State, status.Error, scanner.StateCompleted)
			}

			if !cachedFrameExists(t, staged.cacheDir, staged.superseded) {
				t.Errorf("a scan of one root out of two took %q; a frame another root's run was "+
					"in the middle of writing is in no row yet, which is what this clause keeps "+
					"safe", staged.superseded)
			}
		})

		t.Run("a request naming both roots sweeps it", func(t *testing.T) {
			// Attributes checked: Status.State, and whether the superseded frame
			// is still in the cache.
			t.Parallel()

			staged := stageScopedSweep(t)

			status := runScan(t, staged.scanner, scanner.Request{
				LibraryIDs: []string{staged.roots[0].ID, staged.roots[1].ID},
			})
			if status.State != scanner.StateCompleted {
				t.Fatalf("the rescan ended %q (%s), want %q",
					status.State, status.Error, scanner.StateCompleted)
			}

			if cachedFrameExists(t, staged.cacheDir, staged.superseded) {
				t.Errorf("a scan naming every root left %q behind; spelling the request out root "+
					"by root reconciles the same library as leaving it empty, and has to sweep "+
					"the same way", staged.superseded)
			}
		})
	})

	t.Run("an episode that left releases its frame as soon as it is tombstoned, and one two rows name does not", func(t *testing.T) {
		// Attributes checked: whether each episode's cached frame is still there
		// after the scan that tombstones its file and again after the row is
		// reaped, Series.ImageID, and the episode count.
		t.Parallel()

		// The series case, and the one that catches a sweep built on the movie
		// table alone. The earliest episode's frame is named twice — by the
		// episode row and by the series row that borrowed it — so an
		// implementation that read only two of the three columns would still
		// spare it here by accident. What it could not do is spare it if the
		// episode column were the one it missed, which is why the departed
		// episode's frame is asserted to be gone as well: the two together say
		// the union is over the rows that actually carry an identifier.
		//
		// Issue #98 made that release wait for the reap: tombstoning a file
		// left the episode row standing, image_id and all, and the sweep read
		// that as the frame still spoken for — the cost docs/decisions/0011
		// recorded. #374 removed the wait: a title hidden behind its file's
		// tombstone speaks for nothing, so the scan that tombstones the file
		// already sweeps the frame. The reap is still driven afterwards, with a
		// cutoff in the future because mediaFileReapAfter is thirty days and
		// unexported, to pin that the cascade it fires leaves the series'
		// own picture alone.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Dark/Staffel 01/02 - Lügen.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		first := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		second := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/02 - Lügen.mp4")
		checkImageID(t, "Series{Dark}", seriesNamed(t, db, roots[0].ID, "Dark").ImageID, first)
		if !cachedFrameExists(t, cacheDir, second) {
			t.Fatalf("the first scan cached no frame at %q, so there is nothing to release", second)
		}

		removeUnder(t, root, "Dark/Staffel 01/02 - Lügen.mp4")

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the rescan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		dark := seriesNamed(t, db, roots[0].ID, "Dark")
		if episodes := episodesOf(t, db, dark.ID); len(episodes) != 1 {
			t.Fatalf("Dark holds %d episodes after one was removed, want 1", len(episodes))
		}
		// Gone already: the episode row survived the tombstone, but it is hidden
		// from every listing, so the image_id it still carries keeps nothing a
		// household can see on screen (#374).
		if cachedFrameExists(t, cacheDir, second) {
			t.Errorf("the frame at %q is still cached after the scan that tombstoned its episode's "+
				"file — that title is hidden from every listing, so the frame is kept for nobody "+
				"for the whole retention window (#374)", second)
		}

		// The retention window elapses. A cutoff in the future reaps every
		// tombstoned row under the root, firing the cascade onto the episode.
		reaped, err := db.MediaFiles().ReapTombstoned(t.Context(), roots[0].ID, time.Now().Add(time.Hour))
		if err != nil {
			t.Fatalf("ReapTombstoned() = %v, want nil", err)
		}
		if reaped != 1 {
			t.Fatalf("ReapTombstoned() reaped %d rows, want the one tombstoned file — the rest "+
				"of this scenario turns on the cascade it fires", reaped)
		}

		// The scan that follows the reap has nothing left to collect for the
		// departed episode, and must not bring its frame back.
		status = runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the post-reap scan ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}
		if cachedFrameExists(t, cacheDir, second) {
			t.Errorf("the frame at %q is still cached though the episode it was taken from has "+
				"been reaped out of the index; nothing will ever name it again", second)
		}

		// Named by two rows, and it only takes one of them to keep it.
		dark = seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark}", dark.ImageID, first)
		if !cachedFrameExists(t, cacheDir, first) {
			t.Errorf("the sweep took %q, which both Series{Dark}.ImageID and the surviving "+
				"episode still name", first)
		}
	})

	t.Run("a film whose file is tombstoned loses its cached frame to the next clean scan, and a live film keeps its own", func(t *testing.T) {
		// Attributes checked: Status.State of each scan and MediaFile.DeletedAt
		// on the vanished film's row (both inside stageTombstonedFilm), and
		// whether each film's cached frame is present after the later clean
		// scan.
		t.Parallel()

		// THE DONE-WHEN of issue #374. A tombstoned file's title is hidden from
		// every listing, yet before #374 the movie row's image_id kept the frame
		// in ReferencedIDs and protectSurvivors re-added it to produced on every
		// scan the file stayed absent — so the picture of a film nobody can
		// open sat on the Pi's disk for the whole thirty-day retention window.
		staged := stageTombstonedFilm(t)

		if cachedFrameExists(t, staged.cacheDir, staged.goneImage) {
			t.Errorf("the frame at %q is still cached after a clean scan of every root — its film's "+
				"file is tombstoned, so no listing shows that title and the frame is kept for "+
				"nobody until the reap (#374)", staged.goneImage)
		}
		if !cachedFrameExists(t, staged.cacheDir, staged.liveImage) {
			t.Errorf("the sweep took %q, the frame of a film whose file never left — releasing a "+
				"tombstoned title's picture must not reach a live one", staged.liveImage)
		}
	})

	t.Run("a tombstoned film that comes back at the same path gets a frame again", func(t *testing.T) {
		// Attributes checked: Status.State, the base names ffmpeg was run for on
		// the scan that brings the film back, Movie.ImageID against the
		// identifier derived from the resurrected row, and the bytes cached
		// under it.
		t.Parallel()

		// A guard on #374 rather than a reproduction of it. Releasing a
		// tombstoned title's frame early is only safe because a resurrection
		// is extracted for afresh; a fix that also left thumbnailAll believing
		// the row's old frame was still on disk would hand the returning film
		// a tile with no picture.
		staged := stageTombstonedFilm(t)

		writeMedia(t, staged.root, departingFilmFile, defaultFiller)
		before := staged.ffmpeg.extractions(t)
		status := runScan(t, staged.scanner, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan that brought the film back ended %q (%s), want %q",
				status.State, status.Error, scanner.StateCompleted)
		}

		back := liveFile(t, staged.db, staged.libraryID, departingFilmFile)
		if back.ID != staged.goneFile.ID {
			t.Fatalf("MediaFile.ID = %q after the film came back, want %q — the scenario is about a "+
				"resurrected row, not a freshly indexed one", back.ID, staged.goneFile.ID)
		}
		if got := extractionsAfter(t, staged.ffmpeg, before); !slices.Equal(got, []string{departingFilmFile}) {
			t.Errorf("the scan that brought the film back ran ffmpeg for %v, want exactly [%s]",
				got, departingFilmFile)
		}
		current := derivedImageID(t, staged.db, staged.libraryID, departingFilmFile)
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, staged.db, staged.libraryID, "Casablanca").ImageID, current)
		if !cachedFrameExists(t, staged.cacheDir, current) {
			t.Fatalf("no frame is cached at %q, the identifier the resurrected film's row names — "+
				"the household gets its film back with no picture", current)
		}
		if got := cachedFrame(t, staged.cacheDir, current); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the resurrected film's frame is %d bytes, want the %d ffmpeg printed",
				len(got), len(cannedJPEG))
		}
	})

	t.Run("a half-written frame left by an earlier process is collected", func(t *testing.T) {
		// Attributes checked: that the staged temporary name is gone from the
		// cache directory, and every remaining entry against the identifier
		// pattern.
		t.Parallel()

		// writeAtomically removes its own temporary file on every path that does
		// not reach the rename, so this residue only exists when a process died
		// between the two — a SIGKILL, a power cut on the Pi. No deferred call
		// runs then, so nothing else would ever collect it and every crashed run
		// would leave another one.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		litter := stagedImageID + ".jpg.123456789"
		stageCache(t, cacheDir, litter)
		root := writeTree(t, "Casablanca.mp4")
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		entries := cacheEntries(t, cacheDir)
		if slices.Contains(entries, litter) {
			t.Errorf("the cache still holds %q; a partial JPEG at a temporary name is a file "+
				"nothing else will ever collect", litter)
		}
		if len(entries) != 1 {
			t.Fatalf("the cache holds %v, want the one frame this scan grabbed", entries)
		}
		for _, name := range entries {
			if !cachedImageName.MatchString(name) {
				t.Errorf("the cache holds %q, which is not an identifier and an extension", name)
			}
		}
	})

	t.Run("a file this package did not write is left alone", func(t *testing.T) {
		// Attributes checked: the presence of a file with no image name and of
		// one carrying an image name under the wrong extension, and the cache
		// directory's entries.
		t.Parallel()

		// The sweep's licence is over the cache it created, not over the
		// directory that holds it. The data directory is a volume a household
		// mounts and can put things in, and a pass that deleted whatever it did
		// not recognise would be the least important thing in the server
		// removing somebody's file.
		//
		// The wrong extension is the sharper of the two: it carries the prefix
		// and the width of a real identifier, so only the suffix test tells it
		// apart from an orphan.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		const notes = "notes.txt"
		wrongExtension := stagedImageID + ".jpeg"
		stageCache(t, cacheDir, notes, wrongExtension)
		root := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		want := []string{
			derivedImageID(t, db, roots[0].ID, "Casablanca.mp4") + ".jpg",
			notes,
			wrongExtension,
		}
		slices.Sort(want)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, want) {
			t.Errorf("the cache holds %v, want %v — a name this package does not mint is not "+
				"this package's to delete", got, want)
		}
	})

	t.Run("a series picture this run could not regenerate is not swept", func(t *testing.T) {
		// Attributes checked: the bytes read back at the identifier the episode
		// and series rows still carry, Episode.ImageID, Series.ImageID, and that
		// no file exists at the identifier the replaced file would derive.
		t.Parallel()

		// The series half of the movie scenario above, and the only one that
		// isolates the episode and series arms of the referenced union. Every
		// other series scenario now has its frame spared by the produced set as
		// well, because an untouched episode is a cache hit and a cache hit is
		// recorded — so an ImageRepo that had lost those two arms would still
		// pass them. Here the file is replaced and the extraction refused, so the
		// rows are the only thing keeping the frame.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})

		kept := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		if before := seriesNamed(t, db, roots[0].ID, "Dark"); before.ImageID == nil ||
			*before.ImageID != kept {
			t.Fatalf("Series{Dark}.ImageID = %s after the first scan, want %q",
				show(before.ImageID), kept)
		}

		// Both halves, for the reason the movie scenario gives: the refusal alone
		// would leave the cached frame findable and the identifier unmoved, and
		// the replacement alone would let the extraction succeed at the new name.
		ffmpeg.refuses(t, "01 - Geheimnisse.mp4")
		writeFile(t, filepath.Join(root, "Dark/Staffel 01/01 - Geheimnisse.mp4"),
			minimalMP4(t, "01 - Geheimnisse.mp4", defaultFiller*4))

		runScan(t, s, scanner.Request{})

		derived := derivedImageID(t, db, roots[0].ID, "Dark/Staffel 01/01 - Geheimnisse.mp4")
		if derived == kept {
			t.Fatalf("the replaced file still derives %q; the scenario needs the two to "+
				"differ for the sweep to have a choice to get wrong", kept)
		}

		after := seriesNamed(t, db, roots[0].ID, "Dark")
		checkImageID(t, "Series{Dark}", after.ImageID, kept)
		episodes := episodesOf(t, db, after.ID)
		if len(episodes) != 1 {
			t.Fatalf("Dark holds %d episodes, want 1", len(episodes))
		}
		checkImageID(t, "Episode{1}", episodes[0].ImageID, kept)

		if got := cachedFrame(t, cacheDir, kept); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the frame two rows still name is %d bytes, want the %d ffmpeg "+
				"printed — the sweep collected a picture the household can still see",
				len(got), len(cannedJPEG))
		}
		if cachedFrameExists(t, cacheDir, derived) {
			t.Errorf("a frame exists at %q, which the refused extraction never wrote",
				derived)
		}
	})

	t.Run("a frame for a file the scan could not place is not collected", func(t *testing.T) {
		// Attributes checked: the root's unmatched_file rows, the cache
		// directory's entries across three scans, and the number of ffmpeg
		// invocations the second and third scans added.
		t.Parallel()

		// A frame is extracted for every file on the mount, but only a file that
		// parses into a title gets a row to name it. So a file the scan indexes
		// and cannot place — here one lying directly in a series root, with no
		// season folder to belong to — has a real frame in the cache and appears
		// in no image_id column anywhere.
		//
		// Read from the rows alone, the sweep would collect that frame on the
		// same run that made it, and the next scan would extract it again, and
		// the one after that: one ffmpeg per unplaceable file per scan, for ever,
		// against the promise that a rescan of an untouched library regenerates
		// nothing. The household is already told about such a file through the
		// scan report; it must not also cost a decode every night.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"lost in the root.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})

		// The precondition: the stray file really was indexed and really was not
		// placed. Without both halves the scenario proves nothing.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 1 {
			t.Fatalf("the scan reported %d unmatched files, want 1 — the stray file is "+
				"what this scenario is about", len(unmatched))
		}
		stray := derivedImageID(t, db, roots[0].ID, "lost in the root.mp4")
		firstEntries := cacheEntries(t, cacheDir)
		if !slices.Contains(firstEntries, stray+".jpg") {
			t.Fatalf("the cache holds %v after the first scan, want the unplaceable "+
				"file's frame %q among them", firstEntries, stray+".jpg")
		}
		firstExtractions := ffmpeg.extractions(t)

		// Twice, because a sweep that collected the frame would leave the cache
		// looking identical after each scan — the identifier is derived, so the
		// re-extraction lands at the same name. What gives it away is ffmpeg
		// running again.
		runScan(t, s, scanner.Request{})
		runScan(t, s, scanner.Request{})

		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescans grabbed frames from %v, want none — the stray file's "+
				"frame was collected and made again, which is the cost this spares", gained)
		}
		if after := cacheEntries(t, cacheDir); !slices.Equal(after, firstEntries) {
			t.Errorf("the cache holds %v after two rescans, want the %v it held before",
				after, firstEntries)
		}
	})

	t.Run("a frame for an unplaceable file under a skipped subtree survives every scan", func(t *testing.T) {
		// Attributes checked: the root's unmatched_file rows and the presence of
		// the unplaceable file's cached frame after the first scan; Status.State
		// and that same frame's presence after each of two scans with the file's
		// own directory unreadable; and the file's media_file row.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// The scenario above's stray file, moved one folder down and then shut
		// behind a mode nothing can open. That takes away both of the things that
		// keep a frame: no row ever names a file the scan could not place, and a
		// file under a skipped subtree is not walked, not probed and so never
		// reaches thumbnailAll, which is what puts an untouched file's frame in
		// produced on an ordinary rescan.
		//
		// removeVanished already declines to delete such a file's row on the
		// strength of the skip alone. Until #252 nothing extended that refusal to
		// its frame, so the first scan with the folder shut swept it — on a run
		// that completed, reconciled every root, and concluded nothing whatever
		// about the file. Handing the folder back then cost a serial ffmpeg for a
		// file nothing about which had changed, on demand, to anyone who can take
		// a directory's read bit away and give it back.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t,
			"Dark/Staffel 01/01 - Geheimnisse.mp4",
			"Extras/lost.mp4",
		)
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})

		// The precondition, in the shape scenario 27 states it: Extras is a
		// series folder with no season folder under it, so the file inside is
		// indexed, reported, and placed nowhere.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 1 {
			t.Fatalf("the scan reported %d unmatched files (%v), want 1 — the file inside "+
				"Extras is what this scenario is about", len(unmatched),
				unmatchedPairs(unmatched))
		}
		stray := derivedImageID(t, db, roots[0].ID, "Extras/lost.mp4")
		if !cachedFrameExists(t, cacheDir, stray) {
			t.Fatalf("the cache holds %v after the first scan, want the unplaceable file's "+
				"frame %q among them — there is nothing to protect otherwise",
				cacheEntries(t, cacheDir), stray+".jpg")
		}

		// The file's own directory, not a sibling: the bug only shows when the
		// skip is the sole reason the unplaceable file's row is still standing.
		locked := filepath.Join(root, "Extras")
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatalf("making %q unreadable: %v", filepath.Base(locked), err)
		}
		// Restored so that t.TempDir()'s own cleanup can descend into it; without
		// this the scenario fails at teardown rather than on any assertion in it.
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

		// Twice, because the frame has to survive the skip for as long as the
		// skip lasts, not merely outlive the scan that caused it. The first shut
		// scan is where the sweep used to take the frame; the second is the one
		// that would have found nothing to take.
		for scan := 2; scan <= 3; scan++ {
			status := runScan(t, s, scanner.Request{})
			if status.State != scanner.StateCompleted {
				t.Fatalf("scan %d: Status.State = %q (%s), want %q — an unreadable interior "+
					"directory is one subtree's problem, and a run that did not complete "+
					"would not have reached the sweep this scenario is about", scan,
					status.State, status.Error, scanner.StateCompleted)
			}
			if !cachedFrameExists(t, cacheDir, stray) {
				t.Fatalf("scan %d collected %q, the frame of an indexed file it could not "+
					"place and did not look at — the row survived the skip and its picture "+
					"did not, so the next readable scan pays a full ffmpeg for a file "+
					"nothing about which changed", scan, stray)
			}
		}

		// The precondition the claim above rests on rather than the claim itself:
		// a frame kept beside a row the skip had failed to protect would be
		// protecting nothing. mediaFileAt fails the test when the index no longer
		// holds the path, which is the whole of the check.
		if row := mediaFileAt(t, db, roots[0].ID, "Extras/lost.mp4"); row.RelativePath != "Extras/lost.mp4" {
			t.Errorf("the surviving row is for %q, want %q", row.RelativePath, "Extras/lost.mp4")
		}
	})

	t.Run("every frame past a truncated walk's cut survives the scan", func(t *testing.T) {
		// Attributes checked: Status.State, Report.Truncated, the survivor's
		// media_file row, and the presence of its cached frame after the scan.
		t.Parallel()
		// One cap-sized fixture at a time (#620); see serializeHeavyFixture.
		scanner.SerializeHeavyFixture(t)

		// protectSurvivors's own doc calls this "the case that needs it most":
		// removeVanished does not run at all on a truncated walk (reconcile.go's
		// switch on walked.truncated), so nothing below the cut is ever
		// accounted for by that pass, unlike the skipped-subtree scenario
		// above where removeVanished still runs for the rest of the root.
		// Without protectSurvivors, a frame this server already cached for a
		// row past the cut reads as an orphan to the very next sweep and is
		// re-extracted at a full ffmpeg cost the next time this root scans
		// cleanly — on demand, to anyone who can grow a share past what one
		// walk will hold in memory.
		//
		// The bound is written out as a literal for the same reason
		// status_test.go's own truncation scenario states it:
		// scanner.maxWalkedFiles is unexported, and restating it here is what
		// makes the two have to agree.
		const walkCap = 200_000
		const junk = walkCap + 130

		// ".txt", deliberately not an indexed extension — the same fixture
		// shape status_test.go's own truncation scenario uses, and for the
		// same reason: the walk visits these in an order this test does not
		// control (walkRoot's own doc), so nothing here may depend on which
		// files land on which side of the cut. What every order agrees on is
		// that the whole budget is spent before the walk ever finishes, which
		// is all this scenario needs — the survivor below is seeded directly
		// rather than walked, precisely so its own fate does not depend on
		// that order either.
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "Filme"), 0o755); err != nil {
			t.Fatalf("creating the fixture directory: %v", err)
		}
		for i := range junk {
			name := filepath.Join(root, "Filme", fmt.Sprintf("%06d.txt", i))
			if err := os.WriteFile(name, nil, 0o644); err != nil {
				t.Fatalf("writing fixture file %d of %d: %v", i, junk, err)
			}
		}

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// The survivor: a row an earlier, uncapped scan indexed and
		// thumbnailed, seeded directly into the index and the cache rather
		// than walked — the same move status_test.go's own truncation
		// scenario makes, and for the same reason: nothing on this fixture's
		// real disk needs to correspond to it, so the walk's own unspecified
		// visiting order can never put it on the wrong side of the cut by
		// accident. What matters is only that a prior scan indexed and
		// thumbnailed it, and that this run's walk never gets far enough to
		// confirm it again.
		const survivorPath = "Filme/Vergessen (1978).mp4"
		probedAt := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
		if _, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
			LibraryID:       roots[0].ID,
			RelativePath:    survivorPath,
			SizeBytes:       1024,
			ModTime:         probedAt,
			Container:       new("mp4"),
			VideoCodec:      new("h264"),
			AudioCodec:      new("aac"),
			DurationSeconds: new(defaultDuration),
			Playable:        true,
			ProbedAt:        &probedAt,
		}); err != nil {
			t.Fatalf("seeding the row an earlier, uncapped scan would have written: %v", err)
		}
		survivor := derivedImageID(t, db, roots[0].ID, survivorPath)
		stageCache(t, cacheDir, survivor+".jpg")

		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)
		status := runScan(t, s, scanner.Request{})

		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a root too large to hold in memory at "+
				"once is a root to bound, never a reason for the run to fail", status.State,
				status.Error, scanner.StateCompleted)
		}
		// The precondition every assertion below rests on: without a real
		// truncation, removeVanished still ran and this scenario would be
		// proving nothing about the branch it targets.
		if status.Report == nil || !status.Report.Truncated {
			t.Fatalf("Report.Truncated = %v, want true — this scenario turns entirely on "+
				"scanRoot having skipped the removal pass for a truncated walk", status.Report)
		}

		if row := mediaFileAt(t, db, roots[0].ID, survivorPath); row.RelativePath != survivorPath {
			t.Errorf("the surviving row is for %q, want %q — a truncated walk must not delete "+
				"what it never got far enough to see", row.RelativePath, survivorPath)
		}
		if !cachedFrameExists(t, cacheDir, survivor) {
			t.Errorf("the cache lost %q, the frame of a row a truncated walk never got far "+
				"enough to confirm — removeVanished never ran to account for it either, so "+
				"nothing but protectSurvivors stood between it and the sweep", survivor)
		}
	})

	t.Run("a cache directory that cannot be written costs the scan nothing", func(t *testing.T) {
		// Attributes checked: Status.State, Status.Error, and that the orphan is
		// still where it was.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can unlink from a directory with no write bit")
		}

		// A sweep that could not run leaves nothing standing: every title still
		// has its picture, every row still points at a real file, and the index
		// this run just wrote is entirely correct. What it costs is bytes on a
		// store this tree calls disposable, which must never cost the household
		// the scan — the same judgement thumbnailAll makes about a frame it could
		// not grab, applied to one it could not delete.
		//
		// A full disk and a volume remounted read-only are what this stands in
		// for, and both are things a Pi does.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := filepath.Join(t.TempDir(), "thumbnails")
		stageCache(t, cacheDir, stagedImageID+".jpg")
		if err := os.Chmod(cacheDir, 0o500); err != nil {
			t.Fatalf("making the thumbnail cache unwritable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so that the temporary directory can be removed at the end;
			// a cleanup that failed here would bury the scenario's own result.
			if err := os.Chmod(cacheDir, 0o700); err != nil {
				t.Errorf("restoring the cache directory's mode: %v", err)
			}
		})
		root := writeTree(t, "Casablanca.mp4")
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Errorf("Status.State = %q, want %q — a cache that cannot be swept is disk this run "+
				"does not reclaim and nothing else at all", status.State, scanner.StateCompleted)
		}
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty: the contract serves this string to clients, "+
				"and a household reading it would go looking for a library problem that is not "+
				"there", status.Error)
		}
		// Still exactly where it was, which is what "the failure costs nothing"
		// means from the disk's side.
		if !cachedFrameExists(t, cacheDir, stagedImageID) {
			t.Errorf("the orphan at %q went after all; the scenario is not staging what it "+
				"claims to", stagedImageID)
		}
	})

	t.Run("a file declaring a frame this server will not decode is skipped before ffmpeg is forked", func(t *testing.T) {
		// Attributes checked: MediaFile.Width, MediaFile.Height,
		// MediaFile.Container and MediaFile.DurationSeconds for both files; the
		// base names ffmpeg was run for, across the first scan and a rescan; the
		// cache directory's entries; both films' Movie.ImageID; the root's
		// unmatched_file rows; Status.State; and the log's aggregated warning,
		// on both the first scan and the rescan (#209).
		t.Parallel()

		// THE DONE-WHEN of issue #195. A geometry is read out of a header without
		// decoding anything, so a file of a hundred bytes can declare an 8K frame
		// and have ffmpeg allocate the better part of half a gigabyte for it — on a
		// Pi 4 with one gigabyte that may be range-serving a film at the time. The
		// guard is asked before the fork, so the ordinary case does not pay for it
		// and the dangerous one does not happen at all.
		//
		// The neighbour is half the scenario rather than a control. A skip that
		// applied to the whole library would satisfy every assertion about the
		// oversized file and would quietly take every picture in the household
		// away, so what has to be shown is that exactly one file was skipped.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocumentFor(t, "Riesenbild.mp4",
			probeJSON(mp4Format(defaultDuration), oversizedH264Stream, aacStream))
		root := writeTree(t, "Riesenbild.mp4", "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q — a frame this server will not build is a "+
				"file it still indexes and still serves", status.State, status.Error, scanner.StateCompleted)
		}

		// The preconditions, and they are the whole reason this scenario is about
		// the geometry rather than about one of the two guards beside it: an
		// ordinary runtime rules out runtimeOf's skip, an mp4 container rules out
		// the format whitelist's, and a frame size that really is large is what is
		// left. Without all three the assertions below would pass on a scanner that
		// had never heard of a pixel count.
		oversized := mediaFileAt(t, db, roots[0].ID, "Riesenbild.mp4")
		neighbour := mediaFileAt(t, db, roots[0].ID, "Casablanca.mp4")
		for _, file := range []struct {
			name string
			row  library.MediaFile
		}{
			{name: "Riesenbild.mp4", row: oversized},
			{name: "Casablanca.mp4", row: neighbour},
		} {
			if file.row.Container == nil || *file.row.Container != "mp4" {
				t.Fatalf("MediaFile{%s}.Container = %s, want \"mp4\"; the skip below would be the "+
					"format whitelist's rather than the geometry's", file.name, show(file.row.Container))
			}
			if !equal(file.row.DurationSeconds, new(defaultDuration)) {
				t.Fatalf("MediaFile{%s}.DurationSeconds = %s, want %v; with no runtime the skip "+
					"would be runtimeOf's", file.name, show(file.row.DurationSeconds), defaultDuration)
			}
		}
		if !equal(oversized.Width, new(7680)) || !equal(oversized.Height, new(4320)) {
			t.Fatalf("MediaFile{Riesenbild}.Width and Height are %s and %s, want 7680 and 4320 — "+
				"the file has to declare a frame past the budget for anything below to mean "+
				"something", show(oversized.Width), show(oversized.Height))
		}
		if !equal(neighbour.Width, new(320)) || !equal(neighbour.Height, new(240)) {
			t.Fatalf("MediaFile{Casablanca}.Width and Height are %s and %s, want 320 and 240 — "+
				"a neighbour that also declared an enormous frame would make the two files agree "+
				"and the scenario prove nothing", show(neighbour.Width), show(neighbour.Height))
		}

		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Casablanca.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want only Casablanca.mp4 — the other file's header "+
				"asks for buffers this machine does not have, and the point of asking first is "+
				"that no process is started to find that out", got)
		}

		casablanca := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, []string{casablanca + ".jpg"}) {
			t.Errorf("the cache holds %v, want just %q — one frame for the file that was "+
				"extracted and nothing for the one that was skipped", got, casablanca+".jpg")
		}
		if got := movieNamed(t, db, roots[0].ID, "Riesenbild").ImageID; got != nil {
			t.Errorf("Movie{Riesenbild}.ImageID = %s, want nil — no frame was grabbed, so a row "+
				"claiming one would point at a file that is not there", show(got))
		}
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID,
			casablanca)
		// Not an unmatched file: it was placed, it has a title and the household
		// can watch it. What it has is no picture, which is not something anybody
		// can act on — the same judgement the container skip beside it makes.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — the film is indexed "+
				"and playable, it just has no tile picture", unmatched)
		}

		// THE DONE-WHEN of #209: the skip above is aggregated into one line for
		// the root rather than left invisible, and it names a count rather than
		// a path — Riesenbild.mp4 never appears in the log at all, which is what
		// makes this the aggregate line and not a per-file one wearing a
		// different message.
		checkOversizedGeometryWarning(t, recorder, "Filme", 1)
		for _, w := range recorder.warnings(t) {
			if strings.Contains(w.Raw, "Riesenbild") {
				t.Errorf("a warning named the skipped file: %s — the whole point of #209 is that "+
					"no log entry, aggregated or not, carries a per-file path or name", w.Raw)
			}
		}

		// The second act, and the reason the guard sits before the fork rather than
		// being left to the -max_pixels in the argv: a refusal caches nothing, so a
		// design that discovered this by failing would discover it again on every
		// scan for the life of the library.
		firstExtractions := ffmpeg.extractions(t)
		runScan(t, s, scanner.Request{})
		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan grabbed frames from %v, want none — a file that can never yield "+
				"a frame must cost one comparison per scan rather than one process", gained)
		}

		// The rescan re-evaluates the same header every time — nothing about the
		// skip is cached — so it earns its own aggregated line rather than the
		// first scan's being left to stand for both.
		bothScansWarnings := oversizedGeometryWarnings(t, recorder)
		if len(bothScansWarnings) != 2 {
			t.Fatalf("the log recorded %d aggregated warnings across both scans, want 2 — one per "+
				"scan, on the same terms every other per-root scan summary is logged once per run "+
				"rather than accumulated across runs", len(bothScansWarnings))
		}
		if got := bothScansWarnings[1].Count; got != 1 {
			t.Errorf("the rescan's aggregated warning counted %d file, want 1 — the file is still "+
				"there and still declares the same oversized frame on the second look", got)
		}
	})

	t.Run("a file that declares no geometry is extracted anyway", func(t *testing.T) {
		// Attributes checked: MediaFile.Width and MediaFile.Height, the base names
		// ffmpeg was run for, Movie.ImageID, and the bytes cached under it.
		t.Parallel()

		// The inverted convention, pinned because it is the decision most likely to
		// be tidied into agreement with the container guard beside it — which reads
		// an unknown value the other way round and is right to. A container that
		// named itself nothing has failed the question it was asked; a header that
		// reported no frame size has said nothing about how large one is, and
		// refusing on that silence would withdraw pictures from files that work
		// today. The -max_pixels in the argv is what covers the case instead.
		//
		// One file, so the fake's single document is enough to say what this
		// library is: every file in it declares no geometry.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocument(t, probeJSON(mp4Format(defaultDuration), dimensionlessH264Stream, aacStream))
		root := writeTree(t, "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		file := mediaFileAt(t, db, roots[0].ID, "Metropolis.mp4")
		if file.Width != nil || file.Height != nil {
			t.Fatalf("MediaFile{Metropolis}.Width and Height are %s and %s, want both nil — this "+
				"scenario is about the file that declares neither", show(file.Width), show(file.Height))
		}

		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Metropolis.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want Metropolis.mp4 — a header that reported no frame "+
				"size said nothing about how large one is, and treating that silence as a refusal "+
				"takes the picture off every title whose container is quiet about its geometry", got)
		}
		imageID := derivedImageID(t, db, roots[0].ID, "Metropolis.mp4")
		checkImageID(t, "Movie{Metropolis}", movieNamed(t, db, roots[0].ID, "Metropolis").ImageID,
			imageID)
		if got := cachedFrame(t, cacheDir, imageID); !slices.Equal(got, cannedJPEG) {
			t.Errorf("the frame cached at %q is %d bytes, want the %d ffmpeg printed",
				imageID, len(got), len(cannedJPEG))
		}
	})

	t.Run("a file with no video stream is never handed to ffmpeg at all", func(t *testing.T) {
		// Attributes checked: MediaFile.VideoStreamIndex, MediaFile.VideoCodec,
		// MediaFile.Container and MediaFile.DurationSeconds for each of the two
		// files with no picture; the base names ffmpeg was run for, across a first
		// scan and a rescan; the cache directory's entries; every film's
		// Movie.ImageID; the root's unmatched_file rows; and Status.State.
		t.Parallel()

		// The gate #207 added, and the one it is easiest to forget is a gate at
		// all. Before it, thumbnailAll had nothing to say about a file with no
		// video stream: the argv carried -map 0:V:0, which is a rule ffmpeg
		// applies for itself, so an audio-only file was forked for, refused, and
		// logged — once per file per scan, for ever, since a refusal caches
		// nothing. Now the row itself says there is no stream to name, and the
		// pass stops before the fork.
		//
		// Two files rather than one, because "no video stream" is reached from
		// two directions and only one of them is obvious. Hörbuch.mp4 carries a
		// sound track and nothing else; Bildplatte.mp4 carries a sound track and
		// a picture track that is cover art, which internal/media reads as no
		// video stream at all. The second is the one that used to be decoded
		// from — ffmpeg's own rule excludes an attached picture too, but the
		// probe's rule excludes more than ffmpeg's does, and every file in the
		// gap was extracted from a track the index never described.
		//
		// The neighbour is half the scenario rather than a control, for the
		// reason scenario 29 gives: a skip that applied to the whole library
		// would satisfy every assertion about the two silent files and take
		// every picture in the household away.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocumentFor(t, "Hörbuch.mp4",
			probeJSON(mp4Format(defaultDuration), soleAACStream))
		probe.printsDocumentFor(t, "Bildplatte.mp4",
			probeJSON(mp4Format(defaultDuration), soleAACStream, coverArtStream))
		root := writeTree(t, "Hörbuch.mp4", "Bildplatte.mp4", "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q — a file with no picture is still indexed "+
				"and still reported, with a reason", status.State, status.Error, scanner.StateCompleted)
		}

		// The preconditions, and they are what make this scenario about the
		// video-stream gate rather than one of the three beside it: an ordinary
		// runtime rules out runtimeOf's skip, an mp4 container rules out the
		// format whitelist's, and no geometry at all means DecodableGeometry
		// admits both files — it reads a missing size the permissive way. What is
		// left is the nil stream index.
		for _, file := range []struct {
			name string
			row  library.MediaFile
		}{
			{name: "Hörbuch.mp4", row: mediaFileAt(t, db, roots[0].ID, "Hörbuch.mp4")},
			{name: "Bildplatte.mp4", row: mediaFileAt(t, db, roots[0].ID, "Bildplatte.mp4")},
		} {
			if file.row.Container == nil || *file.row.Container != "mp4" {
				t.Fatalf("MediaFile{%s}.Container = %s, want \"mp4\"; the skip below would be the "+
					"format whitelist's rather than the stream gate's", file.name, show(file.row.Container))
			}
			if !equal(file.row.DurationSeconds, new(defaultDuration)) {
				t.Fatalf("MediaFile{%s}.DurationSeconds = %s, want %v; with no runtime the skip "+
					"would be runtimeOf's", file.name, show(file.row.DurationSeconds), defaultDuration)
			}
			if file.row.Width != nil || file.row.Height != nil {
				t.Fatalf("MediaFile{%s}.Width and Height are %s and %s, want both nil; a geometry "+
					"here would let DecodableGeometry be what refused the file",
					file.name, show(file.row.Width), show(file.row.Height))
			}
			// The row the gate actually reads, and the claim of the scenario.
			// Nil here and nil VideoCodec beside it are the probe saying the file
			// carries no picture it would vouch for — the cover-art row included,
			// which is the whole reason the second file is in this table.
			if file.row.VideoStreamIndex != nil {
				t.Fatalf("MediaFile{%s}.VideoStreamIndex = %s, want nil — the file carries no video "+
					"stream the probe selected, so there is no stream for an extraction's -map to "+
					"name and nothing for the decode budget to have been evaluated against",
					file.name, show(file.row.VideoStreamIndex))
			}
			if file.row.VideoCodec != nil {
				t.Fatalf("MediaFile{%s}.VideoCodec = %s, want nil — a codec here means the probe "+
					"did select a picture track and the fixture is not the file this scenario "+
					"claims", file.name, show(file.row.VideoCodec))
			}
		}

		// The claim. Not "ffmpeg refused them" and not "their frames were not
		// cached" — ffmpeg was never started for them at all, which is the
		// difference between a comparison and a process per file per scan.
		//
		// One run for Bildplatte.mp4 is no frame extraction and is expected
		// since #111: its cover art is what the film's portrait is composed
		// from, by the stream the probe recorded for it, which is the cover's
		// and not a feature's. It is told from an extraction by the fake, and
		// accounted for here so that the claim stays what it was: no frame is
		// grabbed from a file without a video stream.
		cover := requireCoverStream(t, db, roots[0].ID, "Bildplatte.mp4")
		checkEmbeddedRuns(t, "the first scan", ffmpeg.embeddedRuns(t),
			embeddedRun{mapped: cover, name: "Bildplatte.mp4"})
		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Bildplatte.mp4", "Casablanca.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want Casablanca.mp4 for its frame and Bildplatte.mp4 once "+
				"for its cover's portrait — neither of the other two files carries a video stream the "+
				"probe selected, so there is nothing to decode and no -map that could name one (#207)", got)
		}

		casablanca := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		portrait := embeddedPortraitID(t, db, roots[0].ID, "Bildplatte.mp4")
		wantCache := []string{casablanca + ".jpg", portrait + ".jpg"}
		slices.Sort(wantCache)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, wantCache) {
			t.Errorf("the cache holds %v, want %v — one frame for the file that has a picture, the "+
				"portrait of the cover Bildplatte.mp4 carries, and no frame for the two that have "+
				"no video stream", got, wantCache)
		}
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID,
			casablanca)
		for _, title := range []string{"Hörbuch", "Bildplatte"} {
			if got := movieNamed(t, db, roots[0].ID, title).ImageID; got != nil {
				t.Errorf("Movie{%s}.ImageID = %s, want nil — nothing was extracted, so a row "+
					"claiming a frame would point at a file that is not there", title, show(got))
			}
		}
		// Indexed and placed. What these two have is no picture and — for the
		// household — no video either, which is a reason the contract already
		// serves through playability rather than something to report as
		// unplaceable.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — both files were placed, "+
				"and having no picture track is not a placement failure", unmatched)
		}

		// The second act, and the reason this gate is worth having at all rather
		// than leaving the refusal to ffmpeg: a refusal caches nothing, so a
		// design that discovered "no video stream" by forking would discover it
		// again on every scan for the life of the library.
		firstExtractions := ffmpeg.extractions(t)
		runScan(t, s, scanner.Request{})
		if gained := extractionsAfter(t, ffmpeg, firstExtractions); len(gained) != 0 {
			t.Errorf("the rescan grabbed frames from %v, want none — a file that can never yield a "+
				"frame must cost one comparison per scan rather than one process", gained)
		}
	})

	t.Run("the geometry the gate reads is the track the probe chose, not the one ffmpeg would decode", func(t *testing.T) {
		// Attributes checked: MediaFile.Width and MediaFile.Height for the file
		// carrying two picture tracks, the base names ffmpeg was run for, the cache
		// directory's entries, and both films' Movie.ImageID.
		t.Parallel()

		// The scanner's half of issue #207. Two layers decide which track this
		// server looks at, and this is the one that reads a row: internal/media
		// picks the track a player would use — the first of the wanted kind the
		// muxer marked default — and the gate below is answered from the geometry
		// that selection stored. For nearly every file in a household there is
		// only one candidate and the choice cannot be observed at all.
		//
		// This is a file where it can. The feature at index 0 is an ordinary
		// 320x240 track with the flag cleared, and a second track at index 2 is
		// marked default and declares 7680x4320. The probe therefore reports the
		// second one's geometry, and the gate refuses the file on it.
		//
		// What that refusal means has changed with the fix, and the assertions
		// here have not. Before it, the argv carried -map 0:V:0 — the first video
		// track that is not an attached picture, which for this file is the small
		// one — so the gate refused on a stream ffmpeg would never have decoded,
		// and a file shaped the other way round was admitted on a small default
		// track and then decoded from an enormous first one. Now the extraction
		// maps media_file.video_stream_index, so the stream the gate reads and the
		// stream ffmpeg decodes are the same by construction; the refusal below is
		// the same refusal, made about the same track, and now made about the only
		// track that could have been decoded.
		//
		// The direction is still the mild one: it costs a picture, which is how
		// you want to be wrong. What no fake can show is which track ffmpeg really
		// decodes, because this one is a shell script that decodes nothing — that
		// needs a real decoder, and internal/media's integration_test.go
		// (TestIntegrationExtractTargetsSelectedStream) is where it is asked.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocumentFor(t, "Doppelspur.mp4", probeJSON(mp4Format(defaultDuration),
			undefaultedH264Stream, aacStream, defaultOversizedH264Stream))
		root := writeTree(t, "Doppelspur.mp4", "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		// The precondition and the claim at once: the row carries the default
		// track's frame size rather than the first track's, which is what the gate
		// below is answered from. A build whose stream selection stopped preferring
		// the default track would fail here rather than further down, and that is
		// the right place for it to fail.
		file := mediaFileAt(t, db, roots[0].ID, "Doppelspur.mp4")
		if !equal(file.Width, new(7680)) || !equal(file.Height, new(4320)) {
			t.Fatalf("MediaFile{Doppelspur}.Width and Height are %s and %s, want 7680 and 4320 — "+
				"the file's two picture tracks are 320x240 first and 7680x4320 marked default, and "+
				"this row is which of them internal/media reported",
				show(file.Width), show(file.Height))
		}

		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Casablanca.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want only Casablanca.mp4 — the gate reads the "+
				"geometry the probe stored, so a file whose default track is oversized is skipped "+
				"whichever track ffmpeg would have decoded (#207)", got)
		}
		if got := movieNamed(t, db, roots[0].ID, "Doppelspur").ImageID; got != nil {
			t.Errorf("Movie{Doppelspur}.ImageID = %s, want nil — nothing was extracted, so a row "+
				"claiming a frame would point at a file that is not there", show(got))
		}
		casablanca := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID,
			casablanca)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, []string{casablanca + ".jpg"}) {
			t.Errorf("the cache holds %v, want just %q — the neighbour's frame and nothing for the "+
				"file that was skipped", got, casablanca+".jpg")
		}
	})

	t.Run("a file whose extraction failed is asked again on the next scan", func(t *testing.T) {
		// Attributes checked: the base names ffmpeg was run for on each of the two
		// scans, Movie.ImageID before and after, and the cache directory's entries.
		t.Parallel()

		// What makes a repaired extraction heal a household by itself, and the
		// reason a change to one of the decode bounds does not bump
		// ThumbnailRecipe. A failed extraction caches nothing and records nothing,
		// so the file has no identifier standing against it and the next scan
		// simply asks again. Raising maxDecodeAlloc from sixty-four mebibytes to
		// ninety-six is the live example: the files it cost a picture get one back
		// on the next scan, with no invalidation, no recipe change and nothing for
		// an operator to do.
		//
		// The inverse is what this really guards. Caching a marker for a failure —
		// an empty file, a row, anything meaning "asked already" — is the obvious
		// way to stop paying a process per scan for a file that will never yield a
		// frame, and issue #194 argues exactly that case. It is settled by asking
		// before the fork instead, and for this reason: a marker would make every
		// future fix stop reaching the libraries that need it, silently. This is
		// the assertion that would fail if one were ever added.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		ffmpeg.refuses(t, "Casablanca.mp4")
		root := writeTree(t, "Casablanca.mp4", "Metropolis.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s := thumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Fatalf("Movie{Casablanca}.ImageID = %s after the first scan, want nil — the fake "+
				"refused the file, and without that the second scan proves nothing", show(got))
		}
		firstExtractions := ffmpeg.extractions(t)

		// The fix, whatever it was. From this scan's side a raised bound, a
		// corrected argv and a codec the image gained all look the same: the file
		// did not change, and ffmpeg now answers for it.
		ffmpeg.stopsRefusing(t, "Casablanca.mp4")
		runScan(t, s, scanner.Request{})

		var names []string
		for _, path := range extractionsAfter(t, ffmpeg, firstExtractions) {
			names = append(names, filepath.Base(path))
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"Casablanca.mp4"}) {
			t.Fatalf("the second scan grabbed frames from %v, want just Casablanca.mp4 — the file "+
				"that failed has to be tried again, and the neighbour that succeeded must not be: "+
				"one is what makes a fix reach a household, the other is what makes a rescan free",
				names)
		}
		casablanca := derivedImageID(t, db, roots[0].ID, "Casablanca.mp4")
		checkImageID(t, "Movie{Casablanca}", movieNamed(t, db, roots[0].ID, "Casablanca").ImageID,
			casablanca)
		if got := cacheEntries(t, cacheDir); !slices.Contains(got, casablanca+".jpg") {
			t.Errorf("the cache holds %v, want the retried file's frame %q among them",
				got, casablanca+".jpg")
		}
	})

	t.Run("a root that walked to nothing keeps the frame of a file no row names", func(t *testing.T) {
		// Attributes checked: Status.State, that Status.Error carries the
		// empty-root refusal's own sentence, the cache directory's entries, that
		// the healthy root's superseded frame is gone, and that the unplaceable
		// file's frame — asserted absent from Images().ReferencedIDs while the
		// root was still healthy — is still there.
		t.Parallel()

		// The half of #201 that scenario 21 does not reach. That one fails a root
		// holding only files the parser places, so every frame under it is named
		// by a row and the referenced set alone keeps it safe. The frames that
		// set says nothing about are the ones belonging to files a root has
		// indexed and could not place — probed, given a media_file row, extracted
		// from, and never given a movie or episode row to name the result.
		//
		// An ordinary successful scan spares those through produced, which
		// thumbnailAll fills. A root that fails at the empty-root guard never
		// gets that far: it stops four passes earlier, contributes nothing, and
		// before protectIndexed took the same rows and derived the same
		// identifiers off them, the sweep collected every one of its unplaceable
		// files' frames the moment it failed. The cost is not the disk — it is
		// the ffmpeg per file the next clean scan of that root has to pay, which
		// anyone who can write to the share can ask for on demand by moving the
		// directory aside and putting it back.
		staged := stageUntouchedProtection(t)

		// What a Home Assistant network-storage mount looks like when the NAS is
		// down: the directory is there and readable, and holds nothing. Without
		// allowEmptyRoot the scan refuses to reconcile it — before removeVanished,
		// so not a row moves and not a frame is stranded.
		removeUnder(t, staged.seriesRoot, "lost in the root.mp4")
		removeDirUnder(t, staged.seriesRoot, "Dark")

		status := runScan(t, staged.scanner, scanner.Request{})

		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q — the run's own verdict is unchanged by "+
				"the fix, and the scenario needs a failed one",
				status.State, status.Error, scanner.StateFailed)
		}
		// Which failure it was, and not merely that there was one: the walk
		// succeeded here, so a run that failed for any other reason would be
		// exercising a different arm of scanRoot than this scenario claims.
		if !strings.Contains(status.Error, "allowEmptyRoot") {
			t.Fatalf("Status.Error = %q, want the empty-root refusal — this scenario is about "+
				"the guard that fires after a walk that ran fine, and any other failure "+
				"reaches protectIndexed by a different path", status.Error)
		}

		checkUntouchedProtection(t, staged)
	})

	t.Run("a root that would not be read keeps the frame of a file no row names", func(t *testing.T) {
		// Attributes checked: Status.State, that Status.Error names the root as
		// unreachable, the cache directory's entries, that the healthy root's
		// superseded frame is gone, and that the unplaceable file's frame is
		// still there.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can read a directory with no read bit")
		}

		// The same claim as the scenario above, at the one wrap site that cannot
		// take its index from the pass before it. The empty-root guard and the
		// probe failure both run after loadRoot has already succeeded, so each
		// has the rows in hand; a walk that would not start has nothing, and
		// scanRoot has to go and read the index itself before it can derive what
		// to protect. That fallback is a second database call on a path that
		// exists precisely because the mount is unwell, so it is worth an
		// assertion of its own rather than being taken on the strength of the
		// scenario above.
		staged := stageUntouchedProtection(t)

		if err := os.Chmod(staged.seriesRoot, 0o000); err != nil {
			t.Fatalf("making the series root unreadable: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be cleaned up whatever the
			// scenario did inside it.
			_ = os.Chmod(staged.seriesRoot, 0o700)
		})

		status := runScan(t, staged.scanner, scanner.Request{})

		if status.State != scanner.StateFailed {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateFailed)
		}
		if !strings.Contains(status.Error, "unreachable") {
			t.Fatalf("Status.Error = %q, want the unreadable-root sentence — a run that failed "+
				"anywhere else would be reaching protectIndexed with an index a later pass had "+
				"already loaded, which is the case the scenario above covers", status.Error)
		}

		checkUntouchedProtection(t, staged)
	})

	t.Run("two files of identical frame size are separated by what a pixel costs", func(t *testing.T) {
		// Attributes checked: MediaFile.Width, MediaFile.Height, MediaFile.PixFmt
		// and MediaFile.BitsPerRawSample for both files; the base names ffmpeg was
		// run for; the cache directory's entries; both films' Movie.ImageID; the
		// root's unmatched_file rows; and Status.State.
		t.Parallel()

		// THE DONE-WHEN of issue #205, and the one claim that cannot be made in
		// internal/media alone: the pixel format has to survive the whole pipeline
		// — ffprobe's document, the Info, the media_file row, and back out again
		// on the scan that reads it — for the gate to have anything to decide on.
		// TestDecodableGeometry owns the arithmetic; this owns the wiring.
		//
		// Both files declare 4096x2160. That is the point: a pixel count cannot
		// tell them apart, so a build that had lost the format anywhere along that
		// path would extract from both and pass every assertion about geometry
		// while admitting the 304 MB decode the issue was opened on. The neighbour
		// is half the scenario rather than a control, for the reason scenario 29
		// gives: a skip that applied to both would satisfy everything said about
		// the deep file and quietly take every 4K picture in the household away.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		probe.printsDocumentFor(t, "Tiefenbild.mp4",
			probeJSON(mp4Format(defaultDuration), deepDCIH264Stream, aacStream))
		probe.printsDocumentFor(t, "Flachbild.mp4",
			probeJSON(mp4Format(defaultDuration), dciH264Stream, aacStream))
		root := writeTree(t, "Tiefenbild.mp4", "Flachbild.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("the scan ended %q (%s), want %q — a frame this server will not build is a "+
				"file it still indexes and still serves", status.State, status.Error, scanner.StateCompleted)
		}

		// The preconditions, and they are what make the two rows comparable at
		// all. Equal geometry rules out the pixel count as the thing that
		// separated them, and the two formats are what is left.
		deep := mediaFileAt(t, db, roots[0].ID, "Tiefenbild.mp4")
		shallow := mediaFileAt(t, db, roots[0].ID, "Flachbild.mp4")
		for _, file := range []struct {
			name string
			row  library.MediaFile
		}{
			{name: "Tiefenbild.mp4", row: deep},
			{name: "Flachbild.mp4", row: shallow},
		} {
			if !equal(file.row.Width, new(4096)) || !equal(file.row.Height, new(2160)) {
				t.Fatalf("MediaFile{%s}.Width and Height are %s and %s, want 4096 and 2160 — both "+
					"files have to declare the same frame for the skip below to be about anything "+
					"other than their size", file.name, show(file.row.Width), show(file.row.Height))
			}
		}
		if !equal(deep.PixFmt, new("yuv444p10le")) || !equal(deep.BitsPerRawSample, new(int64(10))) {
			t.Fatalf("MediaFile{Tiefenbild}.PixFmt and BitsPerRawSample are %s and %s, want "+
				"yuv444p10le and 10 — the format is what ffprobe reported and the row is where the "+
				"thumbnail pass reads it from, so a nil here is the pipeline losing it rather than "+
				"the gate deciding anything", show(deep.PixFmt), show(deep.BitsPerRawSample))
		}
		if !equal(shallow.PixFmt, new("yuv420p")) || shallow.BitsPerRawSample != nil {
			t.Fatalf("MediaFile{Flachbild}.PixFmt and BitsPerRawSample are %s and %s, want yuv420p "+
				"and nil — the neighbour is the baseline format, reported the way most files report "+
				"it: a name and no depth at all", show(shallow.PixFmt), show(shallow.BitsPerRawSample))
		}

		if got := ffmpeg.extractedNames(t); !slices.Equal(got, []string{"Flachbild.mp4"}) {
			t.Fatalf("ffmpeg was run for %v, want only Flachbild.mp4 — the two files declare the "+
				"same number of pixels and the deeper one costs four times the bytes for them, "+
				"which is the whole of #205: a pixel count is not a byte budget", got)
		}

		flachbild := derivedImageID(t, db, roots[0].ID, "Flachbild.mp4")
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, []string{flachbild + ".jpg"}) {
			t.Errorf("the cache holds %v, want just %q — one frame for the file that was extracted "+
				"and nothing for the one that was skipped", got, flachbild+".jpg")
		}
		checkImageID(t, "Movie{Flachbild}", movieNamed(t, db, roots[0].ID, "Flachbild").ImageID,
			flachbild)
		if got := movieNamed(t, db, roots[0].ID, "Tiefenbild").ImageID; got != nil {
			t.Errorf("Movie{Tiefenbild}.ImageID = %s, want nil — no frame was grabbed, so a row "+
				"claiming one would point at a file that is not there", show(got))
		}
		// Indexed, placed and playable. What it has is no tile picture, which is
		// not something a household can act on — the same judgement every other
		// skip in this file makes.
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — the film is indexed and "+
				"playable, it just has no tile picture", unmatched)
		}
	})

	t.Run("a thumbnail cache directory that cannot be created costs the scan nothing", func(t *testing.T) {
		// Attributes checked: Status.State, the file's ImageID, that ffmpeg was
		// never forked, and the root's unmatched_file rows.
		t.Parallel()

		if os.Geteuid() == 0 {
			t.Skip("skipping: running as root, which can create a directory under one with no write bit")
		}

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		root := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// Unlike the unwritable cache directory scenario 17 stages, the *parent*
		// of the cache directory is made unwritable here, and the cache
		// directory itself is left absent — so os.MkdirAll(s.thumbnailDir, ...)
		// is what fails. Against an existing directory, whatever its own mode,
		// MkdirAll is a no-op that succeeds; only a leaf that still has to be
		// created can exercise the branch this scenario is for.
		parent := t.TempDir()
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatalf("staging an unwritable parent directory: %v", err)
		}
		t.Cleanup(func() {
			// Restored so the temporary directory can be removed at the end.
			if err := os.Chmod(parent, 0o700); err != nil {
				t.Errorf("restoring the parent directory's mode: %v", err)
			}
		})
		cacheDir := filepath.Join(parent, "thumbnails")

		status := runScan(t, thumbnailingScanner(t, db, probe, ffmpeg, cacheDir), scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q — a cache directory that cannot be created "+
				"costs pictures, not the library", status.State, status.Error, scanner.StateCompleted)
		}

		if got := ffmpeg.extractions(t); got != nil {
			t.Errorf("ffmpeg ran %v, want it never to have been started — thumbnailAll returns "+
				"before the loop that would fork it once MkdirAll itself has failed", got)
		}
		if got := movieNamed(t, db, roots[0].ID, "Casablanca").ImageID; got != nil {
			t.Errorf("Movie{Casablanca}.ImageID = %s, want nil — nothing was ever cached, so a "+
				"row claiming a frame would point at a file that is not there", show(got))
		}
		if unmatched := unmatchedFor(t, db, roots[0].ID); len(unmatched) != 0 {
			t.Errorf("the scan reported %v as unplaceable, want nothing — the film is indexed "+
				"and playable, it just has no tile picture", unmatched)
		}
	})

	t.Run("a scan cancelled mid-extraction neither caches a frame nor logs a warning for the worker it interrupted", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, that the cache
		// gained no frame for the extraction in flight, and that the log
		// recorded no "could not generate a thumbnail" warning.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		root := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})
		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)

		runScan(t, s, scanner.Request{})
		before := movieNamed(t, db, roots[0].ID, "Casablanca")
		if before.ImageID == nil {
			t.Fatal("the first scan left Movie{Casablanca}.ImageID nil; there is no cached frame " +
				"for the second scan to be cancelled while regenerating")
		}
		if err := os.Remove(filepath.Join(cacheDir, *before.ImageID+".jpg")); err != nil {
			t.Fatalf("deleting the cached frame by hand: %v", err)
		}

		// ffprobe is left fast: the file is otherwise unchanged, so needsProbe
		// is false and this run's probe pass does nothing at all, reaching
		// thumbnailAll almost immediately. The extraction the deleted frame
		// forces is what dawdles, so Shutdown's cancellation below lands while
		// that worker is in flight rather than during the probe pass — which
		// already has its own cancellation scenario, in scanner_test.go's
		// "a shutdown mid-run leaves the index consistent".
		ffmpeg.dawdles(t, 5)

		if _, err := s.Start(t.Context(), scanner.Request{}); err != nil {
			t.Fatalf("Start() = %v, want the scan admitted", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), scanDeadline)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown() = %v, want it to return once the run has stopped", err)
		}

		status := s.Status()
		if status.State != scanner.StateFailed {
			t.Errorf("Status.State = %q, want %q — a run cut short is never recorded as a "+
				"completed one", status.State, scanner.StateFailed)
		}
		if got, want := status.Error, "the scan was interrupted"; got != want {
			t.Errorf("Status.Error = %q, want %q", got, want)
		}

		if cachedFrameExists(t, cacheDir, *before.ImageID) {
			t.Errorf("a frame exists at %q, want none — the extraction was cancelled before "+
				"writeAtomically ever ran", *before.ImageID)
		}

		// The assertion this scenario is for. Without the
		// !errors.Is(err, context.Canceled) check in thumbnailAll's worker,
		// every extraction a shutdown interrupts would log this line — one per
		// file in flight, on every restart.
		for _, w := range recorder.warnings(t) {
			if w.Message == "could not generate a thumbnail" {
				t.Errorf("the log recorded %q, want no warning for a worker Shutdown interrupted "+
					"— only Canceled is swallowed, precisely so a restart does not write one line "+
					"per file that was simply cut off", w.Raw)
			}
		}
	})

	t.Run("extracting with more than one worker at a time still gives every file the right picture", func(t *testing.T) {
		// Attributes checked: every title's ImageID against library.ImageID
		// recomputed from its own row, and the cache directory's entries.
		t.Parallel()

		// Run this scenario with `go test -race`: it is the one place in this
		// file that puts more than one extraction worker in flight together, so
		// it is the only scenario that could ever exercise a race in
		// thumbnailAll's shared images map — the exact surface a comment on
		// #20 flagged while #8 was being implemented.
		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		cacheDir := newCacheDir(t)
		names := []string{"Ada.mp4", "Bruno.mp4", "Clara.mp4", "David.mp4", "Elke.mp4", "Frank.mp4"}
		root := writeTree(t, names...)
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// Four workers against six files, so more than one worker is in flight
		// together for most of the run rather than only at its very start.
		s := concurrentThumbnailingScanner(t, db, probe, ffmpeg, cacheDir, 4)

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}
		if got, want := len(ffmpeg.extractions(t)), len(names); got != want {
			t.Fatalf("ffmpeg ran %d times, want %d — one per file", got, want)
		}

		var wantCache []string
		for _, name := range names {
			title := strings.TrimSuffix(name, ".mp4")
			id := derivedImageID(t, db, roots[0].ID, name)
			checkImageID(t, "Movie{"+title+"}", movieNamed(t, db, roots[0].ID, title).ImageID, id)
			wantCache = append(wantCache, id+".jpg")
		}
		slices.Sort(wantCache)
		if got := cacheEntries(t, cacheDir); !slices.Equal(got, wantCache) {
			t.Errorf("the cache holds %v, want %v — every worker's result has to survive the "+
				"others writing to the same map under the mutex thumbnailAll's own comment "+
				"describes", got, wantCache)
		}
	})

	t.Run("a thumbnail cache directory restored group- or other-writable is warned about and tightened", func(t *testing.T) {
		// Attributes checked: the warning the scan logs, that the warning names
		// the read half as well as the write half (ADR 0012, #354), and the cache
		// directory's mode afterwards.
		t.Parallel()

		db := openIndex(t)
		probe := newFFprobe(t)
		ffmpeg := newFFmpeg(t)
		root := writeTree(t, "Casablanca.mp4")
		seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		// Created ahead of the scan, unlike newCacheDir's usual absent path — this
		// is the "restored from a snapshot" case #202 describes, where
		// os.MkdirAll is a no-op and the mode that survives is whatever the
		// directory already carried. Chmod is used rather than MkdirAll's own
		// mode argument because that argument is masked by the process umask and
		// so cannot be trusted to land on the exact bits this scenario stages.
		cacheDir := filepath.Join(t.TempDir(), "thumbnails")
		if err := os.MkdirAll(cacheDir, 0o777); err != nil {
			t.Fatalf("staging the cache directory: %v", err)
		}
		if err := os.Chmod(cacheDir, 0o777); err != nil {
			t.Fatalf("widening the cache directory's mode: %v", err)
		}

		s, recorder := recordingThumbnailingScanner(t, db, probe, ffmpeg, cacheDir)
		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted {
			t.Fatalf("Status.State = %q (%s), want %q", status.State, status.Error, scanner.StateCompleted)
		}

		warnings := recorder.warnings(t)
		// Selected on Message rather than Raw, so an attribute that happened to
		// carry the opening clause could not pick the wrong record.
		var exposure string
		for _, w := range warnings {
			if strings.Contains(w.Message, "the thumbnail cache directory is open to the rest of this "+
				"machine") {
				exposure = w.Message
				break
			}
		}
		if exposure == "" {
			t.Errorf("the scan's warnings are %v, want one naming the thumbnail cache directory as "+
				"open to the rest of this machine", warnings)
		} else {
			// The opening clause above only says which branch ran. These say what
			// the household is told it lost, which is the half ADR 0012 rests on:
			// since ADR 0010 every name in this directory is an image id, and an
			// image id is getImage's whole authentication, so a cache the rest of
			// the machine could read was a listing of live capabilities rather
			// than only a place a frame could be swapped. A warning naming just
			// the writer would let an operator read "tightening it now" as the end
			// of the incident (#354).
			//
			// Two substrings rather than the sentence, so rewording the prose
			// around them is not a failure while dropping either half is.
			for _, phrase := range []string{
				"a reader could have listed every image id",
				"no other credential",
			} {
				if !strings.Contains(exposure, phrase) {
					t.Errorf("the exposure warning is %q, want it to say %q as well — the frames' "+
						"names are the ids that fetch them, so an operator who is told only that "+
						"a writer could have swapped a frame is never told to treat the ids "+
						"themselves as disclosed", exposure, phrase)
				}
			}
		}

		// The same floor scenario 16 asserts on a freshly created directory: no
		// bit beyond 0750, and nothing at all for others. Here it is what the
		// tightening left behind rather than what MkdirAll asked for.
		info, err := os.Stat(cacheDir)
		if err != nil {
			t.Fatalf("stat on the cache directory: %v", err)
		}
		mode := info.Mode().Perm()
		if mode&^0o750 != 0 {
			t.Errorf("the cache directory is mode %o after the scan, want no bit beyond 750 — a "+
				"directory restored wide open should have been tightened, not just warned about",
				mode)
		}
		if mode&0o007 != 0 {
			t.Errorf("the cache directory is mode %o after the scan, want no permissions for "+
				"others", mode)
		}
	})
}
