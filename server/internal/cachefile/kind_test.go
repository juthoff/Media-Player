// Tests for the layout of the two caches: the name an id is stored under, the
// id a listed name is read back as, the pattern for half-written entries, and
// the word each cache is called by.
//
// Package cachefile_test: everything under test is exported, and the ids come
// from internal/library's real minters, so a shape the minters moved away from
// reddens here before a scan mints an id no handler serves.
//
// The extensions, the prefixes and the two globs are written out as literals
// rather than read from the package: they are what is on disk in every existing
// cache, and a test that derived them would agree with whatever the package
// said.
//
// Scenarios:
//  1. a minted id is named by the id and the cache's extension — checks, for an
//     image id and a subtitle id from the real minters: the name against the
//     literal id plus ".jpg" or ".vtt", and that the name is reported valid
//  2. an id that is not the minted shape gets no name — checks, per cache, the
//     empty name and the false verdict for: an empty id, the other cache's
//     minted id, an id one character short and one long, an upper-cased id and
//     one with a single capital, a separator out of the cache and one inside
//     the id, the two dot segments, a dot in place of a character, a digit
//     outside base32, a hyphen, a non-ASCII letter, an embedded NUL, a
//     trailing newline, the id with its extension already appended, and the
//     prefix without its underscore
//  3. a Kind that names no cache names nothing — checks, for the zero Kind and
//     an undeclared value given a minted id: no name, no entry id, an empty
//     noun and an empty glob that matches neither a finished nor a temporary
//     name
//  4. a listed name is read back by prefix and extension alone — checks, per
//     cache, the id and verdict EntryID returns for: the name of a minted id,
//     a name whose digest is the wrong width, a half-written entry, the other
//     cache's entry, the right prefix under the other extension, a name with
//     no underscore after the prefix, an unrelated file, and the bare
//     extension
//  5. the temp glob matches a half-written entry and nothing finished —
//     checks, per cache: the pattern against its literal, that it matches the
//     entry name followed by a dot and digits, and that it matches neither the
//     finished entry nor the other cache's half-written one
//  6. each cache has its word — checks: Noun against "thumbnail" and
//     "subtitle"
//
// Out of scope:
//   - That the scanner's writer appends the dot and digits the glob expects,
//     which internal/scanner's thumbnailcache_internal_test.go pins against the
//     real createTemp.
//   - That a scan and a request agree end to end, which internal/scanner's
//     cacheserve_test.go covers with a real scan and the real handler.
package cachefile_test

