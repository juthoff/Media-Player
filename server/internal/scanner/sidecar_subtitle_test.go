// Tests for subtitle discovery: what a scan records from the .srt, .vtt and
// .ass files beside its videos, and what a rescan does when one is unchanged,
// changed, unreadable or gone (issue #606).
//
// Every scenario runs a real scan over a real tree with the fake ffprobe, and
// reads the result back through the repositories, for the reason
// sidecar_test.go gives.
//
// Scenarios:
//  1. a subtitle file beside a video is recorded with its format and language
//     — checks: RelativePath, Codec, Language, SizeBytes and ModTime of every
//     SidecarSubtitle of a film with an unsuffixed .srt, an .en.srt and a
//     .de.vtt, and that none of them is in the unmatched report
//  2. a rescan with every subtitle file unchanged does no work for them —
//     checks: UpdatedAt across two scans, and that a file made unreadable
//     without its size or time moving earns no warning, which it would have
//     had the rescan opened it
//  3. a rewritten subtitle file is updated and a removed one forgotten —
//     checks: SizeBytes and ModTime after a rewrite, and the list after a
//     removal
//  4. a new subtitle file nobody may read is not recorded — checks: no
//     SidecarSubtitle, a completed scan, and one aggregate warning per root
//     with the library, a count and no path
//  5. a changed subtitle file nobody may read keeps what was stored — checks:
//     the stored SidecarSubtitle unchanged, and the warning
//  6. an orphan subtitle file is neither recorded nor reported — checks: no
//     SidecarSubtitle on any file, and an empty unmatched report
//  7. re-probing the video leaves its subtitles alone — checks: the list and
//     each UpdatedAt after the video's modification time moved
//  8. a title's subtitle files are capped — checks: the first
//     maxSubtitleSidecarsPerFile in path order are recorded, and one warning
//     names the library
//  9. an episode's subtitle file is recorded on the episode's file — checks:
//     the SidecarSubtitle of an episode in a series root
//  10. a full scan re-examines every subtitle file — checks: a file made
//     unreadable without its size or time moving earns the warning on a full
//     scan, and keeps its row
//  11. flagged, region-tagged and differently normalised names are recorded
//     against their video (#625) — checks: RelativePath, Language, Forced and
//     HearingImpaired of every SidecarSubtitle of a film with an .en.forced,
//     a .pt-br and a .de.sdh sidecar, and of an NFC-named film with an
//     NFD-named .de.srt beside it
//
// Out of scope:
//   - Which names match which video — subtitles_internal_test.go.
//   - What CheckSubtitleSidecar accepts — internal/media's tests.
//   - That a truncated walk deletes nothing — subtitles_internal_test.go, on
//     the planner, since a truncated walk takes a root of 200,000 entries.
package scanner_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/scanner"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
)

// subtitleSidecarsUnreadableWarning and subtitleSidecarsCappedWarning are the
// messages the discovery pass logs once per root, restated from outside the
// package for the reason sidecarsUnreadableWarning is.
const (
	subtitleSidecarsUnreadableWarning = "subtitle sidecars under a library root could not be examined"
	subtitleSidecarsCappedWarning     = "a title under a library root has more subtitle sidecars than a scan records"
)

// maxSubtitleSidecarsPerFileRestated restates the per-title cap, from outside
// the package, so scenario 8 pins the value rather than the constant.
const maxSubtitleSidecarsPerFileRestated = 32

// srt is a short SubRip document of n cues, so a rewrite can change the size.
func srt(n int) []byte {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%d\n00:00:0%d,000 --> 00:00:0%d,500\nZeile %d\n\n", i, i%10, i%10, i)
	}
	return []byte(b.String())
}

// subtitlesOf reads the subtitle sidecars recorded for the file at relPath
// under libraryID.
func subtitlesOf(t *testing.T, db *storage.DB, libraryID, relPath string) []library.SidecarSubtitle {
	t.Helper()

	file, err := storagetest.MediaFileByLocation(t.Context(), db, libraryID, relPath)
	if err != nil {
		t.Fatalf("storagetest.MediaFileByLocation(%q) = %v, want nil", relPath, err)
	}
	subs, err := db.SidecarSubtitles().ListByFile(t.Context(), file.ID)
	if err != nil {
		t.Fatalf("SidecarSubtitles().ListByFile(%q) = %v, want nil", relPath, err)
	}
	return subs
}

