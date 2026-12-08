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
//  5. the walk's own two steps — an entry's name joined onto its directory, and
//     the result related to the root — refuse only a name no directory read
//     returns — checks: the ok flag and the empty string, for an empty name, "."
//     and ".." in the root, ".." one directory down, and a name carrying a
//     separator that climbs out of the root
//  6. the same two steps relate every name a directory read can return — checks:
//     the returned string and the ok flag, for an episode two directories down,
//     a name that starts with two dots, a name of three dots, an entry of a root
//     spelled relative, and ".." two directories down, which lands on a
//     directory still below the root
//
// Scenarios 5 and 6 are why walkRoot's three ReasonPathNotRelative fallbacks
// have no scenario that drives them through a walk. Every path the walk relates
// is filepath.Join of the root and one or more entry names, so filepath.Rel's
// error arm — an absolute path against a relative one — cannot arise, and the
// relation comes back ".", ".." or under "../" only for a name that is empty,
// "." or "..", or that carries a separator. (*os.File).ReadDir returns none of
// those.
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

// TestRelativeToOfAJoinedEntryName pins the two steps walkRoot takes for every
// entry it reports — filepath.Join of the directory it is reading and the
// entry's name, then relativeTo against the root — and which names make the
// second step refuse. See scenarios 5 and 6 in the file header.
//
// A table over spelled names rather than a staged directory, because the names
// that reach the refusal are exactly the ones no filesystem will hold: an empty
// name, ".", "..", and one with a separator in it.
func TestRelativeToOfAJoinedEntryName(t *testing.T) {
	t.Parallel()

	// The root every row but the relative one reads below, absolute the way
	// lib.Path is.
	const root = "/mnt/media/Filme"

	tests := []struct {
		// name is the subtest's title.
		name string
		// root is the library root the joined path is related to.
		root string
		// dir is the directory being read: the root itself or one below it.
		dir string
		// entry is the name joined onto dir, as a dirent's name is.
		entry string
		// want is the relative path expected back; empty on a refusal.
		want string
		// wantOK is whether the pair must be accepted.
		wantOK bool
	}{
		{
			// filepath.Join drops an empty element, so the join is the root.
			name:  "an empty name in the root is refused",
			root:  root,
			dir:   root,
			entry: "",
		},
		{
			name:  "a dot name in the root is refused",
			root:  root,
			dir:   root,
			entry: ".",
		},
		{
			// The join cleans to the root's parent, which relates as "..".
			name:  "a dot-dot name in the root is refused",
			root:  root,
			dir:   root,
			entry: "..",
		},
		{
			// The join cleans to the root itself, which relates as ".".
			name:  "a dot-dot name one directory down is refused",
			root:  root,
			dir:   filepath.Join(root, "Der Pate"),
			entry: "..",
		},
		{
			// The prefix arm: the join lands in a sibling of the root.
			name:  "a name carrying a separator that climbs out of the root is refused",
			root:  root,
			dir:   root,
			entry: "../Serien/Der Pate - S01E01.mp4",
		},
		{
			name:   "an episode two directories down is related",
			root:   root,
			dir:    filepath.Join(root, "Der Pate", "Staffel 01"),
			entry:  "Der Pate - S01E01.mp4",
			want:   "Der Pate/Staffel 01/Der Pate - S01E01.mp4",
			wantOK: true,
		},
		{
			// A legal file name, and the near miss of both guards: neither ".."
			// itself nor anything under "../".
			name:   "a name that only starts with two dots is related",
			root:   root,
			dir:    root,
			entry:  "..Casablanca (1942).mp4",
			want:   "..Casablanca (1942).mp4",
			wantOK: true,
		},
		{
			name:   "a name of three dots is related",
			root:   root,
			dir:    root,
			entry:  "...",
			want:   "...",
			wantOK: true,
		},
		{
			// The join keeps a relative root relative, so filepath.Rel is never
			// handed one absolute path and one relative one.
			name:   "an entry of a root spelled relative is related",
			root:   "Filme",
			dir:    "Filme",
			entry:  "Casablanca (1942).mp4",
			want:   "Casablanca (1942).mp4",
			wantOK: true,
		},
		{
			// The refusal is decided by where the joined path lands, not by the
			// name: this one cleans to a directory that is still below the root.
			name:   "a dot-dot name two directories down lands on a directory below the root",
			root:   root,
			dir:    filepath.Join(root, "Der Pate", "Staffel 01"),
			entry:  "..",
			want:   "Der Pate",
			wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the relative path returned and the ok flag,
			// for the path filepath.Join makes of the directory and the name.
			t.Parallel()

			path := filepath.Join(tc.dir, tc.entry)
			got, ok := relativeTo(tc.root, path)
			if ok != tc.wantOK {
				t.Fatalf("relativeTo(%q, filepath.Join(%q, %q)) ok = %v, want %v — a false is the "+
					"branch walkRoot answers with a pathless ReasonPathNotRelative finding, and it "+
					"must be reached by no name a directory read can return",
					tc.root, tc.dir, tc.entry, ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("relativeTo(%q, filepath.Join(%q, %q)) = %q, want %q — this string is the "+
					"path a finding or a walked file carries",
					tc.root, tc.dir, tc.entry, got, tc.want)
			}
		})
	}
}
