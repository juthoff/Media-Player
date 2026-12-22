// Tests for internal/scanner.New, for the state a Scanner reports before and
// after a run, and for the helpers the other external test files in this
// package share.
//
// A scan is the one operation in this server that touches everything at once,
// so every scenario in this package runs against the real things rather than
// against stand-ins: a migrated SQLite index in a t.TempDir(), a real directory
// tree of real (tiny) MP4 files, and a real child process standing in for
// ffprobe. The only substitution is that process — a #!/bin/sh script injected
// through the public media.Options{Binary: ...} field, exactly as
// internal/media's own tests inject it. It writes one line per invocation into
// a log file, prints a canned ffprobe document — one for the whole library, or
// one of its own for a named file — and can be told to refuse a named file, to
// dawdle, or to run a script of the scenario's own while a probe is in flight.
// That log is the instrument the central claim of this package rests on: a
// rescan of a library nobody touched must not add a line to it.
// Production code gains no test-only seam.
//
// Which file the fake is looking at, it reads out of the file. #95 made
// internal/media open every file itself and hand the child the verified
// descriptor as /dev/fd/3, so no invocation's argv names the file any more —
// and a fake that has to tell Casablanca from Metropolis is in the same
// position as the household this server protects: the only trustworthy answer
// is in the bytes it was actually given. Every fixture therefore carries its
// own base name at a fixed offset; see fixtureNameOffset and minimalMP4.
//
// The MP4 files are built byte by byte rather than muxed, because what
// internal/media reads out of them is the top-level box layout and eight bytes
// of moov followed by a short mdat is enough to answer that. Every one of them
// is a few hundred bytes; nothing in this repository commits library content,
// and there is no testdata directory.
//
// Package scanner_test: New, Start, Status, Shutdown, the three errors and the
// four reason constants are the whole surface, and asserting from outside
// proves the HTTP handlers in internal/api can drive it the way they do.
// Nothing unexported is reached for.
//
// The suite needs a POSIX shell for the fake ffprobe, so TestMain skips it
// whole on Windows.
//
// Scenarios:
//  1. a scanner that has not run reports the contract's idle state — checks:
//     Status.State, and that Counts, StartedAt, FinishedAt, CurrentLibraryID
//     and Report are all absent
//  2. New refuses what it cannot work without — checks: the error message for a
//     missing index, a missing logger, an empty extension list, a nil, an empty
//     and a wrong-length image-id key (#355), and a series-wide and a
//     per-season numbering override outside the two overridable modes, and
//     that no Scanner came back with any of them
//  3. a deployment with no ffprobe fails every scan and changes nothing —
//     checks: that New still succeeds, Status.State, Status.Error,
//     Status.Report, the five counters, and that the rows an earlier scan wrote
//     are all still there
//  4. sameSeasonRow tells a rewritten season row from the one a scan left —
//     checks: that a change to each of ID, Number, FolderName, NumberingMode,
//     EpisodeCount and UpdatedAt makes it report false, that a change to
//     SeriesID, Title or AddedAt does not, and that UpdatedAt read back in
//     another location still counts as the same instant
//  5. sameEpisodeRow tells a rewritten episode row from the one a scan left —
//     checks: that a change to each of ID, MediaFileID, SeasonID, SeasonNumber,
//     EpisodeNumber, AbsoluteNumber (set, cleared or renumbered), Title and
//     UpdatedAt makes it report false, that a change to SeriesID,
//     DurationSeconds, ImageID or AddedAt does not, that an equal
//     AbsoluteNumber behind a different pointer still matches, and that two
//     rows both leaving AbsoluteNumber unset match
//  6. a scanner built with no Roots trusts no library — checks: Status.State
//     and Status.Error, that Report.Libraries is empty, the five counters, that
//     ffprobe never ran, that no media_file row was written under the indexed
//     root, and ErrNoSuchLibrary from a request naming that root (#349)
//
// Out of scope:
//   - The indexing itself, which scan_test.go and rescan_test.go drive.
//   - Start's admission rules and what a shutdown leaves behind, which
//     status_test.go drives.
//   - A file that stops being a file while the scan is probing, which
//     substitution_unix_test.go drives through the afterProbing hook below.
//   - Thumbnail generation, which thumbnail_test.go drives through a second
//     fake binary standing in for ffmpeg — including the rescan that must fork
//     none of them.
//   - The HTTP operations that call Start and Status. They are internal/api's
//     subject, and its scan_test.go is where they are covered.
//   - The resource bounds of #51, which are series_internal_test.go's subject
//     for the arithmetic and status_test.go's for what a real scan of a root
//     past them does, and the numbering-mode overrides of #45, whose wiring is
//     series_internal_test.go's subject too and whose rules are
//     internal/naming's.
//   - Real ffprobe, covered by internal/media's integration_test.go — except
//     for memoryceiling_test.go, whose claim (#741) is about what a real
//     ffprobe reports under RLIMIT_AS — and the numbering rules themselves,
//     covered by internal/naming.
package scanner_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/fakeexec"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/memlimit"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"

	// The driver behind backdateTombstone's own connection. internal/storage
	// registers it for its own use, but this package opens the index file
	// directly for the one thing no repository will do — writing a deleted_at
	// older than now — and a blank import is what makes "sqlite" a name
	// database/sql knows here.
	_ "modernc.org/sqlite"
)

