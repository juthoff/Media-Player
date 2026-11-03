// Tests for internal/library.NewID and ImageID, the two sources of every opaque
// identifier in the index, and for DeriveImageIDKey, which supplies the key
// ImageID refuses to work without.
//
// Two properties matter, and they matter for different reasons. The shape has
// to satisfy the contract's Id pattern, because an identifier reaches a URL
// path and is a thumbnail filename — a separator or a traversal segment in one
// would be a path-handling problem rather than a cosmetic one. And identifiers
// have to be unique, because a collision silently re-points one title's rows at
// another's, including the playback progress a rescan cannot rebuild.
//
// ImageID differs from every other identifier here in being derived rather than
// minted, and that buys the property issue #8 turns on: a rescan can compute the
// identifier of a file's thumbnail from a row it already holds, decide with one
// stat that the work is done, and fork no ffmpeg for a library nobody touched.
// The scenarios below are about what has to be true for that to be sound —
// determinism, and a distinct value for every distinct input.
//
// Package library_test rather than package library: all three functions are
// exported and are the whole subject, so there is nothing here that needs to be
// reached from inside.
//
// Scenarios:
//  1. every prefix produces an identifier matching the contract's pattern —
//     checks: the identifier against ^[A-Za-z0-9_-]{1,64}$, its length, and
//     that it is lowercase
//  2. the identifier carries the prefix it was asked for — checks: the prefix
//     and separator, and that something random follows them
//  3. ten thousand draws collide nowhere — checks: the number of distinct
//     values across all eleven prefixes drawn together
//  4. an empty prefix still yields a legal identifier — checks: the identifier
//     against the contract's pattern
//  5. a derived image identifier is shaped like every other one — checks: the
//     identifier against the contract's pattern and against the exact shape
//     internal/api serves (im_ and 26 characters of lowercase base32), its
//     length, that it is lowercase, that it carries PrefixImage, and that it
//     has no base32 padding
//  6. the same file yields the same identifier every time — checks: the
//     identifier across repeated calls and across an ordinary tuple, an empty
//     one and a non-ASCII path
//  7. each of the five inputs changes the identifier on its own — checks: the
//     identifier against the unchanged tuple's for a moved recipe, library,
//     path, size and modification time, including the zero and negative
//     boundaries of the two numbers
//  8. the inputs are length-prefixed rather than concatenated — checks: that
//     tuples which share their concatenation but split at different places
//     produce different identifiers, for the library-and-path pair and for the
//     recipe-and-library pair
//  9. the key changes the identifier, and DeriveImageIDKey is deterministic —
//     checks: the identifier for one tuple under two different keys, that
//     DeriveImageIDKey returns the same bytes for the same configured value
//     twice, and different bytes for two different configured values
//  10. an unkeyed call is refused rather than minting a well-formed id —
//     checks: ErrNoImageIDKey and an empty identifier for a nil, an empty, a
//     short, a long and a raw-secret key (#355)
//  11. DeriveImageIDKey refuses an empty configured value — checks:
//     ErrNoImageIDKey and a nil key for nil and empty input
//  12. a derived subtitle identifier is shaped like an image one — checks: the
//     identifier against the contract's pattern and against sb_ plus 26
//     characters of lowercase base32, for ordinary, empty and binary content
//  13. a subtitle identifier is a function of its key, recipe and content, and
//     nothing else — checks: the identifier across repeated calls, and against
//     the unchanged tuple's for a moved recipe, moved content (including the
//     empty file against a bare WEBVTT header) and a second key, and that two
//     tuples sharing a concatenation differ, since both inputs are
//     length-prefixed
//  14. an unkeyed subtitle id is refused, and DeriveSubtitleIDKey is its own
//     key — checks: ErrNoSubtitleIDKey and an empty identifier for a nil, a
//     short and a long key, that ValidateSubtitleIDKey applies the same rule,
//     that DeriveSubtitleIDKey returns sha256.Size bytes, the same bytes twice,
//     refuses an empty secret, and differs from DeriveImageIDKey over the same
//     secret
//
// Out of scope:
//   - The quality of crypto/rand. NewID delegates to rand.Text, and a unit test
//     that graded the distribution would be testing the standard library.
//   - The strength of HMAC-SHA256 behind ImageID. What is asserted is that the
//     inputs and the key each reach it distinguishably; that distinct bytes
//     hash distinctly is crypto/hmac and crypto/sha256's claim, not this
//     package's.
//   - Identifier stability across a rescan. That is a property of the storage
//     layer's natural-key lookups rather than of the generator, and it is
//     asserted there — internal/storage/repository_test.go.
//   - That a cached thumbnail is actually found by this identifier, which is
//     internal/scanner's thumbnail_test.go against a real cache directory.
package library_test

