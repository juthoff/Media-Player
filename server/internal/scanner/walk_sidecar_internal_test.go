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
//  3. a root with no sidecar hands on none — checks: walkResult.sidecars is
//     nil for a root of media alone, so a caller may range over it without a
//     length check
package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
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

// TestWalkCollectsSidecars covers scenarios 1 to 3. See the file header.
func TestWalkCollectsSidecars(t *testing.T) {
	t.Parallel()

	t.Run("a sidecar is collected and nothing else about it is recorded", func(t *testing.T) {
		// Attributes checked: walkResult.sidecars, files, retained and findings.
		t.Parallel()

		root := t.TempDir()
		for _, name := range []string{
			"Casablanca.mp4",
			"Casablanca.nfo",
			"Casablanca.srt",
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
		if want := []string{"Casablanca.srt"}; !slices.Equal(reported, want) {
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
		// Attributes checked: walkResult.sidecars.
		t.Parallel()

		root := t.TempDir()
		writeFixtureEntry(t, root, "Casablanca.mp4")
		s, lib, _ := walkFixture(t, root)

		result := walk(t, s, lib)

		if result.sidecars != nil {
			t.Errorf("walkResult.sidecars = %v, want nil", result.sidecars)
		}
	})
}