// TestMain answers memlimit's trampoline before anything else, then skips the
// whole package on Windows. Every scenario stands ffprobe up as a shell script,
// and several of them also rely on POSIX file modes.
//
// The Dispatch call is for memoryceiling_test.go, the one scenario here that
// builds a Prober with Options.MemoryLimit set: the trampoline re-executes this
// process's own binary, which inside go test is this test binary rather than
// mediaserver, so it has to answer the sentinel mediaserver's main does. For
// every other invocation it recognises nothing and returns at once.
func TestMain(m *testing.M) {
	memlimit.Dispatch(os.Args[1:])
	if runtime.GOOS == "windows" {
		fmt.Println("skipping internal/scanner: the scenarios need a POSIX shell")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// indexedExtensions is what config.Scan supplies a real Scanner: lowercase and
// leading-dot. Every scenario uses the same list, so that a file with any other
// extension is a deliberate choice rather than an accident of configuration.
var indexedExtensions = []string{".mp4", ".m4v"}

// hangDeadline is the un-instrumented bound on a scan, and stays that bound
// under -race for awaitBounded, whose small fixture exists to catch a probe
// that never returns: stretching it would only delay that failure.
const hangDeadline = 60 * time.Second

// scanDeadline bounds how long a scenario waits for a run to leave the running
// state. Generous on purpose: most scans here are a handful of files against a
// local disk, so anything approaching this is a scanner that has stopped
// rather than one that is slow.
//
// The fixtures built to reach a production cap — 200,000-entry walks, five
// thousand files forking the fake ffprobe each — once needed twice this: run
// in parallel they contended for one disk until two crossed a minute. Since
// #620 they take serializeHeavyFixture's slot one at a time and each costs
// what it costs alone (eight to twenty-five seconds on a dev Mac), so the
// un-instrumented bound is hangDeadline again. raceDeadlineScale stretches it
// under -race, at the detector's slowdown.
const scanDeadline = raceDeadlineScale * hangDeadline

// logRecorder collects what a Scanner wrote, for what a scan does that leaves
// no other trace: the warning it logs before it empties a root, the warning
// that counts what lookalike names withheld, and the info line naming an
// override that matched nothing — whose absence a scenario asserts as often as
// its presence.
//
// The run writes from its own goroutine while the scenario reads back from the
// test's, so the writer has to be safe for concurrent use: slog serialises its
// own handler but is only as safe as the writer underneath it. The lock is not
// belt and braces either, since the default suite cannot catch its absence —
// make test inherits the Makefile's CGO_ENABLED=0 and the race detector needs
// cgo, so an unguarded buffer here would corrupt quietly rather than fail. Only
// make test-race, which opts cgo back in for that one recipe, would report it.
type logRecorder struct {
	// mu guards buf.
	mu sync.Mutex
	// buf holds every record written so far, one JSON document per line.
	buf bytes.Buffer
}

// Write appends p under the lock.
func (r *logRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.buf.Write(p)
}

// logRecord is one entry a recording Scanner wrote.
//
// It carries the line it was decoded from as well as the fields, because "the
// record names no mount point" is a claim about the whole of it rather than
// about any one attribute of it.
type logRecord struct {
	// Level is slog's own name for the severity.
	Level string `json:"level"`
	// Message is what the record says.
	Message string `json:"msg"`
	// Library is the configured root name the scanner attached to it, and is
	// empty on a record that names no root.
	Library string `json:"library"`
	// Files is how many indexed rows the record said were about to go, and is
	// zero on a record that counts none.
	Files int `json:"files"`
	// Count is thumbnailAll's own aggregated geometry-skip total (#209), and is
	// zero on a record that carries no such count.
	Count int `json:"count"`
	// Raw is the line the fields above were decoded from.
	Raw string `json:"-"`
}

// warnings returns every warning the Scanner has written so far, decoded and in
// the order it wrote them.
//
// Only the warnings, because that is the level the one removal a later scan
// cannot undo is announced at: a scenario asserting on it wants to know that it
// was not logged as an ordinary progress line.
func (r *logRecorder) warnings(t *testing.T) []logRecord {
	t.Helper()

	r.mu.Lock()
	written := r.buf.String()
	r.mu.Unlock()

	var warnings []logRecord
	for line := range strings.SplitSeq(written, "\n") {
		if line == "" {
			continue
		}
		var record logRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		if record.Level != slog.LevelWarn.String() {
			continue
		}
		record.Raw = line
		warnings = append(warnings, record)
	}
	return warnings
}

// messages returns the Message of every record the Scanner has written so far,
// at any level, in the order it wrote them.
//
// Every level, unlike warnings, because what it serves is a claim that a line
// was never written at all — and "a configured numbering override matched no
// season" is logged at info, so a filter on the level would make that claim
// hold vacuously. Each line is decoded for its message alone, so that a record
// carrying an attribute logRecord would type differently cannot fail the read.
func (r *logRecorder) messages(t *testing.T) []string {
	t.Helper()

	r.mu.Lock()
	written := r.buf.String()
	r.mu.Unlock()

	var messages []string
	for line := range strings.SplitSeq(written, "\n") {
		if line == "" {
			continue
		}
		var record struct {
			// Message is what the record says.
			Message string `json:"msg"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decoding the log record %q: %v", line, err)
		}
		messages = append(messages, record.Message)
	}
	return messages
}

// openIndex opens a migrated, empty index inside the test's own temporary
// directory and closes it when the test ends.
//
// SQLite is embedded, so this is the real driver against a real file: the
// schema's cascades and unique indexes are half of what a scan relies on, and
// a fake would prove that the fake behaves.
func openIndex(t *testing.T) *storage.DB {
	t.Helper()

	return storagetest.Open(t)
}

// openIndexAt is openIndex plus the path the index file lives at, for a
// scenario that has to stage a column no repository will write.
//
// The tombstone scenarios need it: MediaFileRepo.TombstoneMany stamps
// time.Now(), the reaping window is thirty days wide, and there is no clock to
// wind forward — so the only way to produce a row that is genuinely old enough
// to be reaped is to write deleted_at directly. See backdateTombstone.
func openIndexAt(t *testing.T) (*storage.DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	return storagetest.OpenAt(t, path), path
}

// backdateTombstone marks one media_file row gone at a given instant, through a
// connection of the test's own.
//
// Bypassing the repository is the point rather than a shortcut: what is being
// staged is the passage of the thirty-day retention window
// scanner.mediaFileReapAfter defines, and no call this package exposes can
// produce a deleted_at older than the moment it was made. The value written is
// exactly what storage's own formatTime would have written — RFC 3339, UTC, to
// the second — so nothing downstream can tell this apart from a tombstone a
// scan placed a month ago.
func backdateTombstone(t *testing.T, indexPath, id string, at time.Time) {
	t.Helper()

	raw, err := sql.Open("sqlite", "file:"+indexPath)
	if err != nil {
		t.Fatalf("opening %s directly: %v", indexPath, err)
	}
	defer func() {
		if err := raw.Close(); err != nil {
			t.Errorf("closing the direct connection: %v", err)
		}
	}()

	result, err := raw.Exec(
		`UPDATE media_file SET deleted_at = ? WHERE id = ?`,
		at.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05Z"), id)
	if err != nil {
		t.Fatalf("back-dating the tombstone on %q: %v", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		t.Fatalf("reading how many rows the back-dating touched: %v", err)
	}
	if affected != 1 {
		t.Fatalf("back-dating the tombstone on %q touched %d rows, want 1", id, affected)
	}
}

// clearProbeStamp sets one media_file row's probed_at to NULL through a
// connection of the test's own, leaving every other column as it was.
//
// It stages what 0024_media_file_cover_stream.sql leaves on a film's file
// (#111): the same statement, narrowed to one row. Bypassing the repository is
// the point, as it is for backdateTombstone — UpsertMany would also move
// updated_at, which the migration does not, so a scenario built on it would be
// about a different row.
func clearProbeStamp(t *testing.T, indexPath, id string) {
	t.Helper()

	raw, err := sql.Open("sqlite", "file:"+indexPath)
	if err != nil {
		t.Fatalf("opening %s directly: %v", indexPath, err)
	}
	defer func() {
		if err := raw.Close(); err != nil {
			t.Errorf("closing the direct connection: %v", err)
		}
	}()

	result, err := raw.Exec(`UPDATE media_file SET probed_at = NULL WHERE id = ?`, id)
	if err != nil {
		t.Fatalf("clearing the probe stamp on %q: %v", id, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		t.Fatalf("reading how many rows the clearing touched: %v", err)
	}
	if affected != 1 {
		t.Fatalf("clearing the probe stamp on %q touched %d rows, want 1", id, affected)
	}
}

// seedRoots reconciles library roots into the index and returns them as stored,
// in the order they were configured.
func seedRoots(t *testing.T, db *storage.DB, configured ...library.Library) []library.Library {
	t.Helper()

	stored, err := db.Libraries().Sync(t.Context(), configured)
	if err != nil {
		t.Fatalf("seeding %d library roots: %v", len(configured), err)
	}
	if len(stored) != len(configured) {
		t.Fatalf("Sync returned %d roots, want %d", len(stored), len(configured))
	}
	return stored
}

// writeFile writes data to path, failing the test rather than the scenario.
func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// writeUnder writes data at a slash-separated path below root, creating the
// directories above it, and returns the absolute path it wrote.
func writeUnder(t *testing.T, root, relPath string, data []byte) string {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating the directories above %s: %v", relPath, err)
	}
	writeFile(t, path, data)
	return path
}

// box builds a top-level MP4 box: a big-endian uint32 length covering the
// header as well, then the four-character type, then the payload.
func box(typ string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(8+len(payload)))
	copy(out[4:8], typ)
	return append(out, payload...)
}

// defaultFiller is how many bytes of mdat a fixture file carries when the
// scenario does not care about its size.
const defaultFiller = 64

// The fixture's own name, carried inside the fixture.
//
// Both fakes in this package have to answer "which file am I being asked
// about", and since #95 neither can read that off its command line: internal/media
// opens the file itself and hands the child the already-verified descriptor as
// /dev/fd/3, so every invocation's argv names the same string whatever file is
// behind it. That is the property the fix exists for — a name in the argv is a
// name that can be re-resolved to different bytes — and it leaves the bytes
// themselves as the only honest channel. So every fixture carries its own base
// name, and the fakes read it back through the descriptor they were handed,
// which means each one answers for the file it was actually given rather than
// for a name somebody could have changed underneath it.
const (
	// fixtureNameBox is the box type the name travels in. "free" is the
	// format's own "ignore me" box, so a real demuxer skips it and
	// internal/media's own faststart walk steps straight over it to the moov
	// behind it.
	fixtureNameBox = "free"
	// fixtureNameOffset is where the name starts, counted from the front of
	// the file: the ftyp box minimalMP4 writes first (8 header bytes and 16 of
	// brands) followed by this box's own 8-byte header. Fixed rather than
	// searched for, because what reads it is a shell script with dd and no
	// business parsing a container.
	fixtureNameOffset = 8 + 16 + 8
	// fixtureNameLength is how many bytes the field holds, NUL-padded. Ample
	// for the longest name any scenario here uses, and minimalMP4 refuses a
	// name that would not fit rather than storing a truncated one.
	fixtureNameLength = 128
	// fixtureDescriptorPath is where the fakes read that field from. It is
	// internal/media's own probeDescriptorPath, spelled out because it is
	// unexported and this is another package; the argv assertions in
	// internal/media's probe_test.go and thumbnail_test.go are what keep the
	// two spellings honest.
	fixtureDescriptorPath = "/dev/fd/3"
	// unnamedFixture is what a fake logs when the field holds nothing — a
	// zero-length file, or one some scenario wrote without going through
	// minimalMP4. A placeholder rather than an empty line, so that a fixture
	// the fakes cannot identify is visible in a failure message instead of
	// silently shortening the log.
	unnamedFixture = "(a fixture carrying no name)"
)

// minimalMP4 returns the bytes of a small, well-formed, faststart MP4 named
// after the file it is about to be written as: brand, the name box above, then
// moov, then a filler mdat.
//
// The layout is load-bearing rather than decorative. internal/media reads the
// top-level boxes itself to decide Info.Faststart, so a file of arbitrary bytes
// would store that field as nil and a scenario could not tell "the layout says
// playback can begin immediately" from "the layout could not be read". filler
// sizes the mdat, which is what a scenario varies when it needs the file's size
// to change without its name changing.
//
// name is the base name the file will be written under, and is what both fakes
// recover to decide which file they were handed — see the constants above. It
// is passed rather than derived because a scenario that rewrites a file in
// place (a bigger filler, standing in for a re-encode) builds the bytes before
// it names them.
func minimalMP4(t *testing.T, name string, filler int) []byte {
	t.Helper()

	// Bytes rather than characters: the field is a fixed number of bytes and
	// several fixtures are named in German, where one character is two of them.
	if len(name) > fixtureNameLength {
		t.Fatalf("the fixture name %q is %d bytes, and the name box holds %d — give the file a "+
			"shorter name, or widen fixtureNameLength and the dd that reads it", name, len(name),
			fixtureNameLength)
	}
	named := make([]byte, fixtureNameLength)
	copy(named, name)

	var out []byte
	out = append(out, box("ftyp", []byte("isomiso2avc1mp41"))...)
	out = append(out, box(fixtureNameBox, named)...)
	out = append(out, box("moov", make([]byte, 8))...)
	out = append(out, box("mdat", make([]byte, filler))...)
	return out
}

// writeMedia writes a minimal MP4 at a slash-separated path below root and
// returns its absolute path.
func writeMedia(t *testing.T, root, relPath string, filler int) string {
	t.Helper()

	return writeUnder(t, root, relPath, minimalMP4(t, path.Base(relPath), filler))
}

// writeTree writes a minimal MP4 at each of the given paths below a fresh
// temporary directory, and returns that directory. It is how a scenario states
// a library's layout as the list of files it is.
func writeTree(t *testing.T, relPaths ...string) string {
	t.Helper()

	root := t.TempDir()
	for _, relPath := range relPaths {
		writeMedia(t, root, relPath, defaultFiller)
	}
	return root
}

// removeUnder deletes a file at a slash-separated path below root, which is
// what a household emptying a folder looks like to the next scan.
func removeUnder(t *testing.T, root, relPath string) {
	t.Helper()

	if err := os.Remove(filepath.Join(root, filepath.FromSlash(relPath))); err != nil {
		t.Fatalf("removing %s: %v", relPath, err)
	}
}

// removeDirUnder deletes a whole directory, and everything under it, at a
// slash-separated path below root — what a household deleting a folder it no
// longer wants looks like to the next scan, as distinct from renameUnder,
// which is what a folder merely moving looks like.
func removeDirUnder(t *testing.T, root, relPath string) {
	t.Helper()

	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(relPath))); err != nil {
		t.Fatalf("removing %s: %v", relPath, err)
	}
}

// renameUnder moves a file or a whole directory from one slash-separated path
// below root to another, creating the directories above the destination.
// Renaming a directory to a dot-prefixed name is how the dot-rename scenarios
// reproduce #238: it leaves exactly the sibling the walk needs to see, as
// distinct from removeDirUnder, which is what a folder genuinely deleted
// looks like to the next scan.
func renameUnder(t *testing.T, root, from, to string) {
	t.Helper()

	destination := filepath.Join(root, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		t.Fatalf("creating the directories above %s: %v", to, err)
	}
	if err := os.Rename(filepath.Join(root, filepath.FromSlash(from)), destination); err != nil {
		t.Fatalf("renaming %s to %s: %v", from, to, err)
	}
}

// The canned ffprobe fragments the fake prints, in the shape a real ffprobe
// does — including the two things that catch a naive decoder out: every numeric
// format field arrives as a JSON string, while a stream's width and height
// arrive as JSON numbers.
const (
	// h264Stream is an ordinary H.264 video track.
	h264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1500.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// oversizedH264Stream is a picture track declaring a frame larger than this
	// server will ask a decoder to build: 7680x4320 is 33,177,600 pixels against
	// a budget of 8,847,360.
	//
	// A header rather than a file, which is the whole shape of the hazard: the
	// geometry is read without decoding anything, so the fixture behind it stays
	// the same hundred bytes every other one is while asking for a quarter of a
	// gigabyte of buffers.
	oversizedH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":7680,"height":4320,"duration":"1500.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// undefaultedH264Stream is h264Stream with the default flag cleared, for the
	// one document that carries a second video track the muxer marked default
	// instead. Everything else about it is the ordinary feature.
	undefaultedH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":320,"height":240,"duration":"1500.000000",` +
		`"disposition":{"default":0,"attached_pic":0,"still_image":0}}`
	// defaultOversizedH264Stream is a second picture track, listed after the
	// feature and marked default, declaring the same 7680x4320 frame
	// oversizedH264Stream does.
	//
	// It is the shape internal/media's stream selection and ffmpeg's old
	// -map 0:V:0 disagreed about: the first prefers the track the muxer marked
	// default, the second took the first video track that was not an attached
	// picture and had no opinion about the flag. #207 closed that by mapping
	// the probe's own stream index, so the two now name the same track by
	// construction — this fixture still says which track the gate reads its
	// geometry from, which is the half of the question a fake ffmpeg can
	// answer.
	//
	// The index is 2 rather than 1 deliberately: it is the number that reaches
	// media_file.video_stream_index and, from there, the extraction's -map, so
	// a document whose picture tracks were numbered 0 and 1 could not tell an
	// absolute specifier from a video-relative one.
	defaultOversizedH264Stream = `{"index":2,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":7680,"height":4320,"duration":"1500.000000",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// dciH264Stream is a picture track at 4096x2160 — DCI 4K, which is the
	// decode budget exactly — in the ordinary eight-bit 4:2:0 that budget was
	// measured against. It is the admitted half of the pair below.
	dciH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":4096,"height":2160,"duration":"1500.000000","pix_fmt":"yuv420p",` +
		`"disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// deepDCIH264Stream is the same frame size in ten-bit 4:4:4, which is four
	// times the bytes for the identical pixel count: #205 measured this decode
	// at roughly 304 MB resident against the Pi's one gigabyte, and a pixel
	// count alone cannot tell it from the row above.
	deepDCIH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"width":4096,"height":2160,"duration":"1500.000000","pix_fmt":"yuv444p10le",` +
		`"bits_per_raw_sample":"10","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// dimensionlessH264Stream is a picture track with a runtime and no frame size
	// at all — no width key and no height key, which is how a container that
	// reports none appears rather than as a pair of zeroes.
	dimensionlessH264Stream = `{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1",` +
		`"duration":"1500.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// aacStream is an ordinary AAC audio track.
	aacStream = `{"index":1,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"duration":"1500.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// soleAACStream is the sound track of a file that carries no picture at all,
	// at the index it would really occupy when nothing precedes it.
	//
	// An audio file behind an .mp4 name is what this is: a household's share
	// holds them, the walk indexes them on their extension, and the probe
	// records the file with "no video stream" as its reason rather than
	// dropping it (ADR 0005). What it has no business doing is costing an
	// ffmpeg — there is no video stream for the extraction's -map to name, and
	// before #207 the argv picked its own and forked anyway, once per scan for
	// the life of the library.
	soleAACStream = `{"index":0,"codec_type":"audio","codec_name":"aac","codec_tag_string":"mp4a",` +
		`"duration":"1500.000000","disposition":{"default":1,"attached_pic":0,"still_image":0}}`
	// coverArtStream is a still picture the muxer flagged as attached art,
	// which is what an audio file with a poster embedded in it carries.
	//
	// internal/media reads it as artwork rather than as a feature, so a file
	// whose only picture track is this one has no video stream — the same
	// answer soleAACStream produces, reached from the other direction, and the
	// second row of the gate this file's audio-only scenario covers.
	coverArtStream = `{"index":1,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"jpeg",` +
		`"width":600,"height":600,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// trailingCoverArtStream is a film's embedded poster behind h264Stream and
	// aacStream, at index 2 — where ffmpeg's mp4 muxer numbers the covr atom an
	// iTunes film carries, after every real track (#111). Two rather than one
	// so that it cannot share a number with either the feature or the sound.
	trailingCoverArtStream = `{"index":2,"codec_type":"video","codec_name":"mjpeg","codec_tag_string":"[0][0][0][0]",` +
		`"width":600,"height":900,"disposition":{"default":0,"attached_pic":1,"still_image":0}}`
	// defaultDuration is the runtime the fake reports unless a scenario changes
	// the document. It is what every indexed title's DurationSeconds is compared
	// against.
	defaultDuration = 1500.0
)

// mp4Format is the container block of an MP4 lasting the given number of
// seconds. The demuxer names the whole family it serves, which is why the
// file's own extension is what Container ends up reporting.
func mp4Format(duration float64) string {
	return fmt.Sprintf(`{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"%f",`+
		`"size":"112","bit_rate":"222536"}`, duration)
}

// matroskaFormat is the container block of a Matroska lasting the given number
// of seconds — a file ffprobe reads perfectly well and this server will not
// play.
//
// It is the shape of a mis-named file on a share the household writes to, and
// ADR 0005 requires such a file to be indexed with a reason rather than dropped.
// Container therefore carries the demuxer's own name verbatim, which is what
// tells it apart from the MP4 family.
func matroskaFormat(duration float64) string {
	return fmt.Sprintf(`{"format_name":"matroska,webm","duration":"%f",`+
		`"size":"112","bit_rate":"222536"}`, duration)
}

// taggedMP4Format is mp4Format at defaultDuration with tags, a JSON object,
// in the place ffprobe's -show_format prints a file's metadata.
func taggedMP4Format(tags string) string {
	return fmt.Sprintf(`{"format_name":"mov,mp4,m4a,3gp,3g2,mj2","duration":"%f",`+
		`"size":"112","bit_rate":"222536","tags":%s}`, defaultDuration, tags)
}

// checkTags compares the nine Tag fields of a stored row against an
// expectation, one by one, naming the scan the row came out of.
func checkTags(t *testing.T, when string, got, want library.MediaFile) {
	t.Helper()

	if !equal(got.TagTitle, want.TagTitle) {
		t.Errorf("after %s, MediaFile.TagTitle = %s, want %s", when, show(got.TagTitle), show(want.TagTitle))
	}
	if !equal(got.TagYear, want.TagYear) {
		t.Errorf("after %s, MediaFile.TagYear = %s, want %s", when, show(got.TagYear), show(want.TagYear))
	}
	if !equal(got.TagGenre, want.TagGenre) {
		t.Errorf("after %s, MediaFile.TagGenre = %s, want %s", when, show(got.TagGenre), show(want.TagGenre))
	}
	if !equal(got.TagDescription, want.TagDescription) {
		t.Errorf("after %s, MediaFile.TagDescription = %s, want %s",
			when, show(got.TagDescription), show(want.TagDescription))
	}
	if !equal(got.TagShow, want.TagShow) {
		t.Errorf("after %s, MediaFile.TagShow = %s, want %s", when, show(got.TagShow), show(want.TagShow))
	}
	if !equal(got.TagSeason, want.TagSeason) {
		t.Errorf("after %s, MediaFile.TagSeason = %s, want %s", when, show(got.TagSeason), show(want.TagSeason))
	}
	if !equal(got.TagEpisode, want.TagEpisode) {
		t.Errorf("after %s, MediaFile.TagEpisode = %s, want %s", when, show(got.TagEpisode), show(want.TagEpisode))
	}
	if !equal(got.TagEpisodeID, want.TagEpisodeID) {
		t.Errorf("after %s, MediaFile.TagEpisodeID = %s, want %s",
			when, show(got.TagEpisodeID), show(want.TagEpisodeID))
	}
	if !equal(got.TagMediaKind, want.TagMediaKind) {
		t.Errorf("after %s, MediaFile.TagMediaKind = %s, want %s",
			when, show(got.TagMediaKind), show(want.TagMediaKind))
	}
}

// probeJSON renders an ffprobe document from a format block and the stream
// blocks that follow it.
func probeJSON(format string, streams ...string) string {
	return `{"programs":[],"streams":[` + strings.Join(streams, ",") + `],"format":` + format + `}`
}

// playableMP4JSON is the document a plain, playable H.264/AAC MP4 produces. It
// is what the fake prints for every file no scenario has said anything else
// about.
func playableMP4JSON(duration float64) string {
	return probeJSON(mp4Format(duration), h264Stream, aacStream)
}

// fakeFFprobe is a shell script standing in for ffprobe, together with the
// control files that decide what it does and the log it records every
// invocation in.
//
// It is a child process rather than an injected interface because that is what
// the scanner really drives: the failure modes worth covering — a non-zero exit
// carrying ffprobe's own -show_error object, a probe that outlives a shutdown —
// are the failure modes a process has.
type fakeFFprobe struct {
	// dir holds the script, the control files and the log.
	dir string
	// binary is the script itself, for media.Options{Binary: ...}.
	binary string
	// argvLog is the file the script appends one line to per invocation, naming
	// the file it was asked about — the base name it recovered from the
	// descriptor it was handed, since #95 left nothing in the argv that could
	// say which file that was. The field keeps its name because what it records
	// is still "one line per fork".
	argvLog string
}

// newFFprobe stands ffprobe up as a shell script that logs what it is asked
// about and prints a canned document.
//
// Everything it needs lives in the test's own temporary directory, so two fakes
// in one test cannot see each other's files. The canned document is kept in its
// own file rather than inside the script, so that no amount of quoting can
// corrupt it.
func newFFprobe(t *testing.T) *fakeFFprobe {
	t.Helper()

	dir := t.TempDir()
	fake := &fakeFFprobe{
		dir:     dir,
		binary:  filepath.Join(dir, "ffprobe"),
		argvLog: filepath.Join(dir, "argv.log"),
	}

	for _, control := range []string{"refused", "after", "documents"} {
		if err := os.Mkdir(filepath.Join(dir, control), 0o755); err != nil {
			t.Fatalf("staging the fake ffprobe: %v", err)
		}
	}
	fake.printsDocument(t, playableMP4JSON(defaultDuration))

	// ffprobe is invoked as "-v error ... -- <operand>", so the last argument is
	// the input — which since #95 is /dev/fd/3 for every file rather than the
	// file's own path. The diagnostic on stderr deliberately repeats it: a real
	// ffprobe glues its input argument into every one of its messages, and a
	// scenario asserting that the stored reason carries no path is only worth
	// writing if the fake writes something path-shaped in the first place. It is
	// read out of the argv rather than hardcoded so that this fake keeps
	// describing whatever internal/media actually passes.
	//
	// Which file that operand stands for is a separate question, and the answer
	// is in the bytes: see fixtureNameOffset. LC_ALL=C because several fixtures
	// are named in German and tr is being asked to drop NUL padding, not to
	// interpret characters.
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("for arg in \"$@\"; do target=\"$arg\"; done\n")
	fmt.Fprintf(&script, "name=$(dd if=%s bs=1 skip=%d count=%d 2>/dev/null | LC_ALL=C tr -d '\\000')\n",
		fixtureDescriptorPath, fixtureNameOffset, fixtureNameLength)
	fmt.Fprintf(&script, "[ -n \"$name\" ] || name='%s'\n", unnamedFixture)
	fmt.Fprintf(&script, "printf '%%s\\n' \"$name\" >> '%s'\n", fake.argvLog)
	// Run before the fake answers and therefore before the probe of this file
	// returns, which is what lets a scenario change the mount while a scan is
	// looking at it. See afterProbing.
	fmt.Fprintf(&script, "if [ -f '%s'/\"$name\" ]; then sh '%s'/\"$name\"; fi\n",
		filepath.Join(dir, "after"), filepath.Join(dir, "after"))
	fmt.Fprintf(&script, "if [ -f '%s' ]; then sleep \"$(cat '%s')\"; fi\n",
		filepath.Join(dir, "delay"), filepath.Join(dir, "delay"))
	fmt.Fprintf(&script, "if [ -f '%s'/\"$name\" ]; then\n", filepath.Join(dir, "refused"))
	fmt.Fprintf(&script, "\tcat '%s'/\"$name\"\n", filepath.Join(dir, "refused"))
	script.WriteString("\tprintf '%s: Invalid data found when processing input\\n' \"$target\" >&2\n")
	script.WriteString("\texit 1\n")
	script.WriteString("fi\n")
	// A document of this file's own, when the scenario staged one. Before the
	// fallback below and after the refusal above, so that a scenario can give one
	// file a header of its own without saying anything about the others and
	// without taking away the ability to refuse it. See printsDocumentFor.
	fmt.Fprintf(&script, "if [ -f '%s'/\"$name\" ]; then\n", filepath.Join(dir, "documents"))
	fmt.Fprintf(&script, "\tcat '%s'/\"$name\"\n", filepath.Join(dir, "documents"))
	script.WriteString("\texit 0\n")
	script.WriteString("fi\n")
	fmt.Fprintf(&script, "cat '%s'\n", filepath.Join(dir, "document.json"))
	script.WriteString("exit 0\n")

	fakeexec.WriteScript(t, fake.binary, []byte(script.String()))
	return fake
}

// prober returns a media.Prober that runs the fake with the package's own
// per-probe timeout.
func (f *fakeFFprobe) prober(t *testing.T) *media.Prober {
	t.Helper()

	return f.proberWithTimeout(t, 0)
}

// proberWithTimeout returns a media.Prober that runs the fake and gives up on
// one file after the given timeout. Zero selects internal/media's own default,
// which is what every scenario but the timeout one wants.
func (f *fakeFFprobe) proberWithTimeout(t *testing.T, timeout time.Duration) *media.Prober {
	t.Helper()

	prober, err := media.New(media.Options{
		Binary:  f.binary,
		Timeout: timeout,
		Logger:  storagetest.DiscardLogger(),
		// This fake logs what it was asked about to prove which files were
		// probed and which were not; the argv self-check's own synthetic
		// invocation would log an extra call against no real file. See
		// media.Options.SkipArgvSelfCheck's own comment.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.New() with the fake ffprobe = %v, want nil", err)
	}
	return prober
}

// printsDocument sets what the fake prints for every file it has not been told
// to refuse. A scenario calls it between two scans when it needs the second
// probe of a file to report something different from the first.
func (f *fakeFFprobe) printsDocument(t *testing.T, document string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "document.json"), []byte(document))
}

// printsDocumentFor sets what the fake prints for one file, by base name,
// leaving every other file on whatever printsDocument last set.
//
// printsDocument alone cannot express a library whose files differ, because it
// writes the one document the fake prints for everything — so a scenario about
// one file's header among ordinary neighbours has no way to say which file it
// means. This is that way, and it is what a scenario needs whenever the
// neighbour is half the claim rather than scenery.
//
// Keyed on the base name for the reason refuses is, and with the same
// consequence: a scenario using it gives the file a name no sibling shares.
func (f *fakeFFprobe) printsDocumentFor(t *testing.T, baseName, document string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "documents", baseName), []byte(document))
}

// refuses makes the fake reject one file by base name, printing the
// -show_error object a real ffprobe prints for a file it cannot demux and
// exiting non-zero.
//
// Keyed on the base name because that is what a shell script can match on
// cheaply; a scenario using it therefore gives the file a name no sibling
// shares.
func (f *fakeFFprobe) refuses(t *testing.T, baseName, message string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "refused", baseName),
		[]byte(`{"error":{"code":-1094995529,"string":"`+message+`"}}`))
}

// refusesOpaquely makes the fake reject one file by base name with a bare
// non-zero exit and no -show_error object at all — the shape -max_pixels and
// -max_alloc's own refusal produces (#206), unlike refuses, which always
// prints one.
//
// The same "refused" control directory refuses uses, with nothing in it: the
// script cats the file before exiting non-zero, so an empty one leaves stdout
// empty, internal/media's (*Prober).output cannot decode a document out of it,
// and the *media.ProbeError it builds keeps Code and Message at zero. That is
// the whole difference between the two, and it is the difference between a
// file the next scan drops and one it keeps (#213).
func (f *fakeFFprobe) refusesOpaquely(t *testing.T, baseName string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "refused", baseName), []byte{})
}

// accepts undoes refuses or refusesOpaquely for one file by base name, so the
// fake answers it with its document again. A scenario calls it between two
// scans when a probe that failed once is to succeed the next time.
func (f *fakeFFprobe) accepts(t *testing.T, baseName string) {
	t.Helper()

	if err := os.Remove(filepath.Join(f.dir, "refused", baseName)); err != nil {
		t.Fatalf("letting the fake ffprobe answer %s again: %v", baseName, err)
	}
}

// afterProbing makes the fake run a shell script when it is asked about one
// file, after it has logged its argv and before it answers.
//
// It is the hook a scenario needs to reproduce a mount changing under a scan.
// The walk has classified every file by then, this file's probe is in flight and
// holding one of the probe pool's slots, and the script substitutes something
// else for a file the pass has not reached yet — which is the race the walk and
// the probe are two separate passes over.
//
// What makes the ordering deterministic rather than likely is that the caller
// asks the mount which file the walk will reach first and hooks that one, rather
// than assuming a name decides it: see walkOrder in substitution_unix_test.go,
// the only caller.
//
// Keyed on the base name for the same reason refuses is, and with the same
// consequence: a scenario using it gives the file a name no sibling shares.
func (f *fakeFFprobe) afterProbing(t *testing.T, baseName, script string) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "after", baseName), []byte(script))
}

// dawdles makes every probe sleep for the given whole number of seconds, which
// is how a scenario keeps a run going long enough to observe it.
func (f *fakeFFprobe) dawdles(t *testing.T, seconds int) {
	t.Helper()

	writeFile(t, filepath.Join(f.dir, "delay"), []byte(fmt.Sprintf("%d", seconds)))
}

// probes returns the base names the fake was asked about, in the order it
// recorded them, and nil when it never ran.
//
// Base names rather than the absolute paths this used to return: #95 took the
// path out of ffprobe's argv, so what the fake records is what it read out of
// the file itself. Every caller either counts the lines or takes the base name
// of each, so the two forms are interchangeable for all of them.
//
// This is the instrument behind the claim that a rescan of an untouched library
// is nearly free: the file does not exist until the first probe, and its length
// is the number of times ffprobe has been forked since the scanner was built.
func (f *fakeFFprobe) probes(t *testing.T) []string {
	t.Helper()

	raw, err := os.ReadFile(f.argvLog)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("reading the fake ffprobe's log: %v", err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// probesAfter returns the names the fake was asked about since a scenario took
// the earlier log, which is how a rescan's probes are told apart from the first
// scan's.
func probesAfter(t *testing.T, fake *fakeFFprobe, earlier []string) []string {
	t.Helper()

	all := fake.probes(t)
	if len(all) < len(earlier) {
		t.Fatalf("the fake ffprobe's log went from %d lines to %d; it only ever grows",
			len(earlier), len(all))
	}
	return all[len(earlier):]
}

// probedNames returns the base names the fake was asked about, sorted, so that
// a scenario can say which files were probed without depending on the order two
// concurrent workers happened to finish in.
//
// The Base call below is a no-op on what probes now returns and is kept for
// what it says: a scenario reading this wants names, and nothing here should
// depend on the log's own form.
func (f *fakeFFprobe) probedNames(t *testing.T) []string {
	t.Helper()

	var names []string
	for _, path := range f.probes(t) {
		names = append(names, filepath.Base(path))
	}
	slices.Sort(names)
	return names
}

// newScanner builds a Scanner over an index and a fake ffprobe, and shuts it
// down when the test ends.
//
// The shutdown is registered here rather than deferred by the caller for the
// usual reason, and it matters more than usual: a run still writing into an
// index handle that has gone away is the one failure this package can cause
// outside itself. openIndex registered its Close first, and cleanups run in
// reverse, so this one runs before it — the same ordering cmd/mediaserver
// declares.
func newScanner(t *testing.T, db *storage.DB, fake *fakeFFprobe) *scanner.Scanner {
	t.Helper()

	return scannerFor(t, db, fake.prober(t))
}

// scannerFor builds a Scanner over an index and a prober the scenario
// configured itself, and shuts it down when the test ends.
func scannerFor(t *testing.T, db *storage.DB, prober *media.Prober) *scanner.Scanner {
	t.Helper()

	return scannerWith(t, db, prober, storagetest.DiscardLogger())
}

// recordingScanner builds a Scanner over an index and a fake ffprobe whose log
// the scenario can read back, and shuts it down when the test ends.
//
// Every other constructor here discards the log, because what a scan did is
// visible in the index. This one exists for the exceptions logRecorder lists —
// the warning written before a root that walked to nothing loses its rows,
// say, which once they have gone is the only record they were ever there.
// recordingScannerFrom is the same for a scenario that needs Options of its
// own.
func recordingScanner(t *testing.T, db *storage.DB, fake *fakeFFprobe) (*scanner.Scanner, *logRecorder) {
	t.Helper()

	return recordingScannerFrom(t, scanner.Options{
		DB:         db,
		Prober:     fake.prober(t),
		Extensions: indexedExtensions,
	})
}

// recordingScannerFrom is recordingScanner for a scenario that assembles its
// own Options — a configured numbering override, say — and still wants the log
// back. Whatever opts.Logger held is replaced by the recorder, at debug level so
// that nothing the scan writes is filtered out before a scenario can look.
func recordingScannerFrom(t *testing.T, opts scanner.Options) (*scanner.Scanner, *logRecorder) {
	t.Helper()

	recorder := &logRecorder{}
	opts.Logger = slog.New(slog.NewJSONHandler(recorder, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return scannerFrom(t, opts), recorder
}

// scannerWith builds a Scanner over an index, a prober and a logger the
// scenario chose, and shuts it down when the test ends.
func scannerWith(t *testing.T, db *storage.DB, prober *media.Prober, logger *slog.Logger) *scanner.Scanner {
	t.Helper()

	return scannerFrom(t, scanner.Options{
		DB:         db,
		Prober:     prober,
		Extensions: indexedExtensions,
		Logger:     logger,
	})
}

// testImageIDKey is the key scannerFrom defaults Options.ImageIDKey to when a
// scenario leaves it unset. Fixed and shared, because almost every scenario in
// this package is about something other than the key itself; a scenario that
// is about the key sets its own. Hashed to sha256.Size bytes because that is
// the only length library.ImageID accepts.
var testImageIDKey = func() []byte {
	key := sha256.Sum256([]byte("a fixed key these scenarios all sign with"))
	return key[:]
}()

// indexedRootPaths is what scannerFrom defaults Options.Roots to when a scenario
// leaves it nil, and what scannerWithConcurrency always passes: the path of
// every library row the index holds at the moment the Scanner is built.
//
// That mirrors production, where cmd/mediaserver hands scanner.New the same
// roots it has just given LibraryRepo.Sync, and internal/streaming's
// newStreamer defaults its own Roots the same way. It is also why a scenario
// seeds its roots before it builds its scanner: a row synced afterwards is one
// this Scanner was never configured with, and is skipped exactly as a
// de-configured one is (#349).
//
// Only nil is defaulted. A scenario that wants a Scanner trusting no root at all
// passes []string{} rather than nil, which scannerFrom leaves untouched — and the
// result here is never nil either, so an index holding no rows yet defaults to
// that same empty set rather than to something a later default could refill.
func indexedRootPaths(t *testing.T, db *storage.DB) []string {
	t.Helper()

	indexed, err := db.Libraries().List(t.Context())
	if err != nil {
		t.Fatalf("listing the indexed library roots for the default Roots: %v", err)
	}
	paths := make([]string, 0, len(indexed))
	for _, root := range indexed {
		paths = append(paths, root.Path)
	}
	return paths
}

// scannerFrom builds a Scanner from options a scenario assembled itself, and
// shuts it down when the test ends.
//
// Every constructor in this file reaches scanner.New through it, so the
// shutdown newScanner describes is registered for every scenario alike;
// substitution_unix_test.go's scannerWithConcurrency is the one helper that
// calls New itself, and registers the same shutdown on its own.
//
// thumbnail_test.go is why it takes whole Options rather than the three values
// scannerWith does: a Scanner that generates thumbnails needs two more fields
// set, and they belong to the scenarios that are about them.
//
// A nil Roots is filled in from indexedRootPaths; see there for what that
// trusts. Because the default is taken once, here, a scenario that seeds a
// root after building its Scanner would scan nothing and pass every "nothing
// changed" assertion vacuously — so the test fails at cleanup if the index
// gained a root the default never saw.
func scannerFrom(t *testing.T, opts scanner.Options) *scanner.Scanner {
	t.Helper()

	if opts.ImageIDKey == nil {
		opts.ImageIDKey = testImageIDKey
	}
	if opts.Roots == nil && opts.DB != nil {
		opts.Roots = indexedRootPaths(t, opts.DB)
		defaulted, db := opts.Roots, opts.DB
		t.Cleanup(func() {
			// Registered before the shutdown below and so run after it: the
			// last scan has finished, and the index, opened before this
			// helper was called, is not closed until later still. Not
			// t.Context(), for the reason the shutdown gives: it is already
			// cancelled by the time cleanups run.
			indexed, err := db.Libraries().List(context.Background())
			if err != nil {
				t.Errorf("listing the indexed library roots after the scenario: %v", err)
				return
			}
			for _, root := range indexed {
				if path := root.Path; !slices.Contains(defaulted, path) {
					t.Errorf("the root %q was indexed after scannerFrom defaulted Roots, so this "+
						"Scanner never trusted it; seed roots before building the Scanner, or "+
						"pass Roots explicitly", path)
				}
			}
		})
	}
	s, err := scanner.New(opts)
	if err != nil {
		t.Fatalf("scanner.New() = %v, want a Scanner", err)
	}
	t.Cleanup(func() {
		// Not t.Context(): that one is cancelled just before the cleanups run,
		// and Shutdown would then return without waiting for the run it just
		// cancelled — which is the case this call exists to prevent.
		ctx, cancel := context.WithTimeout(context.Background(), scanDeadline)
		defer cancel()

		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("shutting the scanner down: %v", err)
		}
	})
	return s
}

// runScan starts a scan and waits for it to finish.
//
// Start is asynchronous by design — it admits the run, launches it and returns
// the 202 the contract specifies — so every scenario that wants to assert on
// what a scan did has to wait for one. Polling Status is how a client waits
// too, which makes this the same loop the web app will run.
func runScan(t *testing.T, s *scanner.Scanner, req scanner.Request) scanner.Status {
	t.Helper()

	if _, err := s.Start(t.Context(), req); err != nil {
		t.Fatalf("Start() = %v, want the scan admitted", err)
	}
	return awaitScan(t, s)
}

// awaitScan polls Status until the run in flight leaves the running state, and
// fails with what it last saw if it never does.
func awaitScan(t *testing.T, s *scanner.Scanner) scanner.Status {
	t.Helper()

	deadline := time.Now().Add(scanDeadline)
	for {
		status := s.Status()
		if status.State != scanner.StateRunning {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("the scan was still running after %s, last state %q with counters %+v — "+
				"a scan that never finishes leaves the household's library frozen at whatever "+
				"the last completed run indexed", scanDeadline, status.State, status.Counts)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// counts are the five totals a run reports, in a shape a scenario can write out
// in one line.
type counts struct {
	// seen is FilesSeen: every file with an indexed extension the walk found.
	seen int
	// added is FilesAdded.
	added int
	// updated is FilesUpdated.
	updated int
	// removed is FilesRemoved.
	removed int
	// unmatched is Unmatched.
	unmatched int
}

// checkCounts compares a run's counters against an expectation field by field,
// reporting each disagreement separately so that one wrong total does not hide
// the rest.
func checkCounts(t *testing.T, got *scanner.Counts, want counts) {
	t.Helper()

	if got == nil {
		t.Fatalf("Status.Counts = nil, want %+v — absent means no run has happened, which is "+
			"not the same as a run that counted nothing", want)
	}
	if got.FilesSeen != want.seen {
		t.Errorf("Counts.FilesSeen = %d, want %d — this is what tells the household the scan "+
			"looked at the whole library rather than half of it", got.FilesSeen, want.seen)
	}
	if got.FilesAdded != want.added {
		t.Errorf("Counts.FilesAdded = %d, want %d — a wrong count here is a scan report that "+
			"disagrees with what the library page shows", got.FilesAdded, want.added)
	}
	if got.FilesUpdated != want.updated {
		t.Errorf("Counts.FilesUpdated = %d, want %d — an update counted for a file nobody "+
			"touched means the scan re-probed the whole mount for nothing", got.FilesUpdated, want.updated)
	}
	if got.FilesRemoved != want.removed {
		t.Errorf("Counts.FilesRemoved = %d, want %d — a removal counted in error is a title "+
			"that has just disappeared from the household's library", got.FilesRemoved, want.removed)
	}
	if got.Unmatched != want.unmatched {
		t.Errorf("Counts.Unmatched = %d, want %d — this is the number a household checks to "+
			"find out what the scan could not place", got.Unmatched, want.unmatched)
	}
}

// unmatchedFor reads back one root's report entries, which is where a scan
// records everything it could not index.
func unmatchedFor(t *testing.T, db *storage.DB, libraryID string) []library.UnmatchedFile {
	t.Helper()

	listed, err := db.UnmatchedFiles().ListByLibrary(t.Context(), libraryID)
	if err != nil {
		t.Fatalf("listing the unmatched files of %q: %v", libraryID, err)
	}
	return listed
}

// unmatchedPairs renders report entries as sorted "path: reason" lines, which
// is the shape a scenario compares two runs' whole sets in.
//
// Sorted here rather than relied on from the query, because ListByLibrary
// orders by the time the scan saw the file first and only then by path — a
// tie every row of one run shares, but not one worth resting a comparison on.
// Rendering the pair rather than the path alone is what makes a row that kept
// its place and changed its reason a failure rather than a match.
func unmatchedPairs(rows []library.UnmatchedFile) []string {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, fmt.Sprintf("%s: %s", row.Path, row.Reason))
	}
	slices.Sort(lines)
	return lines
}

// reportPaths is the paths a report's unmatched list names, in the order it
// names them.
func reportPaths(entries []library.UnmatchedFile) []string {
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths
}

// mediaFileAt reads back the row for one path under a root, failing the test
// when the index does not hold it.
func mediaFileAt(t *testing.T, db *storage.DB, libraryID, relPath string) library.MediaFile {
	t.Helper()

	file, err := storagetest.MediaFileByLocation(t.Context(), db, libraryID, relPath)
	if err != nil {
		t.Fatalf("reading the indexed file %q: %v", relPath, err)
	}
	return file
}

// tombstonedFile reads back the row for one identifier and fails the test
// unless it is there and carries a deleted_at.
//
// Since issue #98 a scan that stops finding a file does not delete its row: it
// sets deleted_at, so the identifier — and every progress row joinable through
// the title that plays from it — survives a mount being offline. "The file is
// gone" is therefore no longer ErrNotFound from MediaFiles().Get, which stays
// deliberately unfiltered because the scanner itself has to see a tombstoned
// row to resurrect or re-tombstone it. This is what the scenarios that used to
// assert ErrNotFound assert instead, and it is strictly the stronger claim:
// ErrNotFound would also be satisfied by a row nothing ever wrote.
func tombstonedFile(t *testing.T, db *storage.DB, id string) library.MediaFile {
	t.Helper()

	file, err := db.MediaFiles().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("MediaFiles().Get(%q) = %v, want the row still there: a vanished file is "+
			"tombstoned, never deleted, so that a later scan can resurrect it", id, err)
	}
	if file.DeletedAt == nil {
		t.Fatalf("MediaFile{%s}.DeletedAt is nil, want the instant the scan stopped finding "+
			"%q — an unmarked row keeps its title in every listing", id, file.RelativePath)
	}
	return file
}

// liveFile reads back the row for one path under a root and fails the test
// unless it is there with a nil DeletedAt — the counterpart to tombstonedFile
// for a path a scan has just confirmed, or resurrected.
func liveFile(t *testing.T, db *storage.DB, libraryID, relPath string) library.MediaFile {
	t.Helper()

	file := mediaFileAt(t, db, libraryID, relPath)
	if file.DeletedAt != nil {
		t.Fatalf("MediaFile{%s}.DeletedAt = %v for %q, want nil — a row the walk saw this run "+
			"must not still be marked gone", file.ID, file.DeletedAt, relPath)
	}
	return file
}

// liveFileID is liveFile keyed on the identifier rather than the path, for a
// scenario holding a row from an earlier scan and asserting that this one left
// it alone.
//
// The DeletedAt check is what carries the claim since #98. "The row survives"
// used to be MediaFiles().Get answering at all, because a row the removal pass
// touched was deleted outright; a tombstone leaves it answering either way, so
// a bare Get would now pass for a row the pass wrongly marked gone.
func liveFileID(t *testing.T, db *storage.DB, id string) library.MediaFile {
	t.Helper()

	file, err := db.MediaFiles().Get(t.Context(), id)
	if err != nil {
		t.Fatalf("MediaFiles().Get(%q) = %v, want the row still there", id, err)
	}
	if file.DeletedAt != nil {
		t.Fatalf("MediaFile{%s}.DeletedAt = %v for %q, want nil — the row was marked gone by a "+
			"pass that had no grounds to conclude anything about it", id, file.DeletedAt,
			file.RelativePath)
	}
	return file
}

// moviesUnder reads back a root's films, ordered by title — either type of
// root can hold them since #601.
func moviesUnder(t *testing.T, db *storage.DB, libraryID string) []library.Movie {
	t.Helper()

	movies, err := db.Movies().List(t.Context(), libraryID)
	if err != nil {
		t.Fatalf("listing the films under %q: %v", libraryID, err)
	}
	return movies
}

// seriesUnder reads back a root's series, ordered by title — either type of
// root can hold them since #601.
func seriesUnder(t *testing.T, db *storage.DB, libraryID string) []library.Series {
	t.Helper()

	all, err := db.Series().List(t.Context(), libraryID)
	if err != nil {
		t.Fatalf("listing the series under %q: %v", libraryID, err)
	}
	return all
}

// seasonsOf reads back one series' seasons, ordered by number.
func seasonsOf(t *testing.T, db *storage.DB, seriesID string) []library.Season {
	t.Helper()

	seasons, err := db.Seasons().ListBySeries(t.Context(), seriesID)
	if err != nil {
		t.Fatalf("listing the seasons of %q: %v", seriesID, err)
	}
	return seasons
}

// episodesOf reads back one series' episodes, ordered by season and then by
// resolved episode number.
func episodesOf(t *testing.T, db *storage.DB, seriesID string) []library.Episode {
	t.Helper()

	episodes, err := db.Episodes().ListBySeries(t.Context(), seriesID)
	if err != nil {
		t.Fatalf("listing the episodes of %q: %v", seriesID, err)
	}
	return episodes
}

// seriesNamed returns the one series under a root whose folder name matches,
// failing the test when the index does not hold it.
func seriesNamed(t *testing.T, db *storage.DB, libraryID, folderName string) library.Series {
	t.Helper()

	for _, series := range seriesUnder(t, db, libraryID) {
		if series.FolderName == folderName {
			return series
		}
	}
	t.Fatalf("the index holds no series in the folder %q", folderName)
	return library.Series{}
}

// show renders an optional value for a failure message.
func show[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%v", *p)
}

// equal reports whether two optional values agree, counting nil as a value: the
// difference between "the probe found nothing" and "the probe found zero" is
// what these fields exist to carry.
func equal[T comparable](got, want *T) bool {
	switch {
	case got == nil && want == nil:
		return true
	case got == nil || want == nil:
		return false
	}
	return *got == *want
}

// sameSeasonRow reports whether a season row reads back as the one a previous
// scan left, judged on its ID, Number, FolderName, NumberingMode, EpisodeCount
// and UpdatedAt — compared in one place so a scenario that holds a season still
// (#426) cannot check fewer of them than another. SeriesID, Title and AddedAt
// are not compared; a caller that needs them asserts them itself. UpdatedAt
// goes through Equal rather than ==, which would also compare the time.Time's
// location and monotonic reading.
func sameSeasonRow(got, want library.Season) bool {
	return got.ID == want.ID && got.Number == want.Number && got.FolderName == want.FolderName &&
		got.NumberingMode == want.NumberingMode && got.EpisodeCount == want.EpisodeCount &&
		got.UpdatedAt.Equal(want.UpdatedAt)
}

// sameEpisodeRow is sameSeasonRow for an episode row: its ID, its place in the
// season, the file it plays, its title and UpdatedAt. AbsoluteNumber is
// compared by value, with nil on both sides a match. SeriesID,
// DurationSeconds, ImageID and AddedAt are not compared; a caller that needs
// them asserts them itself.
func sameEpisodeRow(got, want library.Episode) bool {
	return got.ID == want.ID && got.MediaFileID == want.MediaFileID &&
		got.SeasonID == want.SeasonID && got.SeasonNumber == want.SeasonNumber &&
		got.EpisodeNumber == want.EpisodeNumber && equal(got.AbsoluteNumber, want.AbsoluteNumber) &&
		got.Title == want.Title && got.UpdatedAt.Equal(want.UpdatedAt)
}

// TestNew checks how a Scanner is built and what it reports before and without
// a usable ffprobe. See the file header for the scenario list.
func TestNew(t *testing.T) {
	t.Parallel()

	t.Run("a scanner that has not run reports the contract's idle state", func(t *testing.T) {
		// Attributes checked: Status.State, Status.Counts, Status.StartedAt,
		// Status.FinishedAt, Status.CurrentLibraryID, Status.Report and
		// Status.Error.
		t.Parallel()

		// Scan state is deliberately not persisted, so this is also the state a
		// restarted server reports — which is exactly what the contract defines
		// idle to mean. The absent counters are the load-bearing half: absent
		// means "no run to count", which a client renders differently from a run
		// whose totals were all zero.
		status := newScanner(t, openIndex(t), newFFprobe(t)).Status()

		if status.State != scanner.StateIdle {
			t.Errorf("Status.State = %q, want %q — a fresh server claiming to have scanned "+
				"would show the household a report it never produced", status.State, scanner.StateIdle)
		}
		if status.Counts != nil {
			t.Errorf("Status.Counts = %+v, want nil — the contract omits all five counters "+
				"until a run has produced them", status.Counts)
		}
		if status.StartedAt != nil || status.FinishedAt != nil {
			t.Errorf("Status has StartedAt %v and FinishedAt %v, want both absent",
				status.StartedAt, status.FinishedAt)
		}
		if status.CurrentLibraryID != nil {
			t.Errorf("Status.CurrentLibraryID = %v, want nil while nothing is being walked",
				status.CurrentLibraryID)
		}
		if status.Report != nil {
			t.Errorf("Status.Report = %+v, want nil before any run", status.Report)
		}
		if status.Error != "" {
			t.Errorf("Status.Error = %q, want empty", status.Error)
		}
	})

	t.Run("New refuses what it cannot work without", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)

		tests := []struct {
			name string
			opts scanner.Options
			want string
		}{
			{
				name: "no index, which would panic on the first query rather than at startup",
				opts: scanner.Options{Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions},
				want: "index",
			},
			{
				name: "no logger, which would silence everything a scan could not do",
				opts: scanner.Options{DB: db, Extensions: indexedExtensions},
				want: "logger",
			},
			{
				name: "no extensions, which would report a whole library as unmatched",
				opts: scanner.Options{DB: db, Logger: storagetest.DiscardLogger()},
				want: "extension",
			},
			{
				// ADR 0010: a Scanner minting thumbnail ids under a zero-value key
				// would mint ids anyone could reproduce. library.ImageID refuses
				// such a key itself (#355), and New asks it rather than repeating
				// the rule, so a key it would refuse fails here at startup instead
				// of at the first scan. Required even with no Thumbnailer — see
				// Options.ImageIDKey's own doc for why.
				name: "no image-id key, which would make every thumbnail id reproducible",
				opts: scanner.Options{
					DB: db, Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions,
				},
				want: "image-id key",
			},
			{
				// The empty non-nil slice is the same failure as nil by a
				// different route: the key's length is what is tested, not a nil
				// comparison.
				name: "an empty, non-nil image-id key",
				opts: scanner.Options{
					DB: db, Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions,
					ImageIDKey: []byte{},
				},
				want: "image-id key",
			},
			{
				// #355: a non-empty key that is not what DeriveImageIDKey returns —
				// the raw configured secret wired in by mistake — is refused too,
				// because library.ImageID would refuse it at every file.
				name: "an image-id key that is not what DeriveImageIDKey returns",
				opts: scanner.Options{
					DB: db, Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions,
					ImageIDKey: []byte("a fixed key these scenarios all sign with"),
				},
				want: "image-id key",
			},
			{
				// #307: config.Validate's own check of the same rule
				// (library.NumberingMode.Overridable) is one layer away from here,
				// and does not run for an Options built directly rather than
				// through config.Load. Left unchecked, this
				// series-wide mode would reach naming.ParseSeries and then the
				// numbering_mode CHECK constraint instead of failing here.
				name: "a series-wide numbering override outside season-relative/absolute",
				opts: scanner.Options{
					DB: db, Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions,
					ImageIDKey: testImageIDKey,
					NumberingOverrides: map[string]map[string]naming.Override{
						"Serien": {"Firefly": {Series: "bogus"}},
					},
				},
				want: "bogus",
			},
			{
				// Same as above, for a per-season entry rather than the series-wide
				// default — the two are checked separately in
				// validateNumberingOverrides and each needs its own case.
				name: "a per-season numbering override outside season-relative/absolute",
				opts: scanner.Options{
					DB: db, Logger: storagetest.DiscardLogger(), Extensions: indexedExtensions,
					ImageIDKey: testImageIDKey,
					NumberingOverrides: map[string]map[string]naming.Override{
						"Serien": {"Firefly": {Seasons: map[int]library.NumberingMode{1: "bogus"}}},
					},
				},
				want: "bogus",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error and its message, and that
				// no Scanner came back with it.
				t.Parallel()

				s, err := scanner.New(tc.opts)
				if err == nil {
					t.Fatal("New() = nil, want an error — a Scanner missing one of its " +
						"requirements fails at the first scan instead, by which time the " +
						"household has already pressed the button")
				}
				if s != nil {
					t.Error("New() returned a Scanner alongside the error")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("New() = %v, want the message to mention %q so that an operator "+
						"can see which option was missing", err, tc.want)
				}
			})
		}
	})

	t.Run("a deployment with no ffprobe fails every scan and changes nothing", func(t *testing.T) {
		// Attributes checked: the error from New, Status.State, Status.Error,
		// Status.Report, the five counters, and the media_file and movie rows an
		// earlier scan wrote.
		t.Parallel()

		// The add-on supervisor restarts a container that exits, so cmd/mediaserver
		// warns about a missing ffmpeg rather than refusing to start — which would
		// turn a broken image into a restart loop and take an already-indexed
		// library away from a household that can still watch it. This is the other
		// half of that decision: the server runs, the library stays serveable, and
		// the scan says why it cannot run.
		db := openIndex(t)
		fake := newFFprobe(t)
		root := writeTree(t, "Der Schuh des Manitu (2001).mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		if completed := runScan(t, newScanner(t, db, fake), scanner.Request{}); completed.State != scanner.StateCompleted {
			t.Fatalf("the first scan ended %q (%s), want it to index the library the second "+
				"one must leave alone", completed.State, completed.Error)
		}
		indexed := mediaFileAt(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4")

		withoutProbe, err := scanner.New(scanner.Options{
			DB: db, Extensions: indexedExtensions, Logger: storagetest.DiscardLogger(),
			ImageIDKey: testImageIDKey,
		})
		if err != nil {
			t.Fatalf("New() with no Prober = %v, want a Scanner: a deployment without ffprobe "+
				"still has to serve what it already indexed", err)
		}
		t.Cleanup(func() {
			// Not t.Context(), for the reason scannerFrom's shutdown gives: it
			// is already cancelled by the time cleanups run.
			ctx, cancel := context.WithTimeout(context.Background(), scanDeadline)
			defer cancel()

			if err := withoutProbe.Shutdown(ctx); err != nil {
				t.Errorf("shutting the scanner down: %v", err)
			}
		})

		status := runScan(t, withoutProbe, scanner.Request{})
		if status.State != scanner.StateFailed {
			t.Errorf("Status.State = %q, want %q", status.State, scanner.StateFailed)
		}
		if got, want := status.Error, "ffprobe is not installed on the server"; got != want {
			t.Errorf("Status.Error = %q, want %q — an operator reading this has to be able to "+
				"tell a missing package from a library full of broken files", got, want)
		}
		if strings.Contains(status.Error, "scanner:") {
			t.Errorf("Status.Error = %q, want a sentence rather than a package-prefixed "+
				"diagnostic: the contract serves this string to clients", status.Error)
		}
		if status.Report != nil {
			t.Errorf("Status.Report = %+v, want nil for a run that walked nothing", status.Report)
		}
		checkCounts(t, status.Counts, counts{})

		// Refused before anything is walked, so the previous scan's work is
		// untouched: filling the report with one entry per file, all saying the
		// same thing about the machine, would be the alternative.
		if after := mediaFileAt(t, db, roots[0].ID, "Der Schuh des Manitu (2001).mp4"); after.ID != indexed.ID {
			t.Errorf("the indexed file is now %q, was %q — a scan that cannot run must not "+
				"disturb the index it cannot rebuild", after.ID, indexed.ID)
		}
		if films := moviesUnder(t, db, roots[0].ID); len(films) != 1 {
			t.Errorf("the library holds %d films after a scan with no ffprobe, want the one "+
				"the earlier scan indexed", len(films))
		}
		if probes := fake.probes(t); len(probes) != 1 {
			t.Errorf("ffprobe was run %d times, want the one probe of the first scan — the "+
				"second scanner has no ffprobe to run at all", len(probes))
		}
	})

	t.Run("a scanner built with no Roots trusts no library", func(t *testing.T) {
		// Attributes checked: Status.State and Status.Error, Report.Libraries,
		// the five counters, the number of probes, the media_file rows under the
		// indexed root, and the error from a request naming that root.
		t.Parallel()

		// Built through scanner.New directly rather than scannerFrom, which would
		// fill Roots in from the index and so hide the very default this is about.
		// A row in the index is not a root this boot was configured with —
		// LibraryRepo.Sync never deletes one (#349) — so a Scanner told of no
		// roots walks none, rather than falling back to everything it can list.
		db := openIndex(t)
		fake := newFFprobe(t)
		root := writeTree(t, "Casablanca.mp4")
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: root})

		s, err := scanner.New(scanner.Options{
			DB: db, Prober: fake.prober(t), Extensions: indexedExtensions,
			Logger: storagetest.DiscardLogger(), ImageIDKey: testImageIDKey,
		})
		if err != nil {
			t.Fatalf("New() with no Roots = %v, want a Scanner: an empty set of configured roots "+
				"is a deployment with nothing to scan, not a programming fault", err)
		}
		t.Cleanup(func() {
			// Not t.Context(), for the reason scannerFrom's shutdown gives: it
			// is already cancelled by the time cleanups run.
			ctx, cancel := context.WithTimeout(context.Background(), scanDeadline)
			defer cancel()

			if err := s.Shutdown(ctx); err != nil {
				t.Errorf("shutting the scanner down: %v", err)
			}
		})

		status := runScan(t, s, scanner.Request{})
		if status.State != scanner.StateCompleted || status.Error != "" {
			t.Fatalf("Status.State = %q (%q), want %q with no error — nothing configured is "+
				"nothing to scan, and that is not a failure", status.State, status.Error,
				scanner.StateCompleted)
		}
		if status.Report == nil {
			t.Fatal("Status.Report = nil after a completed scan")
		}
		if len(status.Report.Libraries) != 0 {
			t.Errorf("Report.Libraries = %+v, want none — the indexed root was never configured "+
				"on this Scanner", status.Report.Libraries)
		}
		checkCounts(t, status.Counts, counts{})
		if probes := fake.probes(t); len(probes) != 0 {
			t.Errorf("ffprobe was asked about %v, want nothing walked at all", probes)
		}
		indexed, err := db.MediaFiles().ListByLibrary(t.Context(), roots[0].ID)
		if err != nil {
			t.Fatalf("listing the files under the unconfigured root: %v", err)
		}
		if len(indexed) != 0 {
			t.Errorf("the unconfigured root holds %v, want nothing indexed", indexed)
		}

		if _, err := s.Start(t.Context(), scanner.Request{LibraryIDs: []string{roots[0].ID}}); !errors.Is(err, scanner.ErrNoSuchLibrary) {
			t.Errorf("Start() naming the unconfigured root = %v, want ErrNoSuchLibrary — a root "+
				"this boot was not configured with is one the server does not have", err)
		}
	})
}

// TestSameSeasonRow proves sameSeasonRow compares every field it claims to and
// none it claims to leave out. It is a test of a test helper, as
// TestSkipFloodNameGuardsItsOwnPaddingWidth is, because the #426 scenarios
// lean on it: a field it silently stopped comparing would let a rewritten
// season row through every one of them. See the file header for the scenario
// list.
func TestSameSeasonRow(t *testing.T) {
	t.Parallel()

	// One instant, and the same instant as another location reads it back —
	// the case == would get wrong and Equal must not.
	updated := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	title := "Die Reise"
	// base is a season row with every field set, so that zeroing or changing
	// any one of them is a difference the predicate can see.
	base := library.Season{
		ID:            "season-1",
		SeriesID:      "series-1",
		Number:        1,
		FolderName:    "Staffel 01",
		Title:         &title,
		NumberingMode: library.NumberingAbsolute,
		EpisodeCount:  2,
		AddedAt:       updated.Add(-time.Hour),
		UpdatedAt:     updated,
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// mutate changes the copy of base handed to the predicate as got.
		mutate func(*library.Season)
		// want is what sameSeasonRow(got, base) must report.
		want bool
	}{
		{"an identical row matches", func(*library.Season) {}, true},
		{"another ID does not match", func(s *library.Season) { s.ID = "season-2" }, false},
		{"another Number does not match", func(s *library.Season) { s.Number = 2 }, false},
		{"another FolderName does not match", func(s *library.Season) { s.FolderName = "Season 01" }, false},
		{"another NumberingMode does not match", func(s *library.Season) { s.NumberingMode = library.NumberingSeasonRelative }, false},
		{"another EpisodeCount does not match", func(s *library.Season) { s.EpisodeCount = 3 }, false},
		{"a later UpdatedAt does not match", func(s *library.Season) { s.UpdatedAt = updated.Add(time.Second) }, false},
		{"UpdatedAt in another location still matches", func(s *library.Season) { s.UpdatedAt = updated.In(time.FixedZone("CET", 3600)) }, true},
		{"another SeriesID is not compared", func(s *library.Season) { s.SeriesID = "series-2" }, true},
		{"a missing Title is not compared", func(s *library.Season) { s.Title = nil }, true},
		{"another AddedAt is not compared", func(s *library.Season) { s.AddedAt = updated.Add(-2 * time.Hour) }, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: sameSeasonRow's verdict for base against a copy
			// differing in the one field the subtest names.
			t.Parallel()

			got := base
			tc.mutate(&got)
			if verdict := sameSeasonRow(got, base); verdict != tc.want {
				t.Errorf("sameSeasonRow(%+v, %+v) = %t, want %t", got, base, verdict, tc.want)
			}
		})
	}
}

// TestSameEpisodeRow is TestSameSeasonRow for sameEpisodeRow, with the
// optional AbsoluteNumber compared by value rather than by pointer. See the
// file header for the scenario list.
func TestSameEpisodeRow(t *testing.T) {
	t.Parallel()

	updated := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	absolute, duration, image := 2, 3600.0, "image-1"
	// base is an episode row with every field set, optional ones included, so
	// that clearing or changing any one of them is a difference the predicate
	// can see.
	base := library.Episode{
		ID:              "episode-1",
		SeriesID:        "series-1",
		SeasonID:        "season-1",
		MediaFileID:     "file-1",
		SeasonNumber:    2,
		EpisodeNumber:   1,
		AbsoluteNumber:  &absolute,
		Title:           "Lügen",
		DurationSeconds: &duration,
		ImageID:         &image,
		AddedAt:         updated.Add(-time.Hour),
		UpdatedAt:       updated,
	}

	tests := []struct {
		// name is the subtest name.
		name string
		// mutate changes the copy of base handed to the predicate as got.
		mutate func(*library.Episode)
		// want is what sameEpisodeRow(got, base) must report.
		want bool
	}{
		{"an identical row matches", func(*library.Episode) {}, true},
		{"another ID does not match", func(e *library.Episode) { e.ID = "episode-2" }, false},
		{"another MediaFileID does not match", func(e *library.Episode) { e.MediaFileID = "file-2" }, false},
		{"another SeasonID does not match", func(e *library.Episode) { e.SeasonID = "season-2" }, false},
		{"another SeasonNumber does not match", func(e *library.Episode) { e.SeasonNumber = 1 }, false},
		{"another EpisodeNumber does not match", func(e *library.Episode) { e.EpisodeNumber = 2 }, false},
		{"a cleared AbsoluteNumber does not match", func(e *library.Episode) { e.AbsoluteNumber = nil }, false},
		{"another AbsoluteNumber does not match", func(e *library.Episode) { other := 3; e.AbsoluteNumber = &other }, false},
		{"the same AbsoluteNumber behind another pointer matches", func(e *library.Episode) { same := absolute; e.AbsoluteNumber = &same }, true},
		{"another Title does not match", func(e *library.Episode) { e.Title = "Lügen -" }, false},
		{"a later UpdatedAt does not match", func(e *library.Episode) { e.UpdatedAt = updated.Add(time.Second) }, false},
		{"UpdatedAt in another location still matches", func(e *library.Episode) { e.UpdatedAt = updated.In(time.FixedZone("CET", 3600)) }, true},
		{"another SeriesID is not compared", func(e *library.Episode) { e.SeriesID = "series-2" }, true},
		{"a missing DurationSeconds is not compared", func(e *library.Episode) { e.DurationSeconds = nil }, true},
		{"a missing ImageID is not compared", func(e *library.Episode) { e.ImageID = nil }, true},
		{"another AddedAt is not compared", func(e *library.Episode) { e.AddedAt = updated.Add(-2 * time.Hour) }, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: sameEpisodeRow's verdict for base against a
			// copy differing in the one field the subtest names.
			t.Parallel()

			got := base
			tc.mutate(&got)
			if verdict := sameEpisodeRow(got, base); verdict != tc.want {
				t.Errorf("sameEpisodeRow(%+v, %+v) = %t, want %t", got, base, verdict, tc.want)
			}
		})
	}

	// base set AbsoluteNumber, so the table never reaches the case where both
	// rows leave it unset — the season-relative episode every non-absolute
	// season holds, and the one equal's nil-against-nil branch exists for.
	t.Run("an AbsoluteNumber unset on both rows matches", func(t *testing.T) {
		// Attributes checked: sameEpisodeRow's verdict for two rows that both
		// leave AbsoluteNumber nil.
		t.Parallel()

		want := base
		want.AbsoluteNumber = nil
		got := want
		if !sameEpisodeRow(got, want) {
			t.Errorf("sameEpisodeRow(%+v, %+v) = false, want true", got, want)
		}
	})
}
