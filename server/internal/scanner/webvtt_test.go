// Tests for the WebVTT a scan caches for every text subtitle track (issue
// #607, ADR 0019): the embedded tracks the probe listed and the sidecar files
// the discovery pass recorded, converted once, named by their content, written
// to the subtitle cache, and — above all — the ffmpeg a rescan of an untouched
// library does not fork.
//
// The shape is thumbnail_test.go's. A fake ffmpeg stands in for the converter,
// records one line per invocation and prints a WebVTT body that names the
// input it was given, so distinct inputs land under distinct names and a
// rescan that converts nothing is a log that gained no lines. The subtitle
// cache is a real directory in a t.TempDir() whose entries, bytes and modes are
// asserted on. Which input an invocation was about, the fake reads out of the
// descriptor: a media fixture's own name field at fixtureNameOffset, or a
// sidecar's first cue, which srtNamed puts the file's name in.
//
// Neither binary is real, so `make test` stays green without ffmpeg;
// internal/media's integration_test.go converts real files when one is there.
//
// Package scanner_test: see scanner_test.go for the index, the tree and the
// fake ffprobe, and thumbnail_test.go for the cache helpers this file shares.
//
// Scenarios:
//  1. a first scan converts every text track and sidecar — checks: one ffmpeg
//     invocation per embedded track and per sidecar, SubtitleTrack.WebVTTName
//     and SidecarSubtitle.WebVTTName shaped like a subtitle id, the cache
//     directory's entries against exactly those names, the bytes under each,
//     the mode of every cached file and of the directory
//  2. a rescan of an untouched library forks no ffmpeg and rewrites nothing —
//     checks: the lines the fake's log gained, every cache file's size and
//     modification time, and every row's UpdatedAt against the first run's
//  3. a rewritten sidecar is reconverted under a new name and its old file
//     swept — checks: which input ffmpeg was run for, the sidecar's
//     WebVTTName before and after, the cache directory's entries, and the
//     neighbour's file untouched
//  4. a changed media file reconverts its embedded tracks and nothing else —
//     checks: which inputs ffmpeg was run for after the file's modification
//     time moved, and the track's WebVTTName
//  5. a full scan of an untouched library reconverts nothing — checks: the
//     lines the fake's log gained across Request{Full: true}
//  6. a bitmap track is marked unsupported and never handed to ffmpeg —
//     checks: SubtitleTrack.UnsupportedReason and WebVTTName for a PGS track
//     beside a mov_text one, which inputs ffmpeg was run for, and Status.State
//  7. an ffmpeg that refuses one track costs that track its subtitle and
//     nothing else, once — checks: Status.State, the refused track's
//     WebVTTName and UnsupportedReason and its neighbours', the one warning
//     with the library and the file and no id or mount, that a rescan of the
//     unchanged file does not ask again, and that a changed file is converted;
//     and the same for a refused sidecar, retried once it is rewritten
//  8. a text track whose stored reason is a stale codec verdict converts on
//     the next scan of an unchanged file (#676) — checks: which input ffmpeg
//     was run for once a mov_text row carries "unsupported subtitle codec:
//     mov_text" and no name, and the track's WebVTTName and UnsupportedReason
//     afterwards
//  9. a cached file deleted by hand is regenerated under the same name —
//     checks: which input ffmpeg was run for, WebVTTName across the two runs,
//     and the restored file's bytes
//  10. a cached file no row names is swept, and the referenced ones are not —
//     checks: the cache directory's entries after a scan over a staged orphan
//  11. only a run that reconciled every root sweeps — checks, for a request
//     naming one of two roots and for one naming both: Status.State and
//     whether the staged orphan survived
//  12. a deployment with no converter indexes normally and names nothing —
//     checks: Status.State, every WebVTTName nil, and that ffmpeg was never run
//  13. a converter with nowhere to cache, or no key to name with, is refused
//     at construction — checks: the error from scanner.New and that no
//     Scanner came back, for a missing SubtitleDir and for a refused key
//  14. a half-written subtitle file left by an earlier process is collected
//     at boot — checks: SweepSubtitleLitter's count and the surviving entries,
//     with a finished file, thumbnail litter and an unrelated file left alone
//
// Out of scope:
//   - The argv ffmpeg is given and what a real conversion produces, both of
//     which are internal/media's (webvtt_test.go and integration_test.go).
//   - The per-root byte budget on sidecars and a cancelled pass, which
//     subtitles_internal_test.go and webvtt_internal_test.go drive inside the
//     package, since a gibibyte of sidecars and a context cancelled at exactly
//     the right moment cannot be staged from here.
//   - A subtitle served over HTTP, which is #609's.
package scanner_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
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

// cachedSubtitleName is the shape every entry in the subtitle cache has to
// have: an identifier from library.SubtitleID and the extension the scanner
// appends, cachedImageName's counterpart.
var cachedSubtitleName = regexp.MustCompile(`^sb_[a-z2-7]{26}\.vtt$`)

// testSubtitleIDKey is the key every converting scanner names its files under,
// on testImageIDKey's terms.
var testSubtitleIDKey = func() []byte {
	key := sha256.Sum256([]byte("a fixed key the subtitle scenarios name with"))
	return key[:]
}()

