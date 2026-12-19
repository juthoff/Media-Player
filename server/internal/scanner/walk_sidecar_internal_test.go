// Tests for how walkRoot treats a Kodi-style .nfo sidecar: collected for the
// description pass rather than reported as a file this server cannot play
// (issue #583).
//
// Package scanner, not scanner_test: walkResult.sidecars is unexported, and
// the claim is about what the walk hands on, not about what a scan does with
// it — sidecar_test.go covers that end to end.
//
// Scenarios:
//  1. a sidecar is collected and nothing else about it is recorded — checks:
//     walkResult.sidecars holds the slash-relative path of every .nfo at any
//     depth, with the extension matched case-insensitively; none of them is
//     in files, retained or findings; a file with any other unindexed
//     extension beside them still earns its ReasonUnplayableExtension
//     finding; and the media file beside a sidecar is indexed as before
//  2. a hidden sidecar is dropped like any hidden file — checks: a dot-named
//     .nfo reaches neither sidecars nor findings
//  3. a root with no sidecar hands on none — checks: walkResult.sidecars and
//     walkResult.subtitles are nil for a root of media alone, so a caller may
//     range over either without a length check
//  4. a subtitle file is collected with its size and time and nothing else
//     (#606) — checks: walkResult.subtitles holds every .srt, .vtt and .ass at
//     any depth, matched case-insensitively, each with the size and
//     modification time stat reported; a dot-named one is dropped; and none of
//     them is in sidecars, files, retained or findings
//  5. isSidecar folds the extension by ASCII case only (#90) — checks: its
//     answer for .nfo, .NFO and .Nfo (true), for an extension spelled with a
//     non-ASCII capital (false), and for another extension (false)
//  6. indexes folds a media file's extension by ASCII case only (#90) —
//     checks: its answer for .mkv and .MKV (true), for .mkv spelled with a
//     Kelvin sign, which Unicode lowercases to k (false), and for another
//     extension (false)
package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// writeFixtureEntry writes one empty file at a slash-separated path below
// root, creating the directories above it. Empty for the reason
// writeBudgetEntry's is: the walk stats and never opens, so a sidecar's
// content is irrelevant to what it collects.
func writeFixtureEntry(t *testing.T, root, relPath string) {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating the directories above %q: %v", relPath, err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("writing fixture entry %q: %v", relPath, err)
	}
}

