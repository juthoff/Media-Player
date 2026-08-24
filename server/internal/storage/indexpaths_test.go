// Tests for indexPaths, the list that decides which names the refusal walks
// before the open and which the tightening pass narrows after it.
//
// Package storage rather than storage_test, for dsn_test.go's reason: the
// subject is unexported and the only route to it from outside is Open, which
// puts SQLite in the middle of a question about a string slice.
//
// Untagged. A list of suffixes decides nothing platform-specific, and the two
// files that carry this list by hand are tagged for what they stage rather than
// for what they assert.
//
// Scenarios:
//  42. the walked set is the index and exactly the three names SQLite uses
//     beside it — checks: the whole slice for a plain path, for one under a
//     directory with a space and a non-ASCII component, for one with no
//     extension, and for a relative path
//
// Out of scope:
//   - An empty path. Open rejects one before indexPaths is reached (scenario 6),
//     so a row for it would pin behaviour no caller can produce.
//   - The master journal, whose suffix carries eight random characters.
//     indexPaths spends a paragraph on why it is not here: it exists only for a
//     transaction spanning attached databases, and this package never issues
//     ATTACH.
package storage

import (
	"slices"
	"testing"
)

// TestIndexPaths covers the set of names the refusal and the tightening pass
// share. See scenario 42 in the file header.
//
// It exists because that set is mirrored by hand in three test loops —
// linked_unix_test.go twice and nonregular_unix_test.go once — and the comment
// above one of them says outright that "nothing but this sentence connects the
// two". This is the sentence, made mechanical: a fifth name added to indexPaths
// without being named in those loops is refused in production and untested, and
// now it reddens here instead of going unnoticed.
//
// The same shape as scenario 39, which derives the remediation text from the
// constants it advises on rather than restating them. That one guards a string;
// this one guards a list.
func TestIndexPaths(t *testing.T) {
	t.Parallel()

	t.Run("the walked set is the index and exactly the three names SQLite uses beside it", func(t *testing.T) {
		// Attributes checked: the whole returned slice, per row.
		t.Parallel()

		// The rows are arguments rather than spellings. The two that carry a
		// separator or a dot are what say the suffix is appended to the whole path
		// rather than spliced in before the extension — a mistake that would leave
		// index.db-wal correct and index-wal.db wrong, and no other row would catch
		// it. The relative row records that this function does not care: Open
		// resolves with filepath.Abs long before it gets here.
		tests := []struct {
			name string
			path string
			why  string
		}{
			{
				name: "absolute",
				path: "/data/index.db",
				why:  "the deployed shape",
			},
			{
				name: "spaced-and-non-ascii",
				path: "/Volumes/Filme Über/data/index.db",
				why:  "a mount name the household plausibly has; the suffix goes on the end of the path, not inside it",
			},
			{
				name: "no-extension",
				path: "/data/index",
				why:  "the same proof from the other side: nothing here splits on a dot",
			},
			{
				name: "relative",
				path: "index.db",
				why:  "indexPaths does not resolve, and is not asked to — Open does that before calling",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				want := []string{tt.path, tt.path + "-wal", tt.path + "-shm", tt.path + "-journal"}
				got := indexPaths(tt.path)

				if !slices.Equal(got, want) {
					t.Errorf("indexPaths(%q) = %v, want %v — %s", tt.path, got, want, tt.why)
				}
			})
		}
	})
}