import (
	"crypto/sha256"
	"errors"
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

// mintedImageIDPattern is the exact shape ImageID produces: the image prefix,
// a separator and 128 bits as 26 characters of lowercase unpadded base32. It is
// what internal/api checks a requested image id against before opening a file
// (#364), so it is spelled out here the same way contractIDPattern is — as the
// promise the minting side makes, stated independently of the serving side
// that relies on it. The contract's pattern is the superset every identifier
// has to fit; this one is the subset an image id has to be.
var mintedImageIDPattern = regexp.MustCompile(`^im_[a-z2-7]{26}$`)

// mintedSubtitleIDPattern is the shape SubtitleID produces, the subtitle
// counterpart of mintedImageIDPattern: the name a cached WebVTT file is stored
// under, and the shape the operation serving one will hold a request to.
var mintedSubtitleIDPattern = regexp.MustCompile(`^sb_[a-z2-7]{26}$`)

// testImageIDKey is the key every ImageID scenario but TestImageIDKey signs
// with. Fixed and shared, because those scenarios are about the five data
// inputs, not about the key — varying it per call would make a collision
// there indistinguishable from one the key caused. Hashed to sha256.Size
// bytes because that is the only length ImageID accepts.
var testImageIDKey = func() []byte {
	key := sha256.Sum256([]byte("a fixed key these scenarios all sign with"))
	return key[:]
}()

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
	library.PrefixDevice,
	library.PrefixPairing,
	library.PrefixImage,
	library.PrefixSubtitle,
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

// imageInput is one tuple ImageID is derived from, named so that a table row can
// move exactly one field and the failure message can say which.
type imageInput struct {
	// recipe names the extraction parameters the image was produced with.
	recipe string
	// libraryID is the root the file lives under.
	libraryID string
	// relPath is the file's slash-relative path below that root.
	relPath string
	// sizeBytes is the file's size.
	sizeBytes int64
	// modTimeUnixNano is the file's modification time.
	modTimeUnixNano int64
}

// id derives the identifier for this tuple, under testImageIDKey, and fails t
// if ImageID refuses — testImageIDKey is a valid key, so a refusal here is a
// fault in the test rather than a property any scenario is checking.
func (in imageInput) id(t *testing.T) string {
	t.Helper()
	id, err := library.ImageID(testImageIDKey, in.recipe, in.libraryID, in.relPath, in.sizeBytes, in.modTimeUnixNano)
	if err != nil {
		t.Fatalf("ImageID(%+v) = %v, want an identifier", in, err)
	}
	return id
}

// baseImageInput is an ordinary file: a German series episode under a real
// library root, with a plausible size and a modification time in this decade.
// Every case in scenario 7 is this tuple with one field moved.
var baseImageInput = imageInput{
	recipe:          "jpeg-v1",
	libraryID:       "lb_7pu2h4mq3nfk5xvz6a8cdw9jre",
	relPath:         "Der Tatortreiniger (2011)/Staffel 01/01 - Der Fluch.mp4",
	sizeBytes:       1_374_389_534,
	modTimeUnixNano: 1_708_012_345_678_901_234,
}

// TestImageID checks the shape and the sensitivity of a derived thumbnail
// identifier. See the file header for the scenario list.
func TestImageID(t *testing.T) {
	t.Parallel()

	t.Run("a derived image identifier is shaped like every other one", func(t *testing.T) {
		t.Parallel()

		// The shape matters more here than for a minted identifier, because this
		// value is joined onto the cache directory to make a filename. A separator
		// or a traversal segment coming out of the encoder would be a path-handling
		// problem; the base32 alphabet and the absent padding are what rule it out.
		tests := []struct {
			name  string
			input imageInput
		}{
			{
				name:  "an ordinary file",
				input: baseImageInput,
			},
			{
				name:  "every input empty or zero, which no caller means but the signature allows",
				input: imageInput{},
			},
			{
				name: "a non-ASCII path, which is most of this library",
				input: imageInput{
					recipe:    "jpeg-v1",
					libraryID: "lb_7pu2h4mq3nfk5xvz6a8cdw9jre",
					relPath:   "Löwenzahn/Staffel 03/07 - Größenwahn – Teil 1.mp4",
					sizeBytes: 512, modTimeUnixNano: 1,
				},
			},
			{
				name: "a modification time before 1970, which a NAS with a confused clock produces",
				input: imageInput{
					recipe: "jpeg-v1", libraryID: "lb_x", relPath: "Casablanca.mp4",
					sizeBytes: 1, modTimeUnixNano: -1_000_000_000,
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the identifier against the contract's Id
				// pattern and against the exact minted shape, its length, that it
				// is lowercase, that it carries PrefixImage, and that it carries
				// no base32 padding.
				t.Parallel()

				id := tc.input.id(t)

				if !contractIDPattern.MatchString(id) {
					t.Fatalf("ImageID(%+v) = %q, which does not match %s — this value is joined "+
						"onto the cache directory to make a filename", tc.input, id, contractIDPattern)
				}
				// The serving side refuses anything outside this shape, so an
				// ImageID that drifted from it would mint ids nothing can fetch.
				if !mintedImageIDPattern.MatchString(id) {
					t.Fatalf("ImageID(%+v) = %q, which does not match %s — internal/api holds a "+
						"requested image id to exactly this shape", tc.input, id, mintedImageIDPattern)
				}
				if len(id) > 64 {
					t.Errorf("ImageID(%+v) = %q, %d characters; the contract allows at most 64",
						tc.input, id, len(id))
				}
				if id != strings.ToLower(id) {
					t.Errorf("ImageID(%+v) = %q, which is not lowercase; a mixed-case identifier "+
						"is two different filenames on a case-insensitive filesystem", tc.input, id)
				}
				if want := library.PrefixImage + "_"; !strings.HasPrefix(id, want) {
					t.Errorf("ImageID(%+v) = %q, want it to start with %q", tc.input, id, want)
				}
				// Padded base32 would put "=" in a filename and outside the
				// contract's character set, which has none.
				if strings.Contains(id, "=") {
					t.Errorf("ImageID(%+v) = %q, want the unpadded encoding", tc.input, id)
				}
			})
		}
	})

	t.Run("the same file yields the same identifier every time", func(t *testing.T) {
		// Attributes checked: the identifier across repeated calls, for an
		// ordinary tuple, an empty one and a non-ASCII path.
		t.Parallel()

		// This is what makes a rescan of an untouched library free: the scanner
		// recomputes the identifier from the row it already has and finds the cached
		// file by name. An identifier that varied would fork one ffmpeg per file on
		// every scan for ever, which is the whole thing issue #8 was asked to avoid.
		inputs := []imageInput{
			baseImageInput,
			{},
			{recipe: "jpeg-v1", libraryID: "lb_x", relPath: "Löwenzahn/Staffel 03/07 - Größenwahn.mp4",
				sizeBytes: 512, modTimeUnixNano: 1},
		}

		for _, input := range inputs {
			first := input.id(t)
			for range 100 {
				if again := input.id(t); again != first {
					t.Fatalf("ImageID(%+v) returned %q and then %q; a thumbnail whose identifier "+
						"moves is one that is regenerated on every scan", input, first, again)
				}
			}
		}
	})

	t.Run("each of the five inputs changes the identifier on its own", func(t *testing.T) {
		t.Parallel()

		// The recipe is what makes a change to the extraction parameters invalidate
		// every cached image by construction; the other four are what make an edited
		// file get a new frame. An input that did not reach the hash would leave a
		// library serving stale pictures with nothing to tell them apart.
		tests := []struct {
			name  string
			input imageInput
		}{
			{
				name:  "the recipe, which is a change to what the frame looks like",
				input: func() imageInput { in := baseImageInput; in.recipe = "jpeg-v2"; return in }(),
			},
			{
				name:  "the library root, which is the same relative path under a different mount",
				input: func() imageInput { in := baseImageInput; in.libraryID = "lb_other"; return in }(),
			},
			{
				name: "the relative path, which is a renamed file",
				input: func() imageInput {
					in := baseImageInput
					in.relPath = "Der Tatortreiniger (2011)/Staffel 01/02 - Der Fluch.mp4"
					return in
				}(),
			},
			{
				name:  "the size, which is a file replaced by a different encode",
				input: func() imageInput { in := baseImageInput; in.sizeBytes++; return in }(),
			},
			{
				name:  "the size falling to zero, which is a truncated file",
				input: func() imageInput { in := baseImageInput; in.sizeBytes = 0; return in }(),
			},
			{
				name:  "a negative size, which no stat reports but the signature allows",
				input: func() imageInput { in := baseImageInput; in.sizeBytes = -1; return in }(),
			},
			{
				name:  "the modification time, which is a file re-encoded in place",
				input: func() imageInput { in := baseImageInput; in.modTimeUnixNano++; return in }(),
			},
			{
				name:  "the modification time falling to the epoch",
				input: func() imageInput { in := baseImageInput; in.modTimeUnixNano = 0; return in }(),
			},
			{
				name:  "a modification time before the epoch",
				input: func() imageInput { in := baseImageInput; in.modTimeUnixNano = -1; return in }(),
			},
		}

		base := baseImageInput.id(t)
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the identifier against the unchanged tuple's.
				t.Parallel()

				if got := tc.input.id(t); got == base {
					t.Errorf("ImageID(%+v) = %q, the same as for %+v — a cached thumbnail is "+
						"found by this name and nothing else, so an input that does not reach "+
						"the hash is one that never invalidates anything",
						tc.input, got, baseImageInput)
				}
			})
		}
	})

	t.Run("the inputs are length-prefixed rather than concatenated", func(t *testing.T) {
		t.Parallel()

		// Without the length prefix these pairs hash identical bytes, and two
		// distinct files share one cached frame: whichever is scanned second shows
		// the first one's picture. Every pair below has the same concatenation and
		// splits at a different place.
		tests := []struct {
			name  string
			left  imageInput
			right imageInput
		}{
			{
				name:  "the library and the path, which is the pair a scan varies most",
				left:  imageInput{recipe: "jpeg-v1", libraryID: "ab", relPath: "c", sizeBytes: 1, modTimeUnixNano: 2},
				right: imageInput{recipe: "jpeg-v1", libraryID: "a", relPath: "bc", sizeBytes: 1, modTimeUnixNano: 2},
			},
			{
				name:  "the recipe and the library",
				left:  imageInput{recipe: "jpeg-v1", libraryID: "lb_x", relPath: "Casablanca.mp4", sizeBytes: 1, modTimeUnixNano: 2},
				right: imageInput{recipe: "jpeg-v1l", libraryID: "b_x", relPath: "Casablanca.mp4", sizeBytes: 1, modTimeUnixNano: 2},
			},
			{
				name:  "an empty field against the neighbour that absorbed it",
				left:  imageInput{recipe: "", libraryID: "lb_x", relPath: "Casablanca.mp4", sizeBytes: 1, modTimeUnixNano: 2},
				right: imageInput{recipe: "lb_x", libraryID: "", relPath: "Casablanca.mp4", sizeBytes: 1, modTimeUnixNano: 2},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the two identifiers against each other.
				t.Parallel()

				if left, right := tc.left.id(t), tc.right.id(t); left == right {
					t.Errorf("ImageID(%+v) and ImageID(%+v) are both %q — the two tuples share a "+
						"concatenation, so this is the length prefix having gone missing",
						tc.left, tc.right, left)
				}
			})
		}
	})
}