// subtitlePaths is the RelativePath of each of subs, in order.
func subtitlePaths(subs []library.SidecarSubtitle) []string {
	paths := make([]string, 0, len(subs))
	for _, sub := range subs {
		paths = append(paths, sub.RelativePath)
	}
	return paths
}

// warningsNamed returns the recorded warnings whose message is msg.
func warningsNamed(t *testing.T, recorder *logRecorder, msg string) []logRecord {
	t.Helper()

	var named []logRecord
	for _, record := range recorder.warnings(t) {
		if record.Message == msg {
			named = append(named, record)
		}
	}
	return named
}

// scanCompletes runs one scan and fails the test unless it completed.
func scanCompletes(t *testing.T, s *scanner.Scanner, req scanner.Request) {
	t.Helper()

	if status := runScan(t, s, req); status.State != scanner.StateCompleted {
		t.Fatalf("Status.State = %q (%s), want %q — a subtitle file is never a reason to fail a scan",
			status.State, status.Error, scanner.StateCompleted)
	}
}

// skipAsRoot skips a scenario that needs a file root could still open.
func skipAsRoot(t *testing.T) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("root opens a mode-000 file, so it cannot be made unreadable")
	}
}

// TestSidecarSubtitles covers scenarios 1 to 11. See the file header.
func TestSidecarSubtitles(t *testing.T) {
	t.Parallel()

	t.Run("flagged, region-tagged and differently normalised names are recorded against their video", func(t *testing.T) {
		// Attributes checked: RelativePath, Language, Forced and HearingImpaired
		// of each SidecarSubtitle.
		t.Parallel()

		// Café's é is precomposed in the video's name and decomposed in the
		// subtitle's, as a Mac writing over SMB leaves it. Only one form of each
		// name is created: APFS treats the two as the same file. Spelled in
		// UTF-8 byte escapes so nothing that normalises this file can make the
		// two equal.
		const cafeNFC, cafeNFD = "Caf\xc3\xa9", "Cafe\xcc\x81"
		db := openIndex(t)
		films := writeTree(t, "Film.mp4", cafeNFC+".mp4")
		for _, name := range []string{"Film.en.forced.srt", "Film.pt-br.srt", "Film.de.sdh.srt", cafeNFD + ".de.srt"} {
			writeUnder(t, films, name, srt(1))
		}
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		scanCompletes(t, newScanner(t, db, newFFprobe(t)), scanner.Request{})

		type row struct {
			path, lang string
			forced, hi bool
		}
		rowsOf := func(relPath string) []row {
			var rows []row
			for _, sub := range subtitlesOf(t, db, roots[0].ID, relPath) {
				rows = append(rows, row{sub.RelativePath, show(sub.Language), sub.Forced, sub.HearingImpaired})
			}
			return rows
		}
		for _, tc := range []struct {
			video string
			want  []row
		}{
			{video: "Film.mp4", want: []row{
				{"Film.de.sdh.srt", "de", false, true},
				{"Film.en.forced.srt", "en", true, false},
				{"Film.pt-br.srt", "pt-BR", false, false},
			}},
			{video: cafeNFC + ".mp4", want: []row{{cafeNFD + ".de.srt", "de", false, false}}},
		} {
			if got := rowsOf(tc.video); !slices.Equal(got, tc.want) {
				t.Errorf("%s carries subtitle files %+v, want %+v", tc.video, got, tc.want)
			}
		}
	})

	t.Run("a subtitle file beside a video is recorded with its format and language", func(t *testing.T) {
		// Attributes checked: every field of each SidecarSubtitle but the
		// stamps, and the unmatched report.
		t.Parallel()

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
		for name, cues := range map[string]int{"Casablanca.srt": 1, "Casablanca.en.srt": 2, "Casablanca.de.vtt": 3} {
			path := writeUnder(t, films, name, srt(cues))
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatalf("stamping %s: %v", name, err)
			}
		}
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		scanCompletes(t, newScanner(t, db, newFFprobe(t)), scanner.Request{})

		got := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		want := []struct {
			path, codec string
			lang        *string
			size        int
		}{
			{"Casablanca.de.vtt", "webvtt", ptr("de"), len(srt(3))},
			{"Casablanca.en.srt", "subrip", ptr("en"), len(srt(2))},
			{"Casablanca.srt", "subrip", nil, len(srt(1))},
		}
		if len(got) != len(want) {
			t.Fatalf("the film carries subtitle files %v, want %d of them", subtitlePaths(got), len(want))
		}
		for i, w := range want {
			sub := got[i]
			if sub.RelativePath != w.path || sub.Codec != w.codec || !equal(sub.Language, w.lang) ||
				sub.SizeBytes != int64(w.size) || !sub.ModTime.Equal(stamp) {
				t.Errorf("SidecarSubtitle[%d] = {%s %s %s %d %v}, want {%s %s %s %d %v}", i,
					sub.RelativePath, sub.Codec, show(sub.Language), sub.SizeBytes, sub.ModTime,
					w.path, w.codec, show(w.lang), w.size, stamp)
			}
		}
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			t.Errorf("the report names %q (%s), want no row — a subtitle file beside its video is "+
				"one of its tracks, not a file this server cannot play", row.Path, row.Reason)
		}
	})

	t.Run("a rescan with every subtitle file unchanged does no work for them", func(t *testing.T) {
		// Attributes checked: UpdatedAt across two scans, and the warnings.
		t.Parallel()
		skipAsRoot(t)

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		writeUnder(t, films, "Casablanca.en.srt", srt(2))
		locked := writeUnder(t, films, "Casablanca.de.srt", srt(3))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, newFFprobe(t))

		scanCompletes(t, s, scanner.Request{})
		before := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		if len(before) != 2 {
			t.Fatalf("the first scan recorded %v, want both files", subtitlePaths(before))
		}
		// A mode change moves neither size nor mtime, so only an open would
		// notice it.
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatalf("making the file unreadable: %v", err)
		}
		time.Sleep(1100 * time.Millisecond)

		scanCompletes(t, s, scanner.Request{})

		after := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		if len(after) != len(before) {
			t.Fatalf("the rescan left %v, want %v", subtitlePaths(after), subtitlePaths(before))
		}
		for i := range before {
			if !after[i].UpdatedAt.Equal(before[i].UpdatedAt) {
				t.Errorf("SidecarSubtitle{%s}.UpdatedAt moved across a rescan with the file unchanged",
					before[i].RelativePath)
			}
		}
		if got := warningsNamed(t, recorder, subtitleSidecarsUnreadableWarning); len(got) != 0 {
			t.Errorf("the rescan warned %v, want nothing — a subtitle file whose size and time are "+
				"unchanged is not opened again", got)
		}
	})

	t.Run("a rewritten subtitle file is updated and a removed one forgotten", func(t *testing.T) {
		// Attributes checked: SizeBytes and ModTime after the rewrite, and the
		// list after the removal.
		t.Parallel()

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		rewritten := writeUnder(t, films, "Casablanca.en.srt", srt(1))
		writeUnder(t, films, "Casablanca.de.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, newFFprobe(t))
		scanCompletes(t, s, scanner.Request{})

		writeUnder(t, films, "Casablanca.en.srt", srt(4))
		stamp := time.Date(2025, 6, 1, 9, 0, 0, 0, time.UTC)
		if err := os.Chtimes(rewritten, stamp, stamp); err != nil {
			t.Fatalf("stamping the rewrite: %v", err)
		}
		removeUnder(t, films, "Casablanca.de.srt")
		scanCompletes(t, s, scanner.Request{})

		got := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		if len(got) != 1 || got[0].RelativePath != "Casablanca.en.srt" {
			t.Fatalf("the film carries %v after one file was removed, want [Casablanca.en.srt]", subtitlePaths(got))
		}
		if got[0].SizeBytes != int64(len(srt(4))) || !got[0].ModTime.Equal(stamp) {
			t.Errorf("the rewritten file is stored at %d bytes, %v; want %d, %v",
				got[0].SizeBytes, got[0].ModTime, len(srt(4)), stamp)
		}
	})

	t.Run("a new subtitle file nobody may read is not recorded", func(t *testing.T) {
		// Attributes checked: the list, the scan's state, and the warning's
		// Library, Count and Raw.
		t.Parallel()
		skipAsRoot(t)

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		locked := writeUnder(t, films, "Casablanca.en.srt", srt(1))
		writeUnder(t, films, "Casablanca.de.srt", srt(1))
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatalf("making the file unreadable: %v", err)
		}
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, newFFprobe(t))

		scanCompletes(t, s, scanner.Request{})

		if got := subtitlePaths(subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")); !slices.Equal(got, []string{"Casablanca.de.srt"}) {
			t.Errorf("the film carries %v, want only the readable [Casablanca.de.srt]", got)
		}
		warned := warningsNamed(t, recorder, subtitleSidecarsUnreadableWarning)
		if len(warned) != 1 {
			t.Fatalf("the scan wrote %d %q warnings, want exactly 1 for the root", len(warned), subtitleSidecarsUnreadableWarning)
		}
		if warned[0].Library != "Filme" || warned[0].Count != 1 {
			t.Errorf("the warning names library %q with count %d, want Filme and 1", warned[0].Library, warned[0].Count)
		}
		if strings.Contains(warned[0].Raw, films) || strings.Contains(warned[0].Raw, "Casablanca") {
			t.Errorf("the warning %s names the mount or the file, want neither", warned[0].Raw)
		}
	})

	t.Run("a changed subtitle file nobody may read keeps what was stored", func(t *testing.T) {
		// Attributes checked: the stored SidecarSubtitle, and the warning.
		t.Parallel()
		skipAsRoot(t)

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		path := writeUnder(t, films, "Casablanca.en.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, newFFprobe(t))
		scanCompletes(t, s, scanner.Request{})
		before := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")

		writeUnder(t, films, "Casablanca.en.srt", srt(5))
		if err := os.Chmod(path, 0); err != nil {
			t.Fatalf("making the file unreadable: %v", err)
		}
		time.Sleep(1100 * time.Millisecond)
		scanCompletes(t, s, scanner.Request{})

		after := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		if len(after) != 1 || after[0].SizeBytes != before[0].SizeBytes || !after[0].UpdatedAt.Equal(before[0].UpdatedAt) {
			t.Errorf("the film carries %v after its file became unreadable, want the stored row "+
				"kept as it was — a failed open says nothing about the file", after)
		}
		if got := warningsNamed(t, recorder, subtitleSidecarsUnreadableWarning); len(got) != 1 {
			t.Errorf("the scans wrote %d %q warnings, want 1", len(got), subtitleSidecarsUnreadableWarning)
		}
	})

	t.Run("an orphan subtitle file is neither recorded nor reported", func(t *testing.T) {
		// Attributes checked: each file's list, and the unmatched report.
		t.Parallel()

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		writeUnder(t, films, "Verwaist.srt", srt(1))
		writeUnder(t, films, "Casablanca.director.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})

		scanCompletes(t, newScanner(t, db, newFFprobe(t)), scanner.Request{})

		if got := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4"); len(got) != 0 {
			t.Errorf("the film carries %v, want nothing — neither name keys it", subtitlePaths(got))
		}
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			t.Errorf("the report names %q (%s), want no row — an orphan subtitle file is dropped "+
				"silently, as an orphan .nfo is", row.Path, row.Reason)
		}
	})

	t.Run("re-probing the video leaves its subtitles alone", func(t *testing.T) {
		// Attributes checked: the list and each UpdatedAt.
		t.Parallel()

		db := openIndex(t)
		fake := newFFprobe(t)
		films := writeTree(t, "Casablanca.mp4")
		writeUnder(t, films, "Casablanca.en.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s := newScanner(t, db, fake)
		scanCompletes(t, s, scanner.Request{})
		before := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")

		moved := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(films, "Casablanca.mp4"), moved, moved); err != nil {
			t.Fatalf("touching the video: %v", err)
		}
		probesBefore := fake.probes(t)
		time.Sleep(1100 * time.Millisecond)
		scanCompletes(t, s, scanner.Request{})
		if len(probesAfter(t, fake, probesBefore)) == 0 {
			t.Fatal("the rescan probed nothing, so this scenario proves nothing")
		}

		after := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4")
		if len(after) != 1 || !after[0].UpdatedAt.Equal(before[0].UpdatedAt) {
			t.Errorf("the film carries %v after a re-probe, want %v untouched — a probe writes the "+
				"streams inside the file, never the files beside it", after, before)
		}
	})

	t.Run("a title's subtitle files are capped", func(t *testing.T) {
		// Attributes checked: the recorded paths, and the cap warning.
		t.Parallel()

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		var names []string
		for i := range maxSubtitleSidecarsPerFileRestated + 3 {
			name := fmt.Sprintf("Casablanca.%c%c.srt", 'a'+i/26, 'a'+i%26)
			names = append(names, name)
			writeUnder(t, films, name, srt(1))
		}
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, newFFprobe(t))

		scanCompletes(t, s, scanner.Request{})

		slices.Sort(names)
		got := subtitlePaths(subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4"))
		if want := names[:maxSubtitleSidecarsPerFileRestated]; !slices.Equal(got, want) {
			t.Errorf("the film carries %v, want the first %d in path order %v",
				got, maxSubtitleSidecarsPerFileRestated, want)
		}
		warned := warningsNamed(t, recorder, subtitleSidecarsCappedWarning)
		if len(warned) != 1 || warned[0].Library != "Filme" {
			t.Errorf("the scan wrote %v, want one %q warning naming Filme", warned, subtitleSidecarsCappedWarning)
		}
	})

	t.Run("an episode's subtitle file is recorded on the episode's file", func(t *testing.T) {
		// Attributes checked: the episode file's list.
		t.Parallel()

		db := openIndex(t)
		series := writeTree(t, "Dark/Season 01/01 - Geheimnisse.mp4")
		writeUnder(t, series, "Dark/Season 01/01 - Geheimnisse.de.srt", srt(1))
		writeUnder(t, series, "Dark/Season 01/season.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Serien", Type: library.TypeSeries, Path: series})

		scanCompletes(t, newScanner(t, db, newFFprobe(t)), scanner.Request{})

		got := subtitlesOf(t, db, roots[0].ID, "Dark/Season 01/01 - Geheimnisse.mp4")
		if len(got) != 1 || got[0].RelativePath != "Dark/Season 01/01 - Geheimnisse.de.srt" || !equal(got[0].Language, ptr("de")) {
			t.Errorf("the episode carries %v, want its own .de.srt in German", got)
		}
		for _, row := range unmatchedFor(t, db, roots[0].ID) {
			t.Errorf("the report names %q (%s), want no row", row.Path, row.Reason)
		}
	})

	t.Run("a full scan re-examines every subtitle file", func(t *testing.T) {
		// Attributes checked: the warning on a full scan, and the row kept.
		t.Parallel()
		skipAsRoot(t)

		db := openIndex(t)
		films := writeTree(t, "Casablanca.mp4")
		locked := writeUnder(t, films, "Casablanca.en.srt", srt(1))
		roots := seedRoots(t, db, library.Library{Name: "Filme", Type: library.TypeMovie, Path: films})
		s, recorder := recordingScanner(t, db, newFFprobe(t))
		scanCompletes(t, s, scanner.Request{})
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatalf("making the file unreadable: %v", err)
		}

		scanCompletes(t, s, scanner.Request{Full: true})

		if got := warningsNamed(t, recorder, subtitleSidecarsUnreadableWarning); len(got) != 1 {
			t.Errorf("the full scan wrote %d %q warnings, want 1 — a full scan opens every subtitle "+
				"file again, as it probes every video again", len(got), subtitleSidecarsUnreadableWarning)
		}
		if got := subtitlesOf(t, db, roots[0].ID, "Casablanca.mp4"); len(got) != 1 {
			t.Errorf("the film carries %v, want its stored row kept", subtitlePaths(got))
		}
	})
}