import (
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/cachefile"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// cacheUnderTest is one cache with a real id of its own and the literals its
// layout is expected to produce.
type cacheUnderTest struct {
	// name titles the cache in subtest names.
	name string
	// kind is the cache.
	kind cachefile.Kind
	// id is an id this cache's minter produced.
	id string
	// otherID is an id the other cache's minter produced.
	otherID string
	// extension is what an entry's name is expected to end in.
	extension string
	// otherExtension is the other cache's.
	otherExtension string
	// glob is the expected temp glob, written out.
	glob string
	// noun is the expected word for the cache.
	noun string
}

// cachesUnderTest mints one id per cache with the real minters and returns the
// two caches, each knowing the other's id and extension.
func cachesUnderTest(t *testing.T) []cacheUnderTest {
	t.Helper()

	key := sha256.Sum256([]byte("a fixed key the layout scenarios mint with"))
	image, err := library.ImageID(key[:], "recipe", "lb_films", "Casablanca.mp4", 1024, 1700000000)
	if err != nil {
		t.Fatalf("library.ImageID() = %v, want an id", err)
	}
	subtitle, err := library.SubtitleID(key[:], "recipe", []byte("WEBVTT\n\ncue"))
	if err != nil {
		t.Fatalf("library.SubtitleID() = %v, want an id", err)
	}
	return []cacheUnderTest{
		{
			name: "thumbnails", kind: cachefile.Thumbnails, id: image, otherID: subtitle,
			extension: ".jpg", otherExtension: ".vtt", glob: "im_*.jpg.*", noun: "thumbnail",
		},
		{
			name: "subtitles", kind: cachefile.Subtitles, id: subtitle, otherID: image,
			extension: ".vtt", otherExtension: ".jpg", glob: "sb_*.vtt.*", noun: "subtitle",
		},
	}
}

// TestNameOfAMintedID covers scenario 1 of the file header.
func TestNameOfAMintedID(t *testing.T) {
	t.Parallel()

	for _, cache := range cachesUnderTest(t) {
		t.Run(cache.name, func(t *testing.T) {
			// Attributes checked: the name and the verdict.
			t.Parallel()

			name, ok := cache.kind.Name(cache.id)

			if want := cache.id + cache.extension; !ok || name != want {
				t.Errorf("Name(%q) = %q, %t, want %q, true: this is the name every existing cache "+
					"entry already has on disk, so any other answer orphans the whole cache",
					cache.id, name, ok, want)
			}
		})
	}
}

// TestNameRefusesWhatTheMinterDidNotProduce covers scenario 2 of the file
// header.
func TestNameRefusesWhatTheMinterDidNotProduce(t *testing.T) {
	t.Parallel()

	for _, cache := range cachesUnderTest(t) {
		t.Run(cache.name, func(t *testing.T) {
			t.Parallel()

			last := len(cache.id) - 1
			prefixLength := strings.Index(cache.id, "_")
			tests := []struct {
				// name is the subtest's title.
				name string
				// id is what Name is asked about.
				id string
				// why says what the row buys, and goes into the failure message.
				why string
			}{
				{
					name: "an empty id", id: "",
					why: "with the extension appended it would name a file called by the bare extension",
				},
				{
					name: "the other cache's minted id", id: cache.otherID,
					why: "the right width and alphabet under the wrong prefix",
				},
				{
					name: "one character short", id: cache.id[:last],
					why: "128 bits is 26 characters exactly",
				},
				{
					name: "one character long", id: cache.id + "a",
					why: "the minted shape stops at 26 characters after the separator",
				},
				{
					name: "upper-cased", id: strings.ToUpper(cache.id),
					why: "a case-insensitive filesystem would open the lowercase entry for it (#364)",
				},
				{
					name: "one capital in its tail", id: cache.id[:last] + "A",
					why: "a single letter is enough for a second spelling of one entry",
				},
				{
					name: "a separator leading out of the cache", id: "../secret",
					why: "the join that would leave the cache directory",
				},
				{
					name: "a separator in place of a character", id: cache.id[:last-3] + "/" + cache.id[last-2:],
					why: "the minted length with a separator in it names a path below the cache",
				},
				{
					name: "a backslash in place of a character", id: cache.id[:last] + `\`,
					why: "a separator on another platform, and not in the alphabet on any",
				},
				{name: "the current directory", id: ".", why: "a dot segment"},
				{name: "the parent directory", id: "..", why: "the shortest traversal there is"},
				{
					name: "a dot in place of a character", id: cache.id[:last] + ".",
					why: "the alphabet has no dot, which is what keeps every dot segment out",
				},
				{
					name: "a digit base32 does not have", id: cache.id[:last] + "1",
					why: "base32 runs a to z and 2 to 7",
				},
				{
					name: "a hyphen", id: cache.id[:last] + "-",
					why: "the contract's Id pattern admits it and the minter never emits it",
				},
				{
					name: "a non-ASCII letter", id: cache.id[:last-1] + "ä",
					why: "two bytes for two, so only the alphabet is wrong",
				},
				{
					name: "an embedded NUL", id: cache.id[:last] + "\x00",
					why: "a NUL truncates a path in a syscall",
				},
				{
					name: "a trailing newline", id: cache.id + "\n",
					why: "the end of the shape is the end of the string, not the end of a line",
				},
				{
					name: "the id with its extension appended", id: cache.id + cache.extension,
					why: "a file name sent back as an id must not name a file",
				},
				{
					name: "the prefix without its underscore",
					id:   cache.id[:prefixLength] + "a" + cache.id[prefixLength+1:],
					why:  "the same length without the separator is not the minted shape",
				},
			}

			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the name and the verdict.
					t.Parallel()

					if name, ok := cache.kind.Name(tc.id); ok || name != "" {
						t.Errorf("Name(%q) = %q, %t, want no name and false: %s", tc.id, name, ok, tc.why)
					}
				})
			}
		})
	}
}

// TestAKindThatNamesNoCache covers scenario 3 of the file header.
func TestAKindThatNamesNoCache(t *testing.T) {
	t.Parallel()

	caches := cachesUnderTest(t)
	image := caches[0]

	tests := []struct {
		// name is the subtest's title.
		name string
		// kind is the value under test.
		kind cachefile.Kind
	}{
		{name: "the zero Kind", kind: cachefile.Kind(0)},
		{name: "a value past the declared kinds", kind: cachefile.Subtitles + 1},
		{name: "the largest value the type holds", kind: cachefile.Kind(255)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: Name, EntryID, Noun and TempGlob.
			t.Parallel()

			if name, ok := tc.kind.Name(image.id); ok || name != "" {
				t.Errorf("Name(%q) = %q, %t, want no name and false", image.id, name, ok)
			}
			finished := image.id + image.extension
			if id, ok := tc.kind.EntryID(finished); ok || id != "" {
				t.Errorf("EntryID(%q) = %q, %t, want no id and false", finished, id, ok)
			}
			if noun := tc.kind.Noun(); noun != "" {
				t.Errorf("Noun() = %q, want it empty", noun)
			}
			glob := tc.kind.TempGlob()
			if glob != "" {
				t.Errorf("TempGlob() = %q, want it empty", glob)
			}
			for _, entry := range []string{finished, finished + ".4021"} {
				if matched, err := filepath.Match(glob, entry); err != nil || matched {
					t.Errorf("filepath.Match(%q, %q) = %t, %v, want false: a sweep handed this Kind "+
						"must unlink nothing", glob, entry, matched, err)
				}
			}
		})
	}
}

// TestEntryIDReadsANameBackByPrefixAndExtension covers scenario 4 of the file
// header.
func TestEntryIDReadsANameBackByPrefixAndExtension(t *testing.T) {
	t.Parallel()

	for _, cache := range cachesUnderTest(t) {
		t.Run(cache.name, func(t *testing.T) {
			t.Parallel()

			prefixLength := strings.Index(cache.id, "_")
			prefix := cache.id[:prefixLength]
			tests := []struct {
				// name is the subtest's title.
				name string
				// entry is the listed file name.
				entry string
				// wantID is the id expected back, empty when wantOK is false.
				wantID string
				// wantOK is the expected verdict.
				wantOK bool
				// why says what the row buys, and goes into the failure message.
				why string
			}{
				{
					name: "the entry of a minted id", entry: cache.id + cache.extension,
					wantID: cache.id, wantOK: true,
					why: "what every scan writes; the sweep has to be able to ask the index about it",
				},
				{
					name: "an entry whose digest is another width", entry: prefix + "_short" + cache.extension,
					wantID: prefix + "_short", wantOK: true,
					why: "the sweep keeps an entry by what the index names, not by its width, so an " +
						"orphan of a different width is still collected",
				},
				{
					name: "a half-written entry", entry: cache.id + cache.extension + ".4021",
					why: "it ends in digits, not in the extension, so the orphan pass leaves " +
						"it to the litter pass",
				},
				{
					name: "the other cache's entry", entry: cache.otherID + cache.otherExtension,
					why: "another cache's file is not this one's to unlink",
				},
				{
					name: "this cache's id under the other extension", entry: cache.id + cache.otherExtension,
					why: "the extension is half of what makes a name an entry",
				},
				{
					name: "the other cache's id under this extension", entry: cache.otherID + cache.extension,
					why: "the prefix is the other half",
				},
				{
					name: "no underscore after the prefix", entry: prefix + "abc" + cache.extension,
					why: "the prefix alone is two letters any file could start with",
				},
				{
					name: "an unrelated file", entry: "README.txt",
					why: "anything this package did not name is left exactly where it is",
				},
				{
					name: "the bare extension", entry: cache.extension,
					why: "nothing is left to carry the prefix",
				},
				{name: "an empty name", entry: "", why: "no name at all"},
			}

			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					// Attributes checked: the id and the verdict.
					t.Parallel()

					if id, ok := cache.kind.EntryID(tc.entry); ok != tc.wantOK || id != tc.wantID {
						t.Errorf("EntryID(%q) = %q, %t, want %q, %t: %s",
							tc.entry, id, ok, tc.wantID, tc.wantOK, tc.why)
					}
				})
			}
		})
	}
}

// TestTempGlobMatchesOnlyAHalfWrittenEntry covers scenario 5 of the file
// header.
func TestTempGlobMatchesOnlyAHalfWrittenEntry(t *testing.T) {
	t.Parallel()

	for _, cache := range cachesUnderTest(t) {
		t.Run(cache.name, func(t *testing.T) {
			// Attributes checked: the pattern itself and what it matches.
			t.Parallel()

			glob := cache.kind.TempGlob()
			if glob != cache.glob {
				t.Fatalf("TempGlob() = %q, want %q", glob, cache.glob)
			}

			finished := cache.id + cache.extension
			tests := []struct {
				// name is the subtest's title.
				name string
				// entry is the file name matched against the glob.
				entry string
				// want is whether it must match.
				want bool
				// why says what the row buys, and goes into the failure message.
				why string
			}{
				{
					name: "a half-written entry", entry: finished + ".4021", want: true,
					why: "the finished name, a dot and digits is what a write leaves when the process dies",
				},
				{
					name: "a finished entry", entry: finished, want: false,
					why: "the trailing dot is what keeps the litter sweep off the cache itself",
				},
				{
					name:  "the other cache's half-written entry",
					entry: cache.otherID + cache.otherExtension + ".4021",
					want:  false,
					why:   "each cache collects its own residue",
				},
				{
					name: "an unrelated file", entry: "README.txt", want: false,
					why: "a file this package did not name is not litter",
				},
			}

			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					matched, err := filepath.Match(glob, tc.entry)
					if err != nil {
						t.Fatalf("filepath.Match(%q, %q) = %v, want a well-formed pattern", glob, tc.entry, err)
					}
					if matched != tc.want {
						t.Errorf("filepath.Match(%q, %q) = %t, want %t: %s", glob, tc.entry, matched, tc.want, tc.why)
					}
				})
			}
		})
	}
}

// TestNoun covers scenario 6 of the file header.
func TestNoun(t *testing.T) {
	t.Parallel()

	for _, cache := range cachesUnderTest(t) {
		t.Run(cache.name, func(t *testing.T) {
			// Attributes checked: the noun.
			t.Parallel()

			if got := cache.kind.Noun(); got != cache.noun {
				t.Errorf("Noun() = %q, want %q: the word is part of log lines and of the 404 "+
					"message both cache routes answer with", got, cache.noun)
			}
		})
	}
}