// TestIsSidecar covers scenario 5. See the file header.
func TestIsSidecar(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		"Casablanca.nfo": true,
		"Casablanca.NFO": true,
		"tvshow.Nfo":     true,
		// U+0130 lowercases to i under Unicode rules: no letter of nfo, so
		// this pins that a non-ASCII capital is never taken for one.
		"Casablanca.\u0130fo": false,
		"Casablanca.srt":      false,
	} {
		if got := isSidecar(name); got != want {
			t.Errorf("isSidecar(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestIndexes covers scenario 6. See the file header.
func TestIndexes(t *testing.T) {
	t.Parallel()

	s := &Scanner{extensions: map[string]struct{}{".mkv": {}}}
	for name, want := range map[string]bool{
		"Casablanca.mkv": true,
		"Casablanca.MKV": true,
		// U+212A, the Kelvin sign, lowercases to an ASCII k under Unicode
		// rules, so a Unicode fold would index this look-alike as an .mkv.
		"Casablanca.m\u212Av": false,
		"Casablanca.nfo":      false,
	} {
		if got := s.indexes(name); got != want {
			t.Errorf("indexes(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestWalkCollectsSidecars covers scenarios 1 to 4. See the file header.
func TestWalkCollectsSidecars(t *testing.T) {
	t.Parallel()

	t.Run("a sidecar is collected and nothing else about it is recorded", func(t *testing.T) {
		// Attributes checked: walkResult.sidecars, files, retained and findings.
		t.Parallel()

		root := t.TempDir()
		for _, name := range []string{
			"Casablanca.mp4",
			"Casablanca.nfo",
			"Casablanca.jpg",
			"Dark/tvshow.NFO",
			"Dark/Season 01/season.nfo",
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/01 - Geheimnisse.nfo",
		} {
			writeFixtureEntry(t, root, name)
		}
		s, lib, _ := walkFixture(t, root)

		result := walk(t, s, lib)

		wantSidecars := []string{
			"Casablanca.nfo",
			"Dark/Season 01/01 - Geheimnisse.nfo",
			"Dark/Season 01/season.nfo",
			"Dark/tvshow.NFO",
		}
		gotSidecars := slices.Clone(result.sidecars)
		slices.Sort(gotSidecars)
		if !slices.Equal(gotSidecars, wantSidecars) {
			t.Errorf("walkResult.sidecars = %v, want %v — every .nfo at any depth, the extension "+
				"matched without regard to case, as indexes matches media", gotSidecars, wantSidecars)
		}

		var files []string
		for _, file := range result.files {
			files = append(files, file.relPath)
		}
		slices.Sort(files)
		if want := []string{"Casablanca.mp4", "Dark/Season 01/01 - Geheimnisse.mp4"}; !slices.Equal(files, want) {
			t.Errorf("walkResult.files = %v, want %v — a sidecar is not media and must not be "+
				"statted, probed or counted as present", files, want)
		}
		if len(result.retained) != 0 {
			t.Errorf("walkResult.retained = %v, want nothing", result.retained)
		}

		var reported []string
		for _, item := range result.findings {
			if item.reason != ReasonUnplayableExtension {
				t.Errorf("the finding for %q reads %q, want %q", item.path, item.reason, ReasonUnplayableExtension)
			}
			reported = append(reported, item.path)
		}
		if want := []string{"Casablanca.jpg"}; !slices.Equal(reported, want) {
			t.Errorf("walkResult.findings name %v, want %v — a sidecar the description pass reads is "+
				"not a file the household should be told cannot be played, while any other "+
				"unindexed extension still is", reported, want)
		}
	})

	t.Run("a hidden sidecar is dropped like any hidden file", func(t *testing.T) {
		// Attributes checked: walkResult.sidecars and findings.
		t.Parallel()

		root := t.TempDir()
		writeFixtureEntry(t, root, "Casablanca.mp4")
		writeFixtureEntry(t, root, "._Casablanca.nfo")
		writeFixtureEntry(t, root, ".hidden.nfo")
		s, lib, _ := walkFixture(t, root)

		result := walk(t, s, lib)

		if len(result.sidecars) != 0 {
			t.Errorf("walkResult.sidecars = %v, want nothing — a dot-named .nfo is a client's "+
				"artifact, checked for ahead of the extension as a dot-named .mp4 is", result.sidecars)
		}
		if len(result.findings) != 0 {
			t.Errorf("walkResult.findings = %v, want nothing", result.findings)
		}
	})

	t.Run("a root with no sidecar hands on none", func(t *testing.T) {
		// Attributes checked: walkResult.sidecars and subtitles.
		t.Parallel()

		root := t.TempDir()
		writeFixtureEntry(t, root, "Casablanca.mp4")
		s, lib, _ := walkFixture(t, root)

		result := walk(t, s, lib)

		if result.sidecars != nil {
			t.Errorf("walkResult.sidecars = %v, want nil", result.sidecars)
		}
		if result.subtitles != nil {
			t.Errorf("walkResult.subtitles = %v, want nil", result.subtitles)
		}
	})

	t.Run("a subtitle file is collected with its size and time and nothing else", func(t *testing.T) {
		// Attributes checked: walkResult.subtitles' paths, sizes, times and
		// statted flags, sidecars, files, retained and findings.
		t.Parallel()

		root := t.TempDir()
		for _, name := range []string{
			"Casablanca.mp4",
			"Casablanca.srt",
			"Casablanca.en.VTT",
			"Dark/Season 01/01 - Geheimnisse.mp4",
			"Dark/Season 01/01 - Geheimnisse.de.ass",
			"._Casablanca.srt",
		} {
			writeFixtureEntry(t, root, name)
		}
		if err := os.WriteFile(filepath.Join(root, "Casablanca.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHallo\n"), 0o644); err != nil {
			t.Fatalf("writing the subtitle: %v", err)
		}
		stamp := time.Date(2024, 3, 1, 12, 30, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(root, "Casablanca.srt"), stamp, stamp); err != nil {
			t.Fatalf("stamping the subtitle: %v", err)
		}
		s, lib, _ := walkFixture(t, root)

		result := walk(t, s, lib)

		var got []string
		for _, sub := range result.subtitles {
			got = append(got, sub.relPath)
			if !sub.statted {
				t.Errorf("walkResult.subtitles[%q].statted = false, want true for a file the walk could stat", sub.relPath)
			}
			if sub.relPath == "Casablanca.srt" {
				if sub.size != int64(len("1\n00:00:01,000 --> 00:00:02,000\nHallo\n")) || !sub.modTime.Equal(stamp) {
					t.Errorf("walkResult.subtitles[Casablanca.srt] = %d bytes at %v, want the file's own "+
						"size and %v — the pair the discovery pass compares against the stored row",
						sub.size, sub.modTime, stamp)
				}
			}
		}
		slices.Sort(got)
		want := []string{"Casablanca.en.VTT", "Casablanca.srt", "Dark/Season 01/01 - Geheimnisse.de.ass"}
		if !slices.Equal(got, want) {
			t.Errorf("walkResult.subtitles = %v, want %v — every .srt, .vtt and .ass at any depth, "+
				"the extension matched without regard to case, and a dot-named one dropped", got, want)
		}

		if len(result.sidecars) != 0 || len(result.retained) != 0 || len(result.findings) != 0 {
			t.Errorf("sidecars = %v, retained = %v, findings = %v; want all empty — a subtitle file "+
				"is not media, not a .nfo, and not a file the household should be told cannot be played",
				result.sidecars, result.retained, result.findings)
		}
		if len(result.files) != 2 {
			t.Errorf("walkResult.files = %v, want the two videos only", result.files)
		}
	})
}