// pgsSubtitleStream is a bitmap subtitle track the conversion cannot handle.
const pgsSubtitleStream = `{"index":4,"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","codec_tag_string":"[0][0][0][0]",` +
	`"duration":"1500.000000","tags":{"language":"fra"},` +
	`"disposition":{"default":0,"forced":0,"attached_pic":0,"still_image":0}}`

// subtitledDocument is a playable MP4 carrying one audio track and the forced
// mov_text subtitle, the fixture most scenarios here probe.
func subtitledDocument() string {
	return probeJSON(mp4Format(defaultDuration), h264Stream, germanAACStream, forcedSubtitleStream)
}

// srtNamed is a SubRip file of n cues whose first cue's text is name, so the
// fake converter can log which sidecar it was handed by reading the
// descriptor rather than an argv that names /dev/fd/3 for every file.
func srtNamed(name string, n int) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "1\n00:00:01,000 --> 00:00:01,500\n%s\n\n", name)
	for i := 2; i <= n; i++ {
		fmt.Fprintf(&b, "%d\n00:00:0%d,000 --> 00:00:0%d,500\nZeile %d\n\n", i, i%10, i%10, i)
	}
	return []byte(b.String())
}

// fakeConverterFFmpeg is a shell script standing in for the ffmpeg behind
// media.SubtitleConverter, with the log it records every invocation in and the
// markers that make it refuse an input — fakeFFmpeg's counterpart for the
// conversion pass.
//
// Each logged line is the input's name and, for an embedded track, the -map
// it was asked for: "Casablanca.mp4 0:3" for a track, "Casablanca.en.srt" for
// a sidecar. The WebVTT it prints carries the same line as a NOTE, so two
// tracks of one file, or two sidecars, convert to different bytes and so to
// different names.
type fakeConverterFFmpeg struct {
	// dir holds the script, the markers and the log.
	dir string
	// binary is the script itself.
	binary string
	// argvLog is the file the script appends one line to per invocation.
	argvLog string
	// refusedDir holds one marker file per input name the fake should refuse.
	refusedDir string
}

// newConverterFFmpeg stands the converter's ffmpeg up as a shell script.
func newConverterFFmpeg(t *testing.T) *fakeConverterFFmpeg {
	t.Helper()

	dir := t.TempDir()
	fake := &fakeConverterFFmpeg{
		dir:        dir,
		binary:     filepath.Join(dir, "ffmpeg"),
		argvLog:    filepath.Join(dir, "argv.log"),
		refusedDir: filepath.Join(dir, "refused"),
	}
	if err := os.Mkdir(fake.refusedDir, 0o755); err != nil {
		t.Fatalf("staging the fake ffmpeg: %v", err)
	}

	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	// An embedded run carries the MP4-family whitelist; a sidecar run names
	// its one demuxer instead. The -map is what tells two tracks apart.
	script.WriteString("embedded=0\nmap=''\nprevious=''\n")
	script.WriteString("for arg in \"$@\"; do\n")
	script.WriteString("\tif [ \"$arg\" = 'mov,mp4,m4a,3gp,3g2,mj2' ]; then embedded=1; fi\n")
	script.WriteString("\tif [ \"$previous\" = '-map' ]; then map=\"$arg\"; fi\n")
	script.WriteString("\tprevious=\"$arg\"\n")
	script.WriteString("done\n")
	script.WriteString("if [ \"$embedded\" = 1 ]; then\n")
	fmt.Fprintf(&script, "\tname=$(dd if=%s bs=1 skip=%d count=%d 2>/dev/null | LC_ALL=C tr -d '\\000')\n",
		fixtureDescriptorPath, fixtureNameOffset, fixtureNameLength)
	fmt.Fprintf(&script, "\t[ -n \"$name\" ] || name='%s'\n", unnamedFixture)
	script.WriteString("\tkey=\"$name $map\"\n")
	script.WriteString("else\n")
	// The sidecar's name is its first cue, the third line of what srtNamed
	// writes.
	fmt.Fprintf(&script, "\tname=$(head -n 3 %s | tail -n 1)\n", fixtureDescriptorPath)
	script.WriteString("\tkey=\"$name\"\n")
	script.WriteString("fi\n")
	fmt.Fprintf(&script, "printf '%%s\\n' \"$key\" >> '%s'\n", fake.argvLog)
	fmt.Fprintf(&script, "if [ -f '%s'/\"$name\" ]; then\n", fake.refusedDir)
	fmt.Fprintf(&script, "\tprintf '%%s: Invalid data found when processing input\\n' '%s' >&2\n", fixtureDescriptorPath)
	script.WriteString("\texit 3\n")
	script.WriteString("fi\n")
	script.WriteString("printf 'WEBVTT\\n\\nNOTE %s\\n' \"$key\"\n")
	script.WriteString("exit 0\n")

	fakeexec.WriteScript(t, fake.binary, []byte(script.String()))
	return fake
}

