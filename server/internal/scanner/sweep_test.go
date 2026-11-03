// Tests for the exported half of the sweep: the litter pass cmd/mediaserver runs
// before it builds a Scanner.
//
// Package scanner_test, unlike its sibling sweep_internal_test.go. What is under
// test here is a function another package calls, and calling it the way that
// package does is the whole point — the boot path has no Scanner, no index and
// no scan, so a scenario that reached inside would be testing something else.
//
// Nothing here needs ffprobe or ffmpeg. The subject is a directory of files with
// particular names, so the files are written directly.
//
// Scenarios:
//  1. only half-written frames are taken — checks: the return count, and which
//     of a finished frame, a temporary one, a look-alike with the wrong
//     extension and an unrelated file are still there afterwards
//  2. a cache directory that is not there, or not named, is no work and no harm
//     — checks: the return count, and that nothing was created in the process's
//     working directory
//  3. a cache directory whose own name holds a glob metacharacter is swept like
//     any other — checks: the return count and the surviving entries
//
// Out of scope:
//   - Which frames are orphaned, which is the index's question and belongs to
//     the scan-wide sweep in thumbnail_test.go.
package scanner_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/scanner"
)

// litterName is a temporary of the shape writeAtomically's os.CreateTemp leaves:
// a finished frame's name with a dot and a run of digits after it.
const litterName = "im_aaaaaaaaaaaaaaaaaaaaaaaaaa.jpg.123456789"

// frameName is a finished frame, which the pattern must not match however
// closely it resembles one.
const frameName = "im_bbbbbbbbbbbbbbbbbbbbbbbbbb.jpg"

// TestSweepThumbnailLitter covers the boot-time litter pass.
//
// See the scenarios in the file header.
func TestSweepThumbnailLitter(t *testing.T) {
	t.Parallel()

	t.Run("only half-written frames are taken", func(t *testing.T) {
		// Attributes checked: the count returned, and the directory's entries.
		t.Parallel()

		// The four shapes that can share this directory. Only the second is
		// residue; a finished frame is what the cache is for, an entry with the
		// wrong extension was never written by this package, and a plain file is
		// somebody else's.
		dir := t.TempDir()
		for _, name := range []string{
			frameName,
			litterName,
			"im_cccccccccccccccccccccccccc.jpeg",
			"notes.txt",
		} {
			writeCacheFile(t, dir, name)
		}

		if got := scanner.SweepThumbnailLitter(dir); got != 1 {
			t.Errorf("SweepThumbnailLitter() = %d, want 1", got)
		}

		want := []string{
			frameName,
			"im_cccccccccccccccccccccccccc.jpeg",
			"notes.txt",
		}
		if got := entryNames(t, dir); !slices.Equal(got, want) {
			t.Errorf("the directory holds %v, want %v — the pass takes the residue of a "+
				"process that died and nothing else", got, want)
		}
	})

	t.Run("a directory that is not there, or not named, is no work", func(t *testing.T) {
		// Attributes checked: the count returned for each, and that the process's
		// working directory gained nothing.
		t.Parallel()

		// The empty name is the one that would do damage if it were resolved
		// rather than refused: a Scanner built without a thumbnailer legally has
		// no cache directory, and a path built from one would name the process's
		// own working directory.
		before := entryNames(t, ".")

		if got := scanner.SweepThumbnailLitter(""); got != 0 {
			t.Errorf("SweepThumbnailLitter(\"\") = %d, want 0", got)
		}
		if got := scanner.SweepThumbnailLitter(filepath.Join(t.TempDir(), "absent")); got != 0 {
			t.Errorf("SweepThumbnailLitter() on a missing directory = %d, want 0", got)
		}

		if after := entryNames(t, "."); !slices.Equal(after, before) {
			t.Errorf("the working directory holds %v, want the %v it held before — an "+
				"unnamed cache directory must not resolve to one", after, before)
		}
	})

	t.Run("a directory whose name holds a glob metacharacter is swept", func(t *testing.T) {
		// Attributes checked: the count returned and the surviving entries.
		t.Parallel()

		// The reason the pass matches names rather than globbing a joined path.
		// A directory called thumb[nails] is a perfectly ordinary thing for an
		// operator to configure, and a pattern built by joining it would match
		// nothing at all — silently, for ever, while the residue piled up.
		dir := filepath.Join(t.TempDir(), "thumb[nails]")
		if err := os.Mkdir(dir, 0o750); err != nil {
			t.Fatalf("staging the cache directory: %v", err)
		}
		writeCacheFile(t, dir, litterName)
		writeCacheFile(t, dir, frameName)

		if got := scanner.SweepThumbnailLitter(dir); got != 1 {
			t.Errorf("SweepThumbnailLitter() = %d, want 1 — a metacharacter in the "+
				"directory's own name must not make the pass match nothing", got)
		}
		if got := entryNames(t, dir); !slices.Equal(got, []string{frameName}) {
			t.Errorf("the directory holds %v, want just the finished frame", got)
		}
	})
}

// writeCacheFile puts an empty file at name inside dir.
//
// Empty because nothing here reads a byte: the pass decides on the name alone,
// which is the whole property under test.
func writeCacheFile(t *testing.T, dir, name string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o640); err != nil {
		t.Fatalf("staging %s: %v", name, err)
	}
}

// entryNames lists a directory, sorted, so two listings compare.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names
}