// TestImageIDKey checks that the key is load-bearing, not merely accepted, and
// that neither ImageID nor DeriveImageIDKey will run without a usable one —
// see the file header's scenarios 9 to 11. ADR 0010 makes ImageID's output
// getImage's whole authentication, which holds only if a caller without the
// key cannot predict it; a build that quietly stopped mixing the key in, or
// went on minting under a nil one, would still pass every other scenario in
// this file, since none of them vary it.
func TestImageIDKey(t *testing.T) {
	t.Parallel()

	t.Run("two different keys over one tuple produce different identifiers", func(t *testing.T) {
		// Attributes checked: the identifier for baseImageInput under
		// testImageIDKey against the same tuple under a second key.
		t.Parallel()

		otherKey := sha256.Sum256([]byte("a different fixed key"))
		other, err := library.ImageID(otherKey[:], baseImageInput.recipe,
			baseImageInput.libraryID, baseImageInput.relPath, baseImageInput.sizeBytes,
			baseImageInput.modTimeUnixNano)
		if err != nil {
			t.Fatalf("ImageID() = %v, want an identifier", err)
		}
		if want := baseImageInput.id(t); other == want {
			t.Errorf("ImageID(...) = %q under both keys, want the key to change the identifier", want)
		}
	})

	t.Run("an unkeyed call is refused rather than minting a well-formed id", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			key  []byte
		}{
			{name: "a nil key", key: nil},
			{name: "an empty key", key: []byte{}},
			{name: "a key one byte short", key: make([]byte, 31)},
			{name: "a key one byte long", key: make([]byte, 33)},
			{name: "the raw generated secret rather than the key derived from it",
				key: []byte("dGhpcyBpcyBhIGdlbmVyYXRlZCBzaWduaW5nIGtleSE=")},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error against ErrNoImageIDKey, and that
				// no identifier comes back alongside it.
				t.Parallel()

				id, err := library.ImageID(tc.key, baseImageInput.recipe, baseImageInput.libraryID,
					baseImageInput.relPath, baseImageInput.sizeBytes, baseImageInput.modTimeUnixNano)
				if !errors.Is(err, library.ErrNoImageIDKey) {
					t.Errorf("ImageID(%d-byte key, ...) error = %v, want ErrNoImageIDKey", len(tc.key), err)
				}
				// HMAC zero-pads a short key, so nil, empty and an all-zero key
				// all mint the same id — one anyone holding the tuple can
				// recompute, which is the state ADR 0010 exists to rule out.
				if id != "" {
					t.Errorf("ImageID(%d-byte key, ...) = %q, want no identifier at all", len(tc.key), id)
				}
			})
		}
	})

	t.Run("ValidateImageIDKey is the same rule ImageID applies", func(t *testing.T) {
		// Attributes checked: ValidateImageIDKey's verdict against ImageID's,
		// for a refused key and for testImageIDKey.
		t.Parallel()

		// scanner.New relies on this to judge a key up front; two rules that
		// disagreed would let New accept a key every scan then refuses.
		if err := library.ValidateImageIDKey(nil); !errors.Is(err, library.ErrNoImageIDKey) {
			t.Errorf("ValidateImageIDKey(nil) = %v, want ErrNoImageIDKey", err)
		}
		if err := library.ValidateImageIDKey(testImageIDKey); err != nil {
			t.Errorf("ValidateImageIDKey(a %d-byte key) = %v, want nil", len(testImageIDKey), err)
		}
	})

	t.Run("DeriveImageIDKey refuses an empty configured value", func(t *testing.T) {
		t.Parallel()

		// HKDF over an empty secret and a public info string is a 32-byte key
		// anyone can compute, which ImageID's length check would then accept.
		for _, configured := range [][]byte{nil, {}} {
			// Attributes checked: the error against ErrNoImageIDKey, and the
			// key returned alongside it.
			key, err := library.DeriveImageIDKey(configured)
			if !errors.Is(err, library.ErrNoImageIDKey) {
				t.Errorf("DeriveImageIDKey(%#v) error = %v, want ErrNoImageIDKey", configured, err)
			}
			if key != nil {
				t.Errorf("DeriveImageIDKey(%#v) = %x, want no key", configured, key)
			}
		}
	})

	t.Run("DeriveImageIDKey is deterministic and distinguishes its input", func(t *testing.T) {
		// Attributes checked: two derivations of the same configured value
		// against each other, two derivations of different configured values
		// against each other, and the error return.
		t.Parallel()

		first, err := library.DeriveImageIDKey([]byte("configured signing key text"))
		if err != nil {
			t.Fatalf("DeriveImageIDKey() = %v, want a key", err)
		}
		second, err := library.DeriveImageIDKey([]byte("configured signing key text"))
		if err != nil {
			t.Fatalf("DeriveImageIDKey() = %v, want a key", err)
		}
		if string(first) != string(second) {
			t.Errorf("DeriveImageIDKey() over the same configured value returned two different "+
				"keys (%x, %x), want the same one every time so a rescan finds what a previous "+
				"boot cached", first, second)
		}

		third, err := library.DeriveImageIDKey([]byte("a different configured signing key"))
		if err != nil {
			t.Fatalf("DeriveImageIDKey() = %v, want a key", err)
		}
		if string(first) == string(third) {
			t.Error("DeriveImageIDKey() over two different configured values returned the same " +
				"key, want them to differ")
		}
	})
}