// converter returns a media.SubtitleConverter that runs the fake.
func (f *fakeConverterFFmpeg) converter(t *testing.T) *media.SubtitleConverter {
	t.Helper()

	converter, err := media.NewSubtitleConverter(media.SubtitleConverterOptions{
		Binary: f.binary,
		Logger: storagetest.DiscardLogger(),
		// The self-check's own invocation would log a line against no real
		// input; see fakeFFmpeg.thumbnailer.
		SkipArgvSelfCheck: true,
	})
	if err != nil {
		t.Fatalf("media.NewSubtitleConverter() with the fake ffmpeg = %v, want nil", err)
	}
	return converter
}

// refuses makes the fake reject every input with the given name — a media
// file's base name for its embedded tracks, a sidecar's own name.
func (f *fakeConverterFFmpeg) refuses(t *testing.T, name string) {
	t.Helper()

	writeFile(t, filepath.Join(f.refusedDir, name), []byte("refused\n"))
}

// stopsRefusing lifts a refusal set by refuses.
func (f *fakeConverterFFmpeg) stopsRefusing(t *testing.T, name string) {
	t.Helper()

	if err := os.Remove(filepath.Join(f.refusedDir, name)); err != nil {
		t.Fatalf("lifting the fake ffmpeg's refusal of %s: %v", name, err)
	}
}

// conversions returns the inputs the fake was asked about, in the order it
// recorded them, and nil when it never ran.
func (f *fakeConverterFFmpeg) conversions(t *testing.T) []string {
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

// conversionsAfter returns the inputs the fake was asked about since a
// scenario took the earlier log, sorted.
func conversionsAfter(t *testing.T, fake *fakeConverterFFmpeg, earlier []string) []string {
	t.Helper()

	all := fake.conversions(t)
	if len(all) < len(earlier) {
		t.Fatalf("the fake ffmpeg's log went from %d lines to %d; it only ever grows", len(earlier), len(all))
	}
	later := slices.Clone(all[len(earlier):])
	slices.Sort(later)
	return later
}

// newSubtitleDir returns a path for the subtitle cache that does not exist
// yet, on newCacheDir's terms.
func newSubtitleDir(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "subtitles")
}

// convertingOptions are the Options of a Scanner that converts subtitles with
// the fake into subtitleDir and generates no thumbnails.
func convertingOptions(db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeConverterFFmpeg, subtitleDir string, t *testing.T) scanner.Options {
	t.Helper()

	return scanner.Options{
		DB:                db,
		Prober:            probe.prober(t),
		Extensions:        indexedExtensions,
		Logger:            storagetest.DiscardLogger(),
		SubtitleConverter: ffmpeg.converter(t),
		SubtitleDir:       subtitleDir,
		SubtitleIDKey:     testSubtitleIDKey,
	}
}

// convertingScanner builds a Scanner that converts subtitles with the fake
// into subtitleDir, and shuts it down when the test ends.
func convertingScanner(t *testing.T, db *storage.DB, probe *fakeFFprobe, ffmpeg *fakeConverterFFmpeg, subtitleDir string) *scanner.Scanner {
	t.Helper()

	return scannerFrom(t, convertingOptions(db, probe, ffmpeg, subtitleDir, t))
}

// subtitleRows is what one scenario reads back about a film's subtitles: its
// live embedded tracks and its sidecars.
type subtitleRows struct {
	// tracks are the film's live subtitle tracks, in stream order.
	tracks []library.SubtitleTrack
	// sidecars are the film's sidecar subtitles, in path order.
	sidecars []library.SidecarSubtitle
}

// subtitlesOfFile reads back the subtitle rows of the file at relPath under
// libraryID.
func subtitlesOfFile(t *testing.T, db *storage.DB, libraryID, relPath string) subtitleRows {
	t.Helper()

	located, err := storagetest.MediaFileByLocation(t.Context(), db, libraryID, relPath)
	if err != nil {
		t.Fatalf("storagetest.MediaFileByLocation(%q) = %v, want nil", relPath, err)
	}
	file, err := db.MediaFiles().GetWithTracks(t.Context(), located.ID)
	if err != nil {
		t.Fatalf("MediaFiles().GetWithTracks(%q) = %v, want nil", relPath, err)
	}
	return subtitleRows{tracks: file.SubtitleTracks, sidecars: subtitlesOf(t, db, libraryID, relPath)}
}

// names returns every WebVTTName the rows carry, sorted, failing the test on
// one that is nil or not shaped like a subtitle id.
func (r subtitleRows) names(t *testing.T) []string {
	t.Helper()

	var names []string
	for _, track := range r.tracks {
		if track.UnsupportedReason != nil {
			continue
		}
		if track.WebVTTName == nil {
			t.Fatalf("SubtitleTrack{Index: %d}.WebVTTName = nil, want a name", track.Index)
		}
		names = append(names, *track.WebVTTName)
	}
	for _, sub := range r.sidecars {
		if sub.WebVTTName == nil {
			t.Fatalf("SidecarSubtitle{%s}.WebVTTName = nil, want a name", sub.RelativePath)
		}
		names = append(names, *sub.WebVTTName)
	}
	for _, name := range names {
		if !cachedSubtitleName.MatchString(name + ".vtt") {
			t.Fatalf("a row names %q, want the shape library.SubtitleID mints", name)
		}
	}
	slices.Sort(names)
	return names
}

