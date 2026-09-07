// Tests for relativeTo, the one place walk.go turns an absolute path back into
// the slash-separated, root-relative form everything downstream compares on.
//
// Package scanner, not scanner_test: the function is unexported, and both of its
// refusal arms are documented in walkRoot as unreachable in practice — every
// path the walk hands it was built by joining onto the root it opened. That is
// exactly why they are worth a direct test: nothing that drives the walk from
// outside can reach them, so without this file the two arms are asserted by
// nothing, and the guarantee they carry — that a path which is not below the
// root is refused rather than reported as though it were — rests on reading the
// code.
//
// The subject is pure: no index, no mount, no prober. The paths below are
// spelled rather than staged, because relativeTo never touches the filesystem —
// filepath.Rel is lexical.
//
// Scenarios:
//  1. a path below the root comes back relative, slash-separated and cleaned —
//     checks: the returned string and the ok flag, for a file at the root, one
//     nested two levels down, and one whose components carry non-ASCII names
//  2. the root itself is refused — checks: the ok flag and that the returned
//     string is empty, for the root spelled exactly and for the root spelled
//     with a trailing separator and an interior "." segment
//  3. a path outside the root is refused — checks: the ok flag and the empty
//     string, for the root's parent, for a sibling directory, and for a sibling
//     whose name merely starts with the root's own last segment
//  4. a pair filepath.Rel cannot relate at all is refused — checks: the ok flag
//     and the empty string, for an absolute root against a relative path and for
//     a relative root against an absolute path
//
// Out of scope:
//   - Which paths the walk actually passes in. That is walkRoot's, and
//     walk_internal_test.go drives it.
//   - Windows path semantics. This server ships as a linux/arm64 add-on and the
//     suite runs on unix; a volume-relative root has no meaning here.
package scanner

import (
	"path/filepath"
	"testing"
)

func TestRelativeTo(t *testing.T) {
	t.Parallel()

	// One root for every row, spelled as an absolute path the way lib.Path is.
	const root = "/mnt/media/Filme"

	tests := []struct {
		name   string
		root   string
		path   string
		want   string
		wantOK bool
	}{
		{
			name:   "a file directly under the root",
			root:   root,
			path:   filepath.Join(root, "Casablanca (1942).mp4"),
			want:   "Casablanca (1942).mp4",
			wantOK: true,
		},
		{
			// The shape a series root produces, and the one removeVanished
			// matches a stored relative_path against.
			name:   "a file nested two directories down",
			root:   root,
			path:   filepath.Join(root, "Der Pate", "Staffel 01", "Der Pate - S01E01.mp4"),
			want:   "Der Pate/Staffel 01/Der Pate - S01E01.mp4",
			wantOK: true,
		},
		{
			// German season folders and umlauts are the ordinary case for this
			// library, not an edge one. Nothing here should normalise them.
			name:   "a path whose components are non-ASCII",
			root:   root,
			path:   filepath.Join(root, "Tatort", "Staffel 03", "Über allen Gipfeln.mp4"),
			want:   "Tatort/Staffel 03/Über allen Gipfeln.mp4",
			wantOK: true,
		},
		{
			// filepath.Rel cleans, so an interior "." segment disappears rather
			// than reaching the index as part of a stored path.
			name:   "an uncleaned path below the root is cleaned",
			root:   root,
			path:   root + "/./Metropolis/./Metropolis (1927).mp4",
			wantOK: true,
			want:   "Metropolis/Metropolis (1927).mp4",
		},
		{
			// "." is not a file, and admitting it would put the root itself in
			// the index as though it were one.
			name:   "the root itself is refused",
			root:   root,
			path:   root,
			want:   "",
			wantOK: false,
		},
		{
			name:   "the root spelled with a trailing separator is refused",
			root:   root,
			path:   root + "/",
			want:   "",
			wantOK: false,
		},
		{
			// Exactly "..", which is its own arm of the guard rather than a
			// prefix match: "../" would not match the bare two dots.
			name:   "the root's own parent is refused",
			root:   root,
			path:   filepath.Dir(root),
			want:   "",
			wantOK: false,
		},
		{
			// The prefix arm: anything that climbs out and then descends again.
			name:   "a sibling directory is refused",
			root:   root,
			path:   "/mnt/media/Serien/Der Pate/Der Pate - S01E01.mp4",
			want:   "",
			wantOK: false,
		},
		{
			// The near miss the "../" prefix is written for rather than a bare
			// "..": a sibling whose name merely begins with the root's last
			// segment relates as "../Filme-Archiv/…", which must not be read as
			// a path below "Filme".
			name:   "a sibling whose name extends the root's own is refused",
			root:   root,
			path:   "/mnt/media/Filme-Archiv/Casablanca (1942).mp4",
			want:   "",
			wantOK: false,
		},
		{
			// filepath.Rel's own error arm: it cannot relate an absolute base to
			// a relative target, having no working directory to resolve one
			// against.
			name:   "a relative path against an absolute root is refused",
			root:   root,
			path:   "Filme/Casablanca (1942).mp4",
			want:   "",
			wantOK: false,
		},
		{
			name:   "an absolute path against a relative root is refused",
			root:   "Filme",
			path:   "/mnt/media/Filme/Casablanca (1942).mp4",
			want:   "",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the relative path returned and the ok flag.
			t.Parallel()

			got, ok := relativeTo(tc.root, tc.path)
			if ok != tc.wantOK {
				t.Fatalf("relativeTo(%q, %q) ok = %v, want %v — a true here for a path outside "+
					"the root would index a file the library does not contain, and a false for "+
					"one inside it would lose a file the household can see",
					tc.root, tc.path, ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("relativeTo(%q, %q) = %q, want %q — this string is what is stored in "+
					"media_file.relative_path and what removeVanished matches against",
					tc.root, tc.path, got, tc.want)
			}
		})
	}
}