// testSubtitleIDKey is the key the SubtitleID scenarios sign with, fixed for
// the reason testImageIDKey is, and a different value so that a SubtitleID
// which quietly reached for the image key's derivation would not pass by
// coincidence.
var testSubtitleIDKey = func() []byte {
	key := sha256.Sum256([]byte("a fixed key the subtitle scenarios sign with"))
	return key[:]
}()

// webvttContent is an ordinary conversion result: a WebVTT header and two cues,
// the shape ffmpeg writes for a short SRT.
const webvttContent = "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nGuten Tag.\n\n00:00:03.000 --> 00:00:04.000\nAuf Wiedersehen.\n"

// subtitleID derives the identifier for content under testSubtitleIDKey and
// the given recipe, failing t on a refusal — the key is valid, so a refusal is
// a fault in the test rather than a property any scenario checks.
func subtitleID(t *testing.T, recipe string, content []byte) string {
	t.Helper()
	id, err := library.SubtitleID(testSubtitleIDKey, recipe, content)
	if err != nil {
		t.Fatalf("SubtitleID(%q, %d bytes) = %v, want an identifier", recipe, len(content), err)
	}
	return id
}

// TestSubtitleID checks the shape and the sensitivity of a derived subtitle
// identifier, and that it is keyed under a key of its own. See the file
// header's scenarios 12 to 14. Unlike an image id it is derived from the
// converted bytes rather than from the source file's identity, so what has to
// hold is that the same WebVTT yields the same name under one key and that no
// one without the key can compute it from a public subtitle file.
func TestSubtitleID(t *testing.T) {
	t.Parallel()

	t.Run("a derived subtitle identifier is shaped like an image one", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			content []byte
		}{
			{name: "an ordinary conversion result", content: []byte(webvttContent)},
			{name: "an empty file, which no caller means but the signature allows", content: nil},
			{name: "a bare header, which is a track with no cues", content: []byte("WEBVTT\n\n")},
			{name: "binary content, which a hash must not care about", content: []byte{0, 255, 10, 13, 0}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the identifier against the contract's Id
				// pattern and the minted subtitle shape, its prefix, and that it
				// carries no padding.
				t.Parallel()

				id := subtitleID(t, "webvtt-v1", tc.content)
				if !contractIDPattern.MatchString(id) {
					t.Fatalf("SubtitleID(%d bytes) = %q, which does not match %s — this value is "+
						"joined onto the cache directory to make a filename", len(tc.content), id, contractIDPattern)
				}
				if !mintedSubtitleIDPattern.MatchString(id) {
					t.Fatalf("SubtitleID(%d bytes) = %q, which does not match %s", len(tc.content), id, mintedSubtitleIDPattern)
				}
				if want := library.PrefixSubtitle + "_"; !strings.HasPrefix(id, want) {
					t.Errorf("SubtitleID() = %q, want it to start with %q", id, want)
				}
				if strings.Contains(id, "=") {
					t.Errorf("SubtitleID() = %q, want the unpadded encoding", id)
				}
			})
		}
	})

	t.Run("a subtitle identifier is a function of its key, recipe and content, and nothing else", func(t *testing.T) {
		t.Parallel()

		// A rescan finds a converted sidecar by the name its row holds, and two
		// identical sidecars beside two films share one cached file: both rest on
		// the same bytes always minting the same name.
		base := subtitleID(t, "webvtt-v1", []byte(webvttContent))
		for range 100 {
			if again := subtitleID(t, "webvtt-v1", []byte(webvttContent)); again != base {
				t.Fatalf("SubtitleID() returned %q and then %q for the same content", base, again)
			}
		}

		tests := []struct {
			name    string
			recipe  string
			content []byte
		}{
			{name: "the recipe, which is a change to what the output looks like", recipe: "webvtt-v2", content: []byte(webvttContent)},
			{name: "one changed byte of cue text", recipe: "webvtt-v1", content: []byte(strings.Replace(webvttContent, "Tag", "Tat", 1))},
			{name: "a trailing byte appended", recipe: "webvtt-v1", content: []byte(webvttContent + "\n")},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the identifier against the unchanged
				// tuple's.
				t.Parallel()

				if got := subtitleID(t, tc.recipe, tc.content); got == base {
					t.Errorf("SubtitleID(%q, changed content) = %q, the same as the unchanged tuple's", tc.recipe, got)
				}
			})
		}

		t.Run("the empty file against a bare header", func(t *testing.T) {
			// Attributes checked: the two identifiers against each other, for
			// the two smallest contents a conversion can produce.
			t.Parallel()

			if empty, header := subtitleID(t, "webvtt-v1", nil), subtitleID(t, "webvtt-v1", []byte("WEBVTT")); empty == header {
				t.Errorf("SubtitleID() = %q for both an empty file and a bare WEBVTT header", empty)
			}
		})

		t.Run("the recipe and the content are length-prefixed rather than concatenated", func(t *testing.T) {
			// Attributes checked: the two identifiers against each other for a
			// pair sharing one concatenation.
			t.Parallel()

			if left, right := subtitleID(t, "webvtt-v1W", []byte("EBVTT")), subtitleID(t, "webvtt-v1", []byte("WEBVTT")); left == right {
				t.Errorf("SubtitleID() = %q for two tuples that share a concatenation — the length prefix has gone missing", left)
			}
		})

		t.Run("a second key moves the identifier", func(t *testing.T) {
			// Attributes checked: the identifier under testSubtitleIDKey against
			// the same content under another key.
			t.Parallel()

			otherKey := sha256.Sum256([]byte("a different fixed key"))
			other, err := library.SubtitleID(otherKey[:], "webvtt-v1", []byte(webvttContent))
			if err != nil {
				t.Fatalf("SubtitleID() = %v, want an identifier", err)
			}
			if other == base {
				t.Errorf("SubtitleID() = %q under both keys, want the key to change the identifier — a plain "+
					"hash would let anyone holding a public subtitle file confirm the household owns the title", base)
			}
		})
	})

	t.Run("an unkeyed subtitle id is refused, and DeriveSubtitleIDKey is its own key", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			key  []byte
		}{
			{name: "a nil key", key: nil},
			{name: "a key one byte short", key: make([]byte, 31)},
			{name: "a key one byte long", key: make([]byte, 33)},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the error against ErrNoSubtitleIDKey, that
				// no identifier comes back, and ValidateSubtitleIDKey's verdict.
				t.Parallel()

				id, err := library.SubtitleID(tc.key, "webvtt-v1", []byte(webvttContent))
				if !errors.Is(err, library.ErrNoSubtitleIDKey) {
					t.Errorf("SubtitleID(%d-byte key) error = %v, want ErrNoSubtitleIDKey", len(tc.key), err)
				}
				if id != "" {
					t.Errorf("SubtitleID(%d-byte key) = %q, want no identifier at all", len(tc.key), id)
				}
				if err := library.ValidateSubtitleIDKey(tc.key); !errors.Is(err, library.ErrNoSubtitleIDKey) {
					t.Errorf("ValidateSubtitleIDKey(%d-byte key) = %v, want ErrNoSubtitleIDKey", len(tc.key), err)
				}
			})
		}
		if err := library.ValidateSubtitleIDKey(testSubtitleIDKey); err != nil {
			t.Errorf("ValidateSubtitleIDKey(a %d-byte key) = %v, want nil", len(testSubtitleIDKey), err)
		}

		t.Run("DeriveSubtitleIDKey refuses an empty configured value", func(t *testing.T) {
			// Attributes checked: the error against ErrNoSubtitleIDKey and the
			// key returned alongside it, for nil and empty input.
			t.Parallel()

			for _, configured := range [][]byte{nil, {}} {
				key, err := library.DeriveSubtitleIDKey(configured)
				if !errors.Is(err, library.ErrNoSubtitleIDKey) {
					t.Errorf("DeriveSubtitleIDKey(%#v) error = %v, want ErrNoSubtitleIDKey", configured, err)
				}
				if key != nil {
					t.Errorf("DeriveSubtitleIDKey(%#v) = %x, want no key", configured, key)
				}
			}
		})

		t.Run("DeriveSubtitleIDKey is deterministic, the right length, and not the image key", func(t *testing.T) {
			// Attributes checked: the key's length against sha256.Size, two
			// derivations of one secret against each other, and the subtitle
			// key against the image key derived from the same secret.
			t.Parallel()

			secret := []byte("configured signing key text")
			first, err := library.DeriveSubtitleIDKey(secret)
			if err != nil {
				t.Fatalf("DeriveSubtitleIDKey() = %v, want a key", err)
			}
			if len(first) != sha256.Size {
				t.Errorf("DeriveSubtitleIDKey() returned %d bytes, want %d", len(first), sha256.Size)
			}
			second, err := library.DeriveSubtitleIDKey(secret)
			if err != nil {
				t.Fatalf("DeriveSubtitleIDKey() = %v, want a key", err)
			}
			if string(first) != string(second) {
				t.Errorf("DeriveSubtitleIDKey() over the same secret returned two different keys (%x, %x)", first, second)
			}
			// A subtitle id and an image id are two capabilities; one key for
			// both would make holding the one derivation a shortcut to the other.
			image, err := library.DeriveImageIDKey(secret)
			if err != nil {
				t.Fatalf("DeriveImageIDKey() = %v, want a key", err)
			}
			if string(first) == string(image) {
				t.Error("DeriveSubtitleIDKey() and DeriveImageIDKey() over the same secret returned the same key, want them to differ")
			}
		})
	})
}