// cachedSubtitle reads back the bytes cached under one subtitle name, failing
// the test when there is no such file.
func cachedSubtitle(t *testing.T, subtitleDir, name string) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(subtitleDir, name+".vtt"))
	if err != nil {
		t.Fatalf("reading the cached subtitle %q: %v", name, err)
	}
	return raw
}

// stagedSubtitleName is a name no scan will ever mint, stagedImageID's
// counterpart for the subtitle cache.
var stagedSubtitleName = library.PrefixSubtitle + "_" + strings.Repeat("a", 26)

// subtitledLibrary writes one film with an embedded subtitle and two sidecars,
// seeds it as a root, and returns the tree, the root and the fake ffprobe.
func subtitledLibrary(t *testing.T, db *storage.DB) (films string, root library.Library, probe *fakeFFprobe) {
	t.Helper()

	films = writeTree(t, "Casablanca.mp4")
	writeUnder(t, films, "Casablanca.en.srt", srtNamed("Casablanca.en.srt", 2))
	writeUnder(t, films, "Casablanca.de.srt", srtNamed("Casablanca.de.srt", 3))
	probe = newFFprobe(t)
	probe.printsDocumentFor(t, "Casablanca.mp4", subtitledDocument())
	roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
	return films, roots[0], probe
}

