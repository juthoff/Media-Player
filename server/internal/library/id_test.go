// Tests for internal/library.NewID, the source of every opaque identifier in
// the index.
//
// Two properties matter, and they matter for different reasons. The shape has
// to satisfy the contract's Id pattern, because an identifier reaches a URL
// path and will one day be a thumbnail filename — a separator or a traversal
// segment in one would be a path-handling problem rather than a cosmetic one.
// And identifiers have to be unique, because a collision silently re-points one
// title's rows at another's, including the playback progress a rescan cannot
// rebuild.
//
// Package library_test rather than package library: NewID is the whole subject
// and it is exported, so there is nothing here that needs to be reached from
// inside.
//
// Scenarios:
//  1. every prefix produces an identifier matching the contract's pattern —
//     checks: the identifier against ^[A-Za-z0-9_-]{1,64}$, its length, and
//     that it is lowercase
//  2. the identifier carries the prefix it was asked for — checks: the prefix
//     and separator, and that something random follows them
//  3. ten thousand draws collide nowhere — checks: the number of distinct
//     values across all eight prefixes drawn together
//  4. an empty prefix still yields a legal identifier — checks: the identifier
//     against the contract's pattern
//
// Out of scope:
//   - The quality of crypto/rand. NewID delegates to rand.Text, and a unit test
//     that graded the distribution would be testing the standard library.
//   - Identifier stability across a rescan. That is a property of the storage
//     layer's natural-key lookups rather than of the generator, and it is
//     asserted there — internal/storage/repository_test.go.
package library_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// contractIDPattern is the Id pattern from contracts/openapi.yaml, spelled out
// here rather than derived: this is the promise the server makes to the client
// and to the thumbnail cache, so the test has to state it independently of
// whatever the generator emitted.
var contractIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// allPrefixes is every prefix the package declares. A prefix added without a
// line here is a kind of identifier nothing checks the shape of, which is why
// the list is spelled out rather than discovered.
var allPrefixes = []string{
	library.PrefixLibrary,
	library.PrefixMediaFile,
	library.PrefixMovie,
	library.PrefixSeries,
	library.PrefixSeason,
	library.PrefixEpisode,
	library.PrefixUser,
	library.PrefixUnmatched,
}

// TestNewID checks the shape and the uniqueness of minted identifiers. See the
// file header for the scenario list.
func TestNewID(t *testing.T) {
	t.Parallel()

	t.Run("every prefix produces an identifier matching the contract's pattern", func(t *testing.T) {
		t.Parallel()

		for _, prefix := range allPrefixes {
			t.Run(prefix, func(t *testing.T) {
				// Attributes checked: the identifier against the contract's Id
				// pattern, its length against the pattern's 64-character bound, and
				// that it contains no uppercase.
				t.Parallel()

				// Drawn repeatedly because the random half is a different string
				// every time: a single draw would leave most of the alphabet
				// crypto/rand can emit unexercised.
				for range 200 {
					id := library.NewID(prefix)

					if !contractIDPattern.MatchString(id) {
						t.Fatalf("NewID(%q) = %q, which does not match %s — an identifier reaches a "+
							"URL path and a cache filename", prefix, id, contractIDPattern)
					}
					if len(id) > 64 {
						t.Fatalf("NewID(%q) = %q, %d characters; the contract allows at most 64",
							prefix, id, len(id))
					}
					if id != strings.ToLower(id) {
						t.Fatalf("NewID(%q) = %q, which is not lowercase; a mixed-case identifier "+
							"is two different filenames on a case-insensitive filesystem", prefix, id)
					}
				}
			})
		}
	})

	t.Run("the identifier carries the prefix it was asked for", func(t *testing.T) {
		// Attributes checked: the prefix and its separator, and the length of what
		// follows them.
		t.Parallel()

		// The prefix is what makes an identifier self-describing in a log line, a
		// URL or a filename. Nothing parses it back out, so this is the only place
		// it is ever asserted on.
		for _, prefix := range allPrefixes {
			id := library.NewID(prefix)

			want := prefix + "_"
			if !strings.HasPrefix(id, want) {
				t.Errorf("NewID(%q) = %q, want it to start with %q", prefix, id, want)
			}
			if random := strings.TrimPrefix(id, want); len(random) < 16 {
				t.Errorf("NewID(%q) = %q, whose random part is %d characters; that is not enough "+
					"to make a collision implausible", prefix, id, len(random))
			}
		}
	})

	t.Run("ten thousand draws collide nowhere", func(t *testing.T) {
		// Attributes checked: the number of distinct identifiers across the draws.
		t.Parallel()

		// A collision re-points one title's rows at another's. Drawn across every
		// prefix together rather than one at a time, so that a generator which
		// ignored its prefix would show up here as well.
		const draws = 10000

		seen := make(map[string]struct{}, draws)
		for i := range draws {
			id := library.NewID(allPrefixes[i%len(allPrefixes)])
			if _, duplicate := seen[id]; duplicate {
				t.Fatalf("NewID produced %q twice within %d draws", id, draws)
			}
			seen[id] = struct{}{}
		}
		if len(seen) != draws {
			t.Errorf("%d draws produced %d distinct identifiers", draws, len(seen))
		}
	})

	t.Run("an empty prefix still yields a legal identifier", func(t *testing.T) {
		// Attributes checked: the identifier against the contract's Id pattern.
		t.Parallel()

		// Nothing calls it this way today. It is asserted because the boundary is
		// reachable — a future prefix constant left empty by mistake — and because
		// the answer is not obviously safe: a leading separator is exactly the kind
		// of character an identifier is not allowed to acquire.
		id := library.NewID("")
		if !contractIDPattern.MatchString(id) {
			t.Errorf("NewID(\"\") = %q, which does not match %s", id, contractIDPattern)
		}
	})
}