// TestConvertSubtitles covers scenarios 1 to 9. See the file header.
func TestConvertSubtitles(t *testing.T) {
	t.Parallel()

	t.Run("a first scan converts every text track and sidecar", func(t *testing.T) {
		// Attributes checked: the invocations, every name's shape, the cache
		// directory's entries and bytes, and the modes.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		subtitleDir := newSubtitleDir(t)

		scanCompletes(t, convertingScanner(t, db, probe, ffmpeg, subtitleDir), scanner.Request{})

		want := []string{"Casablanca.de.srt", "Casablanca.en.srt", "Casablanca.mp4 0:3"}
		if got := conversionsAfter(t, ffmpeg, nil); !slices.Equal(got, want) {
			t.Errorf("ffmpeg was run for %v, want %v — once per text track and per sidecar", got, want)
		}

		rows := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		names := rows.names(t)
		if len(names) != 3 {
			t.Fatalf("the film's rows name %v, want three cached files", names)
		}
		var entries []string
		for _, name := range names {
			entries = append(entries, name+".vtt")
		}
		if got := cacheEntries(t, subtitleDir); !slices.Equal(got, entries) {
			t.Errorf("the subtitle cache holds %v, want exactly %v", got, entries)
		}
		for _, name := range names {
			if got := cachedSubtitle(t, subtitleDir, name); !strings.HasPrefix(string(got), "WEBVTT\n\nNOTE ") {
				t.Errorf("the cached file %q holds %q, want the WebVTT the fake printed", name, got)
			}
		}
		if info, err := os.Stat(subtitleDir); err != nil || info.Mode().Perm() != 0o750 {
			t.Errorf("the subtitle cache directory is %v (%v), want mode 0750", info.Mode(), err)
		}
		for _, entry := range entries {
			if info, err := os.Stat(filepath.Join(subtitleDir, entry)); err != nil || info.Mode().Perm() != 0o640 {
				t.Errorf("the cached file %s is %v (%v), want mode 0640", entry, info.Mode(), err)
			}
		}
	})

	t.Run("a rescan of an untouched library forks no ffmpeg and rewrites nothing", func(t *testing.T) {
		// Attributes checked: the log's growth, every cache file's size and
		// modification time, and every row's UpdatedAt.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		subtitleDir := newSubtitleDir(t)
		s := convertingScanner(t, db, probe, ffmpeg, subtitleDir)
		scanCompletes(t, s, scanner.Request{})
		first := ffmpeg.conversions(t)
		cached := statCache(t, subtitleDir)
		before := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		time.Sleep(1100 * time.Millisecond)

		scanCompletes(t, s, scanner.Request{})

		if later := conversionsAfter(t, ffmpeg, first); len(later) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want nothing — an untouched library converts nothing", later)
		}
		if again := statCache(t, subtitleDir); !mapsEqualCached(cached, again) {
			t.Errorf("the cache changed across a rescan: %v, then %v", cached, again)
		}
		after := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		for i := range before.sidecars {
			if !after.sidecars[i].UpdatedAt.Equal(before.sidecars[i].UpdatedAt) {
				t.Errorf("SidecarSubtitle{%s}.UpdatedAt moved across a rescan", before.sidecars[i].RelativePath)
			}
		}
		if !slices.Equal(before.names(t), after.names(t)) {
			t.Errorf("the rows named %v and then %v across a rescan", before.names(t), after.names(t))
		}
	})

	t.Run("a rewritten sidecar is reconverted under a new name and its old file swept", func(t *testing.T) {
		// Attributes checked: the invocations, the sidecar's name before and
		// after, the cache directory's entries, and the neighbour's file.
		t.Parallel()

		db := openIndex(t)
		films, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		subtitleDir := newSubtitleDir(t)
		s := convertingScanner(t, db, probe, ffmpeg, subtitleDir)
		scanCompletes(t, s, scanner.Request{})
		first := ffmpeg.conversions(t)
		before := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		cached := statCache(t, subtitleDir)

		// A different first cue is a different conversion result, so a
		// content-addressed name moves; the stamp makes the fingerprint move.
		rewritten := writeUnder(t, films, "Casablanca.en.srt", srtNamed("Casablanca.en.srt rewritten", 5))
		stamp := time.Date(2025, 6, 1, 9, 0, 0, 0, time.UTC)
		if err := os.Chtimes(rewritten, stamp, stamp); err != nil {
			t.Fatalf("stamping the rewrite: %v", err)
		}
		scanCompletes(t, s, scanner.Request{})

		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.en.srt rewritten"}; !slices.Equal(got, want) {
			t.Errorf("the rescan ran ffmpeg for %v, want %v", got, want)
		}
		after := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		oldName, newName := sidecarName(t, before, "Casablanca.en.srt"), sidecarName(t, after, "Casablanca.en.srt")
		if oldName == newName {
			t.Errorf("the rewritten sidecar kept the name %q, want a new one for new content", oldName)
		}
		if _, err := os.Stat(filepath.Join(subtitleDir, oldName+".vtt")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the superseded file = %v, want it swept once no row names it", err)
		}
		if _, err := os.Stat(filepath.Join(subtitleDir, newName+".vtt")); err != nil {
			t.Errorf("stat of the new file = %v, want it cached", err)
		}
		neighbour := sidecarName(t, after, "Casablanca.de.srt") + ".vtt"
		if cached[neighbour] != statCache(t, subtitleDir)[neighbour] {
			t.Errorf("the neighbour's file %s changed across the rescan", neighbour)
		}
	})

	t.Run("a changed media file reconverts its embedded tracks and nothing else", func(t *testing.T) {
		// Attributes checked: the invocations after the file's mtime moved, and
		// the track's name.
		t.Parallel()

		db := openIndex(t)
		films, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		subtitleDir := newSubtitleDir(t)
		s := convertingScanner(t, db, probe, ffmpeg, subtitleDir)
		scanCompletes(t, s, scanner.Request{})
		first := ffmpeg.conversions(t)
		before := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")

		moved := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the file's mtime: %v", err)
		}
		scanCompletes(t, s, scanner.Request{})

		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.mp4 0:3"}; !slices.Equal(got, want) {
			t.Errorf("the rescan ran ffmpeg for %v, want %v — the file changed, its sidecars did not", got, want)
		}
		after := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		if len(after.tracks) != 1 || after.tracks[0].WebVTTName == nil {
			t.Fatalf("after the re-probe the track rows are %+v, want the one track named again", after.tracks)
		}
		// The fake prints the same bytes for the same track, so the name is the
		// same one — content addressing at work.
		if *after.tracks[0].WebVTTName != *before.tracks[0].WebVTTName {
			t.Errorf("the reconverted track is named %q, want %q for identical output", *after.tracks[0].WebVTTName, *before.tracks[0].WebVTTName)
		}
	})

	t.Run("a full scan of an untouched library reconverts nothing", func(t *testing.T) {
		// Attributes checked: the log's growth across a full scan.
		t.Parallel()

		db := openIndex(t)
		_, _, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		s := convertingScanner(t, db, probe, ffmpeg, newSubtitleDir(t))
		scanCompletes(t, s, scanner.Request{})
		first := ffmpeg.conversions(t)

		scanCompletes(t, s, scanner.Request{Full: true})

		if later := conversionsAfter(t, ffmpeg, first); len(later) != 0 {
			t.Errorf("the full scan ran ffmpeg for %v, want nothing — a re-probe alone proves nothing about a track", later)
		}
	})

	t.Run("a bitmap track is marked unsupported and never handed to ffmpeg", func(t *testing.T) {
		// Attributes checked: UnsupportedReason and WebVTTName per track, the
		// invocations, and Status.State.
		t.Parallel()

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		probe := newFFprobe(t)
		probe.printsDocumentFor(t, "Casablanca.mp4",
			probeJSON(mp4Format(defaultDuration), h264Stream, germanAACStream, forcedSubtitleStream, pgsSubtitleStream))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		ffmpeg := newConverterFFmpeg(t)

		scanCompletes(t, convertingScanner(t, db, probe, ffmpeg, newSubtitleDir(t)), scanner.Request{})

		rows := subtitlesOfFile(t, db, roots[0].ID, "Casablanca.mp4")
		if len(rows.tracks) != 2 {
			t.Fatalf("the film carries %d subtitle tracks, want 2", len(rows.tracks))
		}
		text, bitmap := rows.tracks[0], rows.tracks[1]
		if text.UnsupportedReason != nil || text.WebVTTName == nil {
			t.Errorf("the mov_text track = %+v, want no reason and a name", text)
		}
		if want := "unsupported subtitle codec: hdmv_pgs_subtitle"; show(bitmap.UnsupportedReason) != want || bitmap.WebVTTName != nil {
			t.Errorf("the PGS track = {reason %s, name %s}, want reason %q and no name", show(bitmap.UnsupportedReason), show(bitmap.WebVTTName), want)
		}
		if got, want := conversionsAfter(t, ffmpeg, nil), []string{"Casablanca.mp4 0:3"}; !slices.Equal(got, want) {
			t.Errorf("ffmpeg was run for %v, want %v — a bitmap track is refused before any fork", got, want)
		}
	})

	t.Run("an ffmpeg that refuses one track costs that track its subtitle and nothing else, once", func(t *testing.T) {
		// Attributes checked: Status.State, the refused track's name and
		// reason and its neighbours', the warning, and the invocations of a
		// rescan before and after the file changed.
		t.Parallel()

		db := openIndex(t)
		films, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		ffmpeg.refuses(t, "Casablanca.mp4")
		s, recorder := recordingScannerFrom(t, convertingOptions(db, probe, ffmpeg, newSubtitleDir(t), t))

		scanCompletes(t, s, scanner.Request{})

		rows := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		if len(rows.tracks) != 1 || rows.tracks[0].WebVTTName != nil ||
			show(rows.tracks[0].UnsupportedReason) != "conversion failed: ffmpeg exited with status 3" {
			t.Errorf("the refused track rows = %+v, want the one track with no name and the refusal recorded", rows.tracks)
		}
		for _, sub := range rows.sidecars {
			if sub.WebVTTName == nil {
				t.Errorf("SidecarSubtitle{%s}.WebVTTName = nil, want the neighbour converted regardless", sub.RelativePath)
			}
		}
		warned := warningsNamed(t, recorder, "could not convert a subtitle")
		if len(warned) != 1 {
			t.Fatalf("the scan wrote %d conversion warnings, want 1: %v", len(warned), recorder.warnings(t))
		}
		if warned[0].Library != "Filme" || !strings.Contains(warned[0].Raw, "Casablanca.mp4") {
			t.Errorf("the warning %s, want it to name the library Filme and the file", warned[0].Raw)
		}
		if strings.Contains(warned[0].Raw, films) || strings.Contains(warned[0].Raw, "sb_") {
			t.Errorf("the warning %s names the mount or an id, want neither", warned[0].Raw)
		}

		// A recorded refusal is not retried while the file is what it was: a
		// planted file with many broken tracks must not cost every scan a
		// process per track for ever.
		first := ffmpeg.conversions(t)
		ffmpeg.stopsRefusing(t, "Casablanca.mp4")
		scanCompletes(t, s, scanner.Request{})
		if later := conversionsAfter(t, ffmpeg, first); len(later) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want nothing — a recorded refusal holds until the file changes", later)
		}

		moved := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("moving the file's mtime: %v", err)
		}
		scanCompletes(t, s, scanner.Request{})
		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.mp4 0:3"}; !slices.Equal(got, want) {
			t.Errorf("the rescan of the changed file ran ffmpeg for %v, want %v", got, want)
		}
		if again := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4"); again.tracks[0].WebVTTName == nil || again.tracks[0].UnsupportedReason != nil {
			t.Errorf("after the changed file converted the track is %+v, want a name and no reason", again.tracks[0])
		}
	})

	t.Run("a refused sidecar is recorded once and retried when rewritten", func(t *testing.T) {
		// Attributes checked: the sidecar's reason and name after the refusal,
		// the invocations of a rescan before and after the rewrite, and the
		// name afterwards.
		t.Parallel()

		db := openIndex(t)
		films, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		ffmpeg.refuses(t, "Casablanca.de.srt")
		s := convertingScanner(t, db, probe, ffmpeg, newSubtitleDir(t))

		scanCompletes(t, s, scanner.Request{})
		rows := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		var refused library.SidecarSubtitle
		for _, sub := range rows.sidecars {
			if sub.RelativePath == "Casablanca.de.srt" {
				refused = sub
			}
		}
		if refused.WebVTTName != nil || show(refused.UnsupportedReason) != "conversion failed: ffmpeg exited with status 3" {
			t.Errorf("the refused sidecar = %+v, want no name and the refusal recorded", refused)
		}

		first := ffmpeg.conversions(t)
		ffmpeg.stopsRefusing(t, "Casablanca.de.srt")
		scanCompletes(t, s, scanner.Request{})
		if later := conversionsAfter(t, ffmpeg, first); len(later) != 0 {
			t.Errorf("the rescan ran ffmpeg for %v, want nothing for an unchanged refused sidecar", later)
		}

		rewritten := writeUnder(t, films, "Casablanca.de.srt", srtNamed("Casablanca.de.srt", 6))
		stamp := time.Date(2025, 6, 1, 9, 0, 0, 0, time.UTC)
		if err := os.Chtimes(rewritten, stamp, stamp); err != nil {
			t.Fatalf("stamping the rewrite: %v", err)
		}
		scanCompletes(t, s, scanner.Request{})
		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.de.srt"}; !slices.Equal(got, want) {
			t.Errorf("the rescan of the rewritten sidecar ran ffmpeg for %v, want %v", got, want)
		}
		if name := sidecarName(t, subtitlesOfFile(t, db, root.ID, "Casablanca.mp4"), "Casablanca.de.srt"); name == "" {
			t.Error("the rewritten sidecar is still unnamed")
		}
	})

	t.Run("a text track whose stored reason is a stale codec verdict converts on the next scan of an unchanged file", func(t *testing.T) {
		// Attributes checked: the invocations of a rescan of the unchanged
		// file, and the track's WebVTTName and UnsupportedReason afterwards.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		s := convertingScanner(t, db, probe, ffmpeg, newSubtitleDir(t))
		scanCompletes(t, s, scanner.Request{})

		// The row as a build with a narrower convertibleSubtitleCodecs left
		// it: the codec refused, no name. The file itself is untouched, so
		// nothing re-probes it and only the live verdict can clear the reason.
		located, err := storagetest.MediaFileByLocation(t.Context(), db, root.ID, "Casablanca.mp4")
		if err != nil {
			t.Fatalf("storagetest.MediaFileByLocation(Casablanca.mp4) = %v, want nil", err)
		}
		stale := []library.TrackConversion{{MediaFileID: located.ID, StreamIndex: 3,
			UnsupportedReason: ptr("unsupported subtitle codec: mov_text")}}
		if err := db.SubtitleTracks().RecordConversions(t.Context(), stale); err != nil {
			t.Fatalf("SubtitleTracks().RecordConversions() staging the stale verdict = %v, want nil", err)
		}
		first := ffmpeg.conversions(t)

		scanCompletes(t, s, scanner.Request{})

		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.mp4 0:3"}; !slices.Equal(got, want) {
			t.Errorf("the rescan ran ffmpeg for %v, want %v — a codec the build now converts is not refused by a stale verdict", got, want)
		}
		after := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		if len(after.tracks) != 1 {
			t.Fatalf("the film carries %d subtitle tracks, want 1", len(after.tracks))
		}
		if track := after.tracks[0]; track.WebVTTName == nil || track.UnsupportedReason != nil {
			t.Errorf("after the rescan the track = {reason %s, name %s}, want no reason and a name", show(track.UnsupportedReason), show(track.WebVTTName))
		}
	})

	t.Run("a cached file deleted by hand is regenerated under the same name", func(t *testing.T) {
		// Attributes checked: the invocations, the name across the runs, and
		// the restored bytes.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		ffmpeg := newConverterFFmpeg(t)
		subtitleDir := newSubtitleDir(t)
		s := convertingScanner(t, db, probe, ffmpeg, subtitleDir)
		scanCompletes(t, s, scanner.Request{})
		first := ffmpeg.conversions(t)
		before := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		name := sidecarName(t, before, "Casablanca.de.srt")
		bytesBefore := cachedSubtitle(t, subtitleDir, name)
		if err := os.Remove(filepath.Join(subtitleDir, name+".vtt")); err != nil {
			t.Fatalf("deleting the cached file: %v", err)
		}

		scanCompletes(t, s, scanner.Request{})

		if got, want := conversionsAfter(t, ffmpeg, first), []string{"Casablanca.de.srt"}; !slices.Equal(got, want) {
			t.Errorf("the rescan ran ffmpeg for %v, want %v", got, want)
		}
		after := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
		if sidecarName(t, after, "Casablanca.de.srt") != name {
			t.Errorf("the regenerated file is named %q, want %q", sidecarName(t, after, "Casablanca.de.srt"), name)
		}
		if got := cachedSubtitle(t, subtitleDir, name); string(got) != string(bytesBefore) {
			t.Errorf("the regenerated file holds %q, want the %q it held before", got, bytesBefore)
		}
	})
}

// sidecarName returns the cached name of the sidecar at relPath among rows,
// failing the test when it has none.
func sidecarName(t *testing.T, rows subtitleRows, relPath string) string {
	t.Helper()

	for _, sub := range rows.sidecars {
		if sub.RelativePath == relPath {
			if sub.WebVTTName == nil {
				t.Fatalf("SidecarSubtitle{%s}.WebVTTName = nil, want a name", relPath)
			}
			return *sub.WebVTTName
		}
	}
	t.Fatalf("no sidecar at %q among %v", relPath, subtitlePaths(rows.sidecars))
	return ""
}

// mapsEqualCached reports whether two cache listings agree entry for entry.
func mapsEqualCached(a, b map[string]cachedFile) bool {
	if len(a) != len(b) {
		return false
	}
	for name, file := range a {
		if other, ok := b[name]; !ok || other != file {
			return false
		}
	}
	return true
}

// TestSweepSubtitles covers scenarios 10 and 11. See the file header.
func TestSweepSubtitles(t *testing.T) {
	t.Parallel()

	t.Run("a cached file no row names is swept, and the referenced ones are not", func(t *testing.T) {
		// Attributes checked: the cache directory's entries after the scan.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		subtitleDir := newSubtitleDir(t)
		stageCache(t, subtitleDir, stagedSubtitleName+".vtt")

		scanCompletes(t, convertingScanner(t, db, probe, newConverterFFmpeg(t), subtitleDir), scanner.Request{})

		var want []string
		for _, name := range subtitlesOfFile(t, db, root.ID, "Casablanca.mp4").names(t) {
			want = append(want, name+".vtt")
		}
		if got := cacheEntries(t, subtitleDir); !slices.Equal(got, want) {
			t.Errorf("the subtitle cache holds %v, want %v — the orphan swept and every named file kept", got, want)
		}
	})

	t.Run("only a run that reconciled every root sweeps", func(t *testing.T) {
		// Attributes checked: Status.State and the orphan's survival, for a
		// scoped request and then a whole one.
		t.Parallel()

		db := openIndex(t)
		_, root, probe := subtitledLibrary(t, db)
		other := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: writeTree(t)})
		subtitleDir := newSubtitleDir(t)
		stageCache(t, subtitleDir, stagedSubtitleName+".vtt")
		s := convertingScanner(t, db, probe, newConverterFFmpeg(t), subtitleDir)

		scanCompletes(t, s, scanner.Request{LibraryIDs: []string{root.ID}})
		if _, err := os.Stat(filepath.Join(subtitleDir, stagedSubtitleName+".vtt")); err != nil {
			t.Errorf("stat of the orphan after a scoped scan = %v, want it kept — a scoped scan is not licensed to sweep", err)
		}

		scanCompletes(t, s, scanner.Request{LibraryIDs: []string{root.ID, other[0].ID}})
		if _, err := os.Stat(filepath.Join(subtitleDir, stagedSubtitleName+".vtt")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the orphan after a whole scan = %v, want it swept", err)
		}
	})
}

// TestNoConverter covers scenario 12. See the file header.
func TestNoConverter(t *testing.T) {
	// Attributes checked: Status.State and every WebVTTName.
	t.Parallel()

	db := openIndex(t)
	_, root, probe := subtitledLibrary(t, db)

	scanCompletes(t, newScanner(t, db, probe), scanner.Request{})

	rows := subtitlesOfFile(t, db, root.ID, "Casablanca.mp4")
	if len(rows.tracks) != 1 || rows.tracks[0].WebVTTName != nil {
		t.Errorf("the track rows = %+v, want one unnamed track", rows.tracks)
	}
	for _, sub := range rows.sidecars {
		if sub.WebVTTName != nil {
			t.Errorf("SidecarSubtitle{%s}.WebVTTName = %q, want nil with no converter", sub.RelativePath, *sub.WebVTTName)
		}
	}
}

// TestConverterRefusedAtConstruction covers scenario 13. See the file header.
func TestConverterRefusedAtConstruction(t *testing.T) {
	t.Parallel()

	db := openIndex(t)
	ffmpeg := newConverterFFmpeg(t)
	tests := []struct {
		name string
		opts scanner.Options
		want string
	}{
		{
			name: "a converter with nowhere to cache",
			opts: scanner.Options{DB: db, Extensions: indexedExtensions,
				Logger: storagetest.DiscardLogger(), ImageIDKey: testImageIDKey,
				SubtitleConverter: ffmpeg.converter(t), SubtitleIDKey: testSubtitleIDKey},
			want: "subtitle cache directory",
		},
		{
			name: "a converter with no key to name with",
			opts: scanner.Options{DB: db, Extensions: indexedExtensions,
				Logger: storagetest.DiscardLogger(), ImageIDKey: testImageIDKey,
				SubtitleConverter: ffmpeg.converter(t), SubtitleDir: newSubtitleDir(t)},
			want: "subtitle-id key",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the error's message and that no Scanner came
			// back.
			t.Parallel()

			s, err := scanner.New(tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("scanner.New() = %v, want an error naming the %s", err, tc.want)
			}
			if s != nil {
				t.Error("scanner.New() returned a Scanner alongside the error")
			}
		})
	}
}

// TestSweepSubtitleLitter covers scenario 14. See the file header.
func TestSweepSubtitleLitter(t *testing.T) {
	// Attributes checked: the count returned and the directory's entries.
	t.Parallel()

	dir := t.TempDir()
	finished := stagedSubtitleName + ".vtt"
	litter := stagedSubtitleName + ".vtt.123456789"
	for _, name := range []string{finished, litter, litterName, "notes.txt"} {
		writeCacheFile(t, dir, name)
	}

	if got := scanner.SweepSubtitleLitter(dir); got != 1 {
		t.Errorf("SweepSubtitleLitter() = %d, want 1", got)
	}
	want := []string{litterName, "notes.txt", finished}
	slices.Sort(want)
	if got := entryNames(t, dir); !slices.Equal(got, want) {
		t.Errorf("the directory holds %v, want %v — only a half-written subtitle is residue of this pass", got, want)
	}
	if got := scanner.SweepSubtitleLitter(""); got != 0 {
		t.Errorf("SweepSubtitleLitter(\"\") = %d, want 0", got)
	}
}
