// Tests for internal/streaming.Streamer: what New will build, what Issue hands
// a client, and what Serve does with the token that comes back.
//
// Package streaming_test, from outside. New, Issue, Serve, Grant and the
// sentinels are what internal/api drives, and every scenario here goes through
// that surface — including the ones about openInRoot, which is unexported and
// reached the way a request reaches it: an index row naming something that is
// not a regular file below its root, and a correctly signed token asking for it.
//
// Everything is real rather than stood in for. The index is a migrated SQLite
// file in the test's own temporary directory, the library root is a second
// temporary directory with real files in it, and the tokens are minted by the
// package's own signer. The two seams a stub would exist for — the clock and the
// URL lifetime — are already options on New, so nothing has to be faked.
//
// This file holds the harness the other external test files in this package
// share: the index, the fixture builder, the streamer builder and the request
// helper. ranges_test.go builds its file on all four, and deadline_test.go,
// errors_test.go, resolve_test.go, roots_test.go and unreadable_unix_test.go on
// most of them. The token-format helpers it borrows in return live in
// token_test.go.
//
// Scenarios:
//  1. New refuses what it cannot work without — checks, per bad option: the
//     error, the part of the message naming what is wrong, and that no Streamer
//     came back; then the lifetime that a Grant reports for a zero, a custom
//     and a maximum lifetime, and that Serve plays each grant at the instant
//     it was issued — the maximum one sitting exactly on Verify's bound
//  2. Issue hands back a URL that Serve then plays — checks: the /stream/
//     prefix, Grant.ExpiresAt against the pinned clock and the MaxLifetime cap,
//     the status code, and the bytes on the wire against the bytes on disk
//  3. Issue refuses a title the index does not hold — checks: that an unknown
//     identifier is ErrTitleNotFound, that a known identifier under the wrong
//     item type is too, and that an item type this server does not serve is
//     neither that nor a *NotPlayableError
//  4. Issue refuses a file that cannot be played — checks:
//     NotPlayableError.Reason for a recorded verdict, for a missing one, and
//     for a file that has left the mount; and that the last of those is not
//     ErrFileGone
//  5. a token plays the one title it was minted for — checks: the bytes each of
//     two tokens serves, and that restating a movie's identifier under the
//     episode type resolves nothing
//  6. a server with no signing key fails closed at both ends — checks: that
//     Issue returns ErrUnsigned, that Serve refuses a token forged over an
//     empty key, that it refuses a properly minted one too, and that nothing
//     was written to the response
//  7. a server with a signing key below the minimum fails closed like one with
//     none — checks: that New still returned a Streamer, that Issue returns
//     ErrUnsigned and not ErrKeyTooShort, that Serve returns ErrTokenRejected
//     for a token forged over the configured text, for one forged over the key
//     derived from it and for no token at all, and that nothing was written to
//     the response
//  8. the file behind a token has to be a regular file inside its root —
//     checks, per stored path: that Serve returns ErrFileGone, that no bytes
//     were written, and that the error text names no path
//  9. nothing sensitive reaches the log — checks: that the log holds neither
//     the token, nor the issued URL, nor the library root, nor the stored
//     relative path
//  10. New draws the signing-key floor exactly where NewSigner does — checks,
//     per key length either side of MinSigningKeyBytes: that New returned a
//     Streamer, and whether Issue answers with ErrUnsigned or with a Grant that
//     Serve then plays
//  11. New says nothing about a short signing key — checks: that a debug-level
//     handler recorded no bytes at all while a Streamer was built over a key
//     below the minimum
//  12. a named pipe in place of an indexed file is refused rather than served —
//     checks: ErrFileGone, that no bytes were written, that the error text names
//     no path, and that Serve returned at all rather than parking in open(2).
//     It lives in streamer_unix_test.go, because staging a pipe needs a syscall
//     that is not defined on every GOOS
//  13. Unsigned reports the state Issue and Serve fail closed on — checks, per
//     configured key: Streamer.Unsigned, and the Issue outcome it has to agree
//     with, either ErrUnsigned or a Grant carrying a /stream/ URL
//
// Out of scope:
//   - Range handling and the headers a successful response carries, which are
//     ranges_test.go's subject.
//   - Whether a library row's root is one this boot was configured with, which
//     is roots_test.go's subject. Every scenario here is about a root that is,
//     which is what newStreamer's default Roots keeps true without each of them
//     having to say so.
//   - The write deadline. httptest's ResponseRecorder does not support one, so
//     the attempt is absorbed and there is nothing observable to assert; what
//     is asserted here is that a stream is still served without it.
//   - The status each error becomes. That mapping belongs to internal/api and
//     is asserted there.
package streaming_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// staleSize is the size every fixture writes into the index row, chosen so that
// it is never the size of the file on disk.
//
// Serve reads size and modification time from the descriptor it opened rather
// than from the index, so a wrong row here is not a shortcut: it is what makes
// every range assertion in this package prove where the length came from.
const staleSize = 7

// staleModTime is the modification time every fixture writes into the index
// row, for the same reason as staleSize.
var staleModTime = time.Date(2019, 4, 5, 6, 7, 8, 0, time.UTC)

// ptr returns a pointer to v. The domain types use pointers for everything a
// probe may say nothing about, so a fixture otherwise needs a named variable
// per optional field.
func ptr[T any](v T) *T { return &v }

// discardLogger is a logger that records nothing. New requires one, and only the
// log-hygiene scenario cares what it says.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// openIndex opens a migrated, empty index in the test's own temporary directory
// and closes it when the test ends.
//
// A real SQLite file rather than a fake: the index is embedded, and what Serve
// asks of it — a title, the file it plays from, the root that file lives under —
// is three joins a mock would only prove itself capable of returning.
func openIndex(t *testing.T) *storage.DB {
	t.Helper()

	db, _ := openIndexOnDisk(t)
	return db
}

// openIndexOnDisk opens the same index and returns the file it lives in
// alongside the handle.
//
// The path is what a second connection to the same database needs, and a second
// connection is the only way to write a state internal/storage will not produce:
// its reader pool is opened query_only and its writer is reachable only through
// the repositories. resolve_test.go uses it to stage an index that contradicts
// itself. Cleanup is registered with t.Cleanup because this helper returns long
// before the test does.
func openIndexOnDisk(t *testing.T) (*storage.DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "index.db")
	db, err := storage.Open(t.Context(), storage.Options{
		Path:   path,
		Logger: discardLogger(),
	})
	if err != nil {
		t.Fatalf("opening the index: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("closing the index: %v", err)
		}
	})
	return db, path
}

// seedRoot reconciles one configured library root into the index and returns it
// as stored, identifier and all.
func seedRoot(t *testing.T, db *storage.DB, path string) library.Library {
	t.Helper()

	stored, err := db.Libraries().Sync(t.Context(), []library.Library{{
		Name: "Filme",
		Type: library.TypeMovie,
		Path: path,
	}})
	if err != nil {
		t.Fatalf("seeding a library root: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("Sync returned %d roots, want 1", len(stored))
	}
	return stored[0]
}

// indexFile writes the media_file row a walk and a probe would have left for a
// slash-separated path below a root.
//
// It does not touch the filesystem: what is or is not on the mount is the
// scenario's business, and several of them depend on the index disagreeing with
// it.
func indexFile(t *testing.T, db *storage.DB, root library.Library, relPath string, playable bool, reason *string) library.MediaFile {
	t.Helper()

	stored, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:         root.ID,
		RelativePath:      relPath,
		SizeBytes:         staleSize,
		ModTime:           staleModTime,
		Container:         ptr("mp4"),
		VideoCodec:        ptr("h264"),
		AudioCodec:        ptr("aac"),
		Playable:          playable,
		PlayabilityReason: reason,
		ProbedAt:          ptr(staleModTime),
	})
	if err != nil {
		t.Fatalf("indexing a file: %v", err)
	}
	return stored
}

// indexMovie writes the movie row that plays from a file.
func indexMovie(t *testing.T, db *storage.DB, root library.Library, file library.MediaFile, title string) library.Movie {
	t.Helper()

	stored, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:   root.ID,
		MediaFileID: file.ID,
		Title:       title,
	})
	if err != nil {
		t.Fatalf("indexing a movie: %v", err)
	}
	return stored
}

// newStreamer builds a Streamer, filling in only the logger a scenario has no
// opinion about, plus Roots when the scenario has not said which roots it
// wants trusted.
//
// The signing key is deliberately never defaulted: an empty key is the
// unconfigured server, which is a scenario in this package rather than an
// oversight, so every caller says which one it wants.
//
// Roots defaults to every root already synced into opts.DB, mirroring
// production: main.go always passes streaming.New the same roots it just gave
// LibraryRepo.Sync. A scenario deliberately testing an unconfigured root sets
// Roots itself, which this leaves untouched.
func newStreamer(t *testing.T, opts streaming.Options) *streaming.Streamer {
	t.Helper()

	if opts.Logger == nil {
		opts.Logger = discardLogger()
	}
	if opts.Roots == nil && opts.DB != nil {
		synced, err := opts.DB.Libraries().List(t.Context())
		if err != nil {
			t.Fatalf("listing synced libraries for default Roots: %v", err)
		}
		for _, lib := range synced {
			opts.Roots = append(opts.Roots, lib.Path)
		}
	}
	stream, err := streaming.New(opts)
	if err != nil {
		t.Fatalf("streaming.New() = %v, want a streamer", err)
	}
	return stream
}

// writeUnder writes data at a slash-separated path below root, creating the
// directories above it, and returns the absolute path it wrote.
func writeUnder(t *testing.T, root, relPath string, data []byte) string {
	t.Helper()

	path := filepath.Join(root, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating the directories above %s: %v", relPath, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("writing %s: %v", relPath, err)
	}
	return path
}

// mediaBytes returns n bytes of a deterministic pattern.
//
// The pattern repeats every 65536 bytes rather than every 256, so a range served
// from the wrong offset produces different bytes rather than the same ones
// shifted by a whole period.
func mediaBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i/256 + 7)
	}
	return b
}

// playable is one movie whose file really exists under a library root, together
// with the streamer that serves it.
type playable struct {
	// db is the index behind it, so a scenario can seed a second title or build
	// a second streamer over the same rows.
	db *storage.DB
	// root is the library root as stored, and root.Path is the directory the
	// files are actually in.
	root library.Library
	// file is the indexed media file.
	file library.MediaFile
	// movie is the title in front of it.
	movie library.Movie
	// stream is a streamer over db, signing with testSigningKey and the real
	// clock.
	stream *streaming.Streamer
	// relPath is where the file is stored, as the index holds it.
	relPath string
	// content is exactly what is on disk, which is what a body assertion slices.
	content []byte
}

// seedPlayable writes content at relPath under a fresh root, indexes it as a
// playable file with a movie in front of it, and returns everything a scenario
// needs to play it.
func seedPlayable(t *testing.T, relPath string, content []byte) playable {
	t.Helper()

	db := openIndex(t)
	root := seedRoot(t, db, t.TempDir())
	writeUnder(t, root.Path, relPath, content)

	file := indexFile(t, db, root, relPath, true, nil)
	return playable{
		db:      db,
		root:    root,
		file:    file,
		movie:   indexMovie(t, db, root, file, "Ein Film"),
		stream:  newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)}),
		relPath: relPath,
		content: content,
	}
}

// add seeds a second title into the same library, so a scenario can ask whether
// a token minted for one plays the other.
func (p playable) add(t *testing.T, relPath string, content []byte) library.Movie {
	t.Helper()

	writeUnder(t, p.root.Path, relPath, content)
	return indexMovie(t, p.db, p.root, indexFile(t, p.db, p.root, relPath, true, nil), "Ein zweiter Film")
}

// token issues a URL for the fixture's movie and returns the token out of it.
func (p playable) token(t *testing.T) string {
	t.Helper()

	grant, err := p.stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
	if err != nil {
		t.Fatalf("Issue() = %v, want a grant", err)
	}
	return strings.TrimPrefix(grant.URL, "/stream/")
}

// mintToken signs a token for a title directly, for the scenarios where Issue
// would refuse to mint one: a title whose file the index holds and the mount
// does not.
func mintToken(t *testing.T, itemType library.ItemType, itemID string) string {
	t.Helper()

	token, err := newSigner(t, testSigningKey, nil).Sign(streaming.Claims{
		ItemType:  itemType,
		ItemID:    itemID,
		Device:    streaming.UnpairedDevice,
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("Sign() = %v, want a token", err)
	}
	return token
}

// serve drives one GET at a streamer through httptest and returns what it wrote
// alongside what it returned.
//
// The request carries the test's own context, so a scenario that outlives its
// test cannot go on querying the index behind it.
func serve(t *testing.T, stream *streaming.Streamer, token string, header http.Header) (*httptest.ResponseRecorder, error) {
	t.Helper()

	r := httptest.NewRequest(http.MethodGet, "/stream/"+token, nil).WithContext(t.Context())
	for name, values := range header {
		for _, value := range values {
			r.Header.Add(name, value)
		}
	}
	rec := httptest.NewRecorder()
	return rec, stream.Serve(rec, r, token)
}

// TestStreamer checks what a Streamer issues and what it serves. See the file
// header for the scenario list.
func TestStreamer(t *testing.T) {
	t.Parallel()

	t.Run("New refuses what it cannot work without", func(t *testing.T) {
		t.Parallel()

		db := openIndex(t)

		tests := []struct {
			name string
			opts streaming.Options
			// want is the part of the message that has to name what is wrong, so
			// that an operator reading a startup failure knows which option it was.
			want string
		}{
			{
				name: "no index, which every title is resolved through",
				opts: streaming.Options{Logger: discardLogger()},
				want: "index",
			},
			{
				name: "no logger",
				opts: streaming.Options{DB: db},
				want: "logger",
			},
			{
				name: "a lifetime past the cap the contract puts on it",
				opts: streaming.Options{DB: db, Logger: discardLogger(), Lifetime: streaming.MaxLifetime + time.Nanosecond},
				want: "exceeds",
			},
			{
				name: "a negative lifetime, which would mint URLs that never work",
				opts: streaming.Options{DB: db, Logger: discardLogger(), Lifetime: -time.Second},
				want: "negative",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the returned error and its message, and that no
				// Streamer came back with it.
				t.Parallel()

				stream, err := streaming.New(tc.opts)
				if err == nil {
					t.Fatal("New() = nil, want an error")
				}
				if stream != nil {
					t.Error("New() returned a streamer alongside the error")
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("New() = %v, want the message to mention %q", err, tc.want)
				}
			})
		}

		// The lifetimes New does accept, read back off the expiry a Grant reports.
		// A pinned clock is what makes that an equality rather than a range.
		now := time.Date(2026, 3, 1, 20, 30, 0, 0, time.UTC)
		lifetimes := []struct {
			name     string
			lifetime time.Duration
			// subSecond moves the pinned clock off a whole second, which is where
			// Issue's rounding of the expiry decides whether Verify accepts it.
			subSecond time.Duration
			want      time.Duration
		}{
			{name: "zero, which means the default", lifetime: 0, want: streaming.DefaultLifetime},
			{name: "a lifetime of its own", lifetime: 90 * time.Second, want: 90 * time.Second},
			{name: "exactly the cap, which is inside it", lifetime: streaming.MaxLifetime, want: streaming.MaxLifetime},
			{
				name:      "exactly the cap from a clock half a second past, which rounds down onto the bound",
				lifetime:  streaming.MaxLifetime,
				subSecond: 500 * time.Millisecond,
				want:      streaming.MaxLifetime,
			},
		}

		for _, tc := range lifetimes {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Grant.ExpiresAt against the pinned clock, and
				// the status Serve writes for that grant at the instant it was issued.
				t.Parallel()

				issuedAt := now.Add(tc.subSecond)
				p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))
				stream := newStreamer(t, streaming.Options{
					DB:         p.db,
					SigningKey: []byte(testSigningKey),
					Lifetime:   tc.lifetime,
					Now:        func() time.Time { return issuedAt },
				})

				grant, err := stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
				if err != nil {
					t.Fatalf("Issue() = %v, want a grant", err)
				}
				if want := now.Add(tc.want); !grant.ExpiresAt.Equal(want) {
					t.Errorf("Grant.ExpiresAt = %s, want %s", grant.ExpiresAt, want)
				}

				// Verify bounds how far ahead an expiry may lie, so a URL issued at
				// the full cap sits exactly on that bound and must still play.
				rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
				if err != nil {
					t.Fatalf("Serve() = %v, want the file", err)
				}
				if rec.Code != http.StatusOK {
					t.Errorf("Serve() wrote %d, want %d", rec.Code, http.StatusOK)
				}
			})
		}
	})

	t.Run("Issue hands back a URL that Serve then plays", func(t *testing.T) {
		// Attributes checked: the /stream/ prefix on Grant.URL, Grant.ExpiresAt
		// against the pinned clock and the MaxLifetime cap, the status code, and
		// the body against the bytes on disk.
		t.Parallel()

		now := time.Date(2026, 3, 1, 20, 30, 0, 0, time.UTC)
		p := seedPlayable(t, "Ein Film (2019)/Ein Film (2019).mp4", mediaBytes(512))
		stream := newStreamer(t, streaming.Options{
			DB:         p.db,
			SigningKey: []byte(testSigningKey),
			Now:        func() time.Time { return now },
		})

		grant, err := stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
		if err != nil {
			t.Fatalf("Issue() = %v, want a grant", err)
		}
		if !strings.HasPrefix(grant.URL, "/stream/") {
			t.Errorf("Grant.URL = %q, want it rooted at the contract's /stream/", grant.URL)
		}
		// The window is open at the near end and closed at the far one: a URL that
		// has already expired is useless, and one that outlives the cap is the
		// thing the cap exists to prevent.
		if !grant.ExpiresAt.After(now) {
			t.Errorf("Grant.ExpiresAt = %s, want it after the clock it was minted against (%s)",
				grant.ExpiresAt, now)
		}
		if grant.ExpiresAt.After(now.Add(streaming.MaxLifetime)) {
			t.Errorf("Grant.ExpiresAt = %s, want no later than %s",
				grant.ExpiresAt, now.Add(streaming.MaxLifetime))
		}

		rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the file", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("Serve() wrote %d, want %d", rec.Code, http.StatusOK)
		}
		if !bytes.Equal(rec.Body.Bytes(), p.content) {
			t.Errorf("Serve() wrote %d bytes, want the %d on disk", rec.Body.Len(), len(p.content))
		}
	})

	t.Run("Issue refuses a title the index does not hold", func(t *testing.T) {
		t.Parallel()

		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))

		tests := []struct {
			name     string
			itemType library.ItemType
			itemID   string
			// wantNotFound is whether this is a title that could have existed, as
			// opposed to a kind of title this server does not serve at all.
			wantNotFound bool
		}{
			{
				name:         "an identifier nothing was ever minted for",
				itemType:     library.ItemMovie,
				itemID:       "mv_neverminted00",
				wantNotFound: true,
			},
			{
				name:         "an empty identifier",
				itemType:     library.ItemMovie,
				itemID:       "",
				wantNotFound: true,
			},
			{
				// The type is half the lookup, not decoration: a movie's identifier
				// asked for as an episode resolves nothing.
				name:         "a movie's identifier asked for as an episode",
				itemType:     library.ItemEpisode,
				itemID:       p.movie.ID,
				wantNotFound: true,
			},
			{
				// Unreachable through the API, which validates the type first. It is
				// asserted anyway because the alternative — falling through to a
				// plausible-looking 404 — would hide a programming error behind a
				// status a client is written to expect.
				name:     "a kind of title that cannot be played",
				itemType: library.ItemType("series"),
				itemID:   "sr_dfx3hg2qk7",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: whether the error is ErrTitleNotFound, and
				// whether it is a *NotPlayableError.
				t.Parallel()

				grant, err := p.stream.Issue(t.Context(), tc.itemType, tc.itemID, streaming.UnpairedDevice)
				if err == nil {
					t.Fatalf("Issue() = %+v, want an error", grant)
				}
				if got := errors.Is(err, streaming.ErrTitleNotFound); got != tc.wantNotFound {
					t.Errorf("errors.Is(%v, ErrTitleNotFound) = %t, want %t", err, got, tc.wantNotFound)
				}

				var notPlayable *streaming.NotPlayableError
				if errors.As(err, &notPlayable) {
					t.Errorf("Issue() = %v, want an error that is not a *NotPlayableError — "+
						"nothing was looked at on the mount", err)
				}
				if grant != (streaming.Grant{}) {
					t.Errorf("Issue() returned %+v alongside the error", grant)
				}
			})
		}
	})

	t.Run("Issue refuses a file that cannot be played", func(t *testing.T) {
		t.Parallel()

		// Checked at issue time rather than at play time, which the contract asks
		// for twice over: a client should never hand a dead URL to a video element.
		tests := []struct {
			name string
			// playable and reason are the row the last probe left behind.
			playable bool
			reason   *string
			// onDisk is whether the bytes are still where the index says they are.
			onDisk bool
			// wantReason is the sentence the client is given, which names no path.
			wantReason string
		}{
			{
				name:       "a file the probe ruled out, with the verdict it recorded",
				reason:     ptr("unsupported audio codec: ac3"),
				wantReason: "unsupported audio codec: ac3",
				onDisk:     true,
			},
			{
				name:       "a file ruled out by something that recorded no verdict",
				reason:     nil,
				wantReason: "the file cannot be played directly",
				onDisk:     true,
			},
			{
				name:       "a playable file that has since left the mount",
				playable:   true,
				onDisk:     false,
				wantReason: "the file is no longer on the mount",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: NotPlayableError.Reason, that the error is not
				// ErrFileGone, and that no Grant came back.
				t.Parallel()

				const relPath = "Ein Film (2019).mp4"
				db := openIndex(t)
				root := seedRoot(t, db, t.TempDir())
				if tc.onDisk {
					writeUnder(t, root.Path, relPath, mediaBytes(64))
				}
				file := indexFile(t, db, root, relPath, tc.playable, tc.reason)
				movie := indexMovie(t, db, root, file, "Ein Film")
				stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

				grant, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
				var notPlayable *streaming.NotPlayableError
				if !errors.As(err, &notPlayable) {
					t.Fatalf("Issue() = %v, want a *NotPlayableError", err)
				}
				if notPlayable.Reason != tc.wantReason {
					t.Errorf("NotPlayableError.Reason = %q, want %q", notPlayable.Reason, tc.wantReason)
				}
				// A vanished file is the contract's 409 on this operation and not the
				// 404 Serve gives for the same condition: the title is indexed, and a
				// client asking for it was not wrong.
				if errors.Is(err, streaming.ErrFileGone) {
					t.Errorf("Issue() = %v, want an error that is not ErrFileGone", err)
				}
				if grant != (streaming.Grant{}) {
					t.Errorf("Issue() returned %+v alongside the error", grant)
				}
			})
		}
	})

	t.Run("a token plays the one title it was minted for", func(t *testing.T) {
		// Attributes checked: the bytes each of two tokens serves, and the error
		// for a movie's identifier restated under the episode type.
		t.Parallel()

		// Both tokens come out of Issue rather than being forged, because that is
		// how two of them come to exist: a household playing one film after another
		// holds two valid credentials at once, and each has to open exactly one
		// door.
		first := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(256))
		second := first.add(t, "Ein zweiter Film (2021).mp4", mediaBytes(512))

		secondGrant, err := first.stream.Issue(t.Context(), library.ItemMovie, second.ID, streaming.UnpairedDevice)
		if err != nil {
			t.Fatalf("Issue() = %v, want a grant", err)
		}

		rec, err := serve(t, first.stream, first.token(t), nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the first film", err)
		}
		if !bytes.Equal(rec.Body.Bytes(), first.content) {
			t.Errorf("the first token served %d bytes, want the first film's %d",
				rec.Body.Len(), len(first.content))
		}

		rec, err = serve(t, first.stream, strings.TrimPrefix(secondGrant.URL, "/stream/"), nil)
		if err != nil {
			t.Fatalf("Serve() = %v, want the second film", err)
		}
		if bytes.Equal(rec.Body.Bytes(), first.content) {
			t.Fatal("the second token served the first film's bytes")
		}
		if rec.Body.Len() != 512 {
			t.Errorf("the second token served %d bytes, want the second film's 512", rec.Body.Len())
		}

		// The item type is signed alongside the identifier, so this is the token a
		// forger who somehow held the key still could not use: the two are looked
		// up together, and an episode with a movie's identifier is nothing.
		rec, err = serve(t, first.stream, mintToken(t, library.ItemEpisode, first.movie.ID), nil)
		if !errors.Is(err, streaming.ErrFileGone) {
			t.Errorf("Serve() = %v for a movie identifier signed as an episode, want ErrFileGone",
				err)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("Serve() wrote %d bytes for a refused token, want none", rec.Body.Len())
		}
	})

	t.Run("a server with no signing key fails closed at both ends", func(t *testing.T) {
		// Attributes checked: that Issue returns ErrUnsigned, that Serve refuses a
		// token forged over an empty key and a properly minted one alike, and that
		// nothing was written to the response.
		t.Parallel()

		// This is the load-bearing branch. An HMAC over an empty key is a perfectly
		// valid HMAC, so a server that fell back to one would accept tokens minted
		// by anyone who knows this format — while looking, from the outside,
		// exactly like a working server. NewSigner will not mint that token, so the
		// test assembles it from the wire format itself.
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))
		unsigned := newStreamer(t, streaming.Options{DB: p.db})

		grant, err := unsigned.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
		if !errors.Is(err, streaming.ErrUnsigned) {
			t.Errorf("Issue() = %v, want ErrUnsigned", err)
		}
		if grant != (streaming.Grant{}) {
			t.Errorf("Issue() returned %+v alongside the error", grant)
		}

		forged := rawToken(nil, streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    p.movie.ID,
			Device:    streaming.UnpairedDevice,
			ExpiresAt: time.Now().Add(time.Minute),
		})

		tokens := []struct {
			name  string
			token string
		}{
			{name: "a token an outsider minted over the empty key", token: forged},
			{name: "a token this server's real key minted", token: p.token(t)},
			{name: "no token at all", token: ""},
		}

		for _, tc := range tokens {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Serve returns ErrTokenRejected and wrote
				// nothing.
				t.Parallel()

				rec, err := serve(t, unsigned, tc.token, nil)
				if !errors.Is(err, streaming.ErrTokenRejected) {
					t.Errorf("Serve() = %v, want ErrTokenRejected", err)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
				}
			})
		}
	})

	t.Run("a server with a signing key below the minimum fails closed like one with none", func(t *testing.T) {
		t.Parallel()

		// A key too short to sign with costs a deployment its playback and not
		// its boot. The add-on supervisor restarts a container that exits, so
		// refusing to build here would turn a setting a household can correct
		// from the add-on's own form into a restart loop, and would take
		// browsing away from people who could still browse. newStreamer fails
		// the test if New returned an error at all, which is that half of the
		// assertion; everything below is the other half.
		p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))
		short := newStreamer(t, streaming.Options{DB: p.db, SigningKey: []byte(shortSigningKey)})

		grant, err := short.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
		if !errors.Is(err, streaming.ErrUnsigned) {
			t.Errorf("Issue() = %v, want ErrUnsigned — a key that cannot be signed with is no "+
				"more usable than none", err)
		}
		// And ErrKeyTooShort does not travel with it. errors.go states that New
		// collapses that sentinel into a nil signer and that nothing built through
		// New ever sees it; a caller that could match on it here would be able to
		// tell a household's short key from an absent one through a 500, and the
		// api package would have a second condition to render.
		if errors.Is(err, streaming.ErrKeyTooShort) {
			t.Errorf("Issue() = %v, want an error that is not ErrKeyTooShort — it is refused at "+
				"construction and must not reach a caller of Issue", err)
		}
		if grant != (streaming.Grant{}) {
			t.Errorf("Issue() returned %+v alongside the error", grant)
		}

		claims := streaming.Claims{
			ItemType:  library.ItemMovie,
			ItemID:    p.movie.ID,
			Device:    streaming.UnpairedDevice,
			ExpiresAt: time.Now().Add(time.Minute),
		}

		// Both forgeries, because an attacker who guesses a seven-character key
		// can compute either MAC: the derivation is public and adds no entropy,
		// so the only thing standing between a short key and a working forged
		// URL is this server declining to hold a signer at all.
		tokens := []struct {
			name  string
			token string
		}{
			{
				name:  "a token an outsider minted over the configured text",
				token: rawToken([]byte(shortSigningKey), claims),
			},
			{
				name:  "a token an outsider minted over the key derived from it",
				token: rawToken(derivedKey(t, shortSigningKey), claims),
			},
			{name: "no token at all", token: ""},
		}

		for _, tc := range tokens {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Serve returns ErrTokenRejected and wrote
				// nothing.
				t.Parallel()

				rec, err := serve(t, short, tc.token, nil)
				if !errors.Is(err, streaming.ErrTokenRejected) {
					t.Errorf("Serve() = %v, want ErrTokenRejected", err)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
				}
			})
		}
	})

	t.Run("the file behind a token has to be a regular file inside its root", func(t *testing.T) {
		t.Parallel()

		// The mount is writable by anyone on the share, so every one of these is a
		// thing that can be true by the time a token is redeemed even though it was
		// not true when the scan indexed the file. All of them are one answer —
		// ErrFileGone, rendered as 404 — because telling a caller holding a valid
		// token which of them it was would say something about the mount they have
		// no business knowing.
		base := t.TempDir()
		root := filepath.Join(base, "library")
		outside := filepath.Join(base, "outside")
		for _, dir := range []string{root, outside} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("creating %s: %v", dir, err)
			}
		}

		secret := filepath.Join(outside, "Geheim.mp4")
		if err := os.WriteFile(secret, mediaBytes(64), 0o644); err != nil {
			t.Fatalf("writing the file outside the root: %v", err)
		}
		writeUnder(t, root, "Ein Film (2019).mp4", mediaBytes(64))
		if err := os.Symlink(secret, filepath.Join(root, "Ausbruch.mp4")); err != nil {
			t.Fatalf("linking out of the root: %v", err)
		}
		if err := os.Symlink("Ein Film (2019).mp4", filepath.Join(root, "Verweis.mp4")); err != nil {
			t.Fatalf("linking inside the root: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, "Staffel 01"), 0o755); err != nil {
			t.Fatalf("creating a directory inside the root: %v", err)
		}

		tests := []struct {
			name    string
			relPath string
		}{
			{
				name:    "a stored path climbing out of the root",
				relPath: "../outside/Geheim.mp4",
			},
			{
				name:    "a stored path that is absolute",
				relPath: secret,
			},
			{
				name:    "a symlink pointing out of the root",
				relPath: "Ausbruch.mp4",
			},
			{
				// Refused although it stays inside: what the scanner indexed and
				// probed was a regular file, and a symlink in its place is a
				// substitution whoever can write to the share made.
				name:    "a symlink pointing back inside the root",
				relPath: "Verweis.mp4",
			},
			{
				name:    "a directory where a file was indexed",
				relPath: "Staffel 01",
			},
			{
				name:    "a path that is not there at all",
				relPath: "Verschwunden.mp4",
			},
		}

		db := openIndex(t)
		stored := seedRoot(t, db, root)
		stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

		for _, tc := range tests {
			movie := indexMovie(t, db, stored, indexFile(t, db, stored, tc.relPath, true, nil), "Ein Film")

			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that Serve returns ErrFileGone, that it wrote
				// no bytes, and that the error text names no path.
				t.Parallel()

				rec, err := serve(t, stream, mintToken(t, library.ItemMovie, movie.ID), nil)
				if !errors.Is(err, streaming.ErrFileGone) {
					t.Fatalf("Serve() = %v, want ErrFileGone", err)
				}
				if rec.Body.Len() != 0 {
					t.Errorf("Serve() wrote %d bytes, want none", rec.Body.Len())
				}
				// The error text reaches the add-on log. A path in it would disclose
				// a fragment of the mount's layout for no gain: the sentence is the
				// same whichever of these it was.
				if strings.Contains(err.Error(), tc.relPath) || strings.Contains(err.Error(), root) {
					t.Errorf("Serve() = %v, want an error naming no path", err)
				}
			})
		}
	})

	t.Run("nothing sensitive reaches the log", func(t *testing.T) {
		// Attributes checked: that the log holds neither the token, nor the issued
		// URL, nor the library root, nor the stored relative path.
		t.Parallel()

		// The LAN runs plain HTTP, and a log file outlives a token by a wide
		// margin: a token that reaches one is a working credential sitting in it
		// long after the five minutes it was meant to live. The root and the stored
		// path are the other two values this package handles and must never
		// disclose. That the buffer is empty today is the expected outcome rather
		// than a gap — this package logs one thing, a write deadline it could not
		// set, and httptest absorbs that case.
		const relPath = "Ein geheimer Ordner/Ein Film (2019).mp4"
		p := seedPlayable(t, relPath, mediaBytes(256))

		var logged bytes.Buffer
		stream := newStreamer(t, streaming.Options{
			DB:         p.db,
			Logger:     slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			SigningKey: []byte(testSigningKey),
		})

		grant, err := stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
		if err != nil {
			t.Fatalf("Issue() = %v, want a grant", err)
		}
		token := strings.TrimPrefix(grant.URL, "/stream/")
		if _, err := serve(t, stream, token, nil); err != nil {
			t.Fatalf("Serve() = %v, want the file", err)
		}
		if _, err := serve(t, stream, "v1.AAAA.AAAA", nil); !errors.Is(err, streaming.ErrTokenRejected) {
			t.Fatalf("Serve() = %v for a token nothing minted, want ErrTokenRejected", err)
		}

		record := logged.String()
		secrets := []struct {
			name  string
			value string
		}{
			{name: "the token", value: token},
			{name: "the issued URL", value: grant.URL},
			{name: "the library root", value: p.root.Path},
			{name: "the stored relative path", value: relPath},
		}
		for _, secret := range secrets {
			if strings.Contains(record, secret.value) {
				t.Errorf("the log contains %s: %s", secret.name, record)
			}
		}
	})

	t.Run("New draws the signing-key floor exactly where NewSigner does", func(t *testing.T) {
		t.Parallel()

		// The keys either side of the floor, one byte apart, driven through New
		// rather than through NewSigner. A threshold that is only ever tested at
		// the constructor below it can move by one — or turn a `<` into a `<=` —
		// without anything above it noticing, and this is the layer at which the
		// consequence is visible: one of these two deployments plays films and
		// the other does not.
		tests := []struct {
			name string
			key  string
			// wantSigned is whether a Streamer over this key can still mint a URL.
			wantSigned bool
		}{
			{
				name: "one byte under the minimum, which is the nearest refusal",
				key:  strings.Repeat("k", streaming.MinSigningKeyBytes-1),
			},
			{
				name:       "exactly the minimum, which is the nearest acceptance",
				key:        strings.Repeat("k", streaming.MinSigningKeyBytes),
				wantSigned: true,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: that New returned a Streamer, Issue's error or
				// Grant.URL, and the bytes Serve then writes for an accepted key.
				t.Parallel()

				p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))
				// newStreamer fails the test if New returned an error at all, which
				// is the first half of every row: neither key is a boot failure.
				stream := newStreamer(t, streaming.Options{DB: p.db, SigningKey: []byte(tc.key)})

				grant, err := stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
				if !tc.wantSigned {
					if !errors.Is(err, streaming.ErrUnsigned) {
						t.Fatalf("Issue() over a key of %d bytes = %v, want ErrUnsigned", len(tc.key), err)
					}
					if grant != (streaming.Grant{}) {
						t.Errorf("Issue() returned %+v alongside the error", grant)
					}
					return
				}

				if err != nil {
					t.Fatalf("Issue() over a key of %d bytes = %v, want a grant: the minimum is a key "+
						"this server signs with", len(tc.key), err)
				}
				if !strings.HasPrefix(grant.URL, "/stream/") {
					t.Errorf("Grant.URL = %q, want it rooted at the contract's /stream/", grant.URL)
				}

				// A Grant is not the assertion on its own: the key at the floor has
				// to sign something the same server then accepts back.
				rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
				if err != nil {
					t.Fatalf("Serve() = %v, want the file", err)
				}
				if !bytes.Equal(rec.Body.Bytes(), p.content) {
					t.Errorf("Serve() wrote %d bytes, want the %d on disk", rec.Body.Len(), len(p.content))
				}
			})
		}
	})

	t.Run("New says nothing about a short signing key", func(t *testing.T) {
		// Attributes checked: that the handler New was given recorded no bytes at
		// all while a Streamer was built over a key below the minimum.
		t.Parallel()

		// streamer.go promises this in as many words: main's startup warning is
		// the single voice on the subject. A second line here would name the same
		// condition in different words, on every boot, and would invite an
		// operator to fix whichever of the two they happened to read — while the
		// warning that carries the two lengths is the one that says what to do.
		// The handler is at debug level so that a record at any level counts.
		var logged bytes.Buffer
		newStreamer(t, streaming.Options{
			DB:         openIndex(t),
			Logger:     slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})),
			SigningKey: []byte(shortSigningKey),
		})

		if logged.Len() != 0 {
			t.Errorf("New() logged %s, want nothing: the startup warning in cmd/mediaserver is the "+
				"single voice on a key that is too short", logged.String())
		}
	})

	t.Run("Unsigned reports the state Issue and Serve fail closed on", func(t *testing.T) {
		t.Parallel()

		// The one piece of the fail-closed state anything outside this package is
		// meant to read (#105), and the api package puts it on getServerInfo. It
		// is asserted against Issue in the same breath rather than on its own,
		// because a report that agrees with nothing is a second source of truth: a
		// monitor has to be told "up and cannot stream" exactly when playback
		// refuses, or reading it is worse than reading nothing.
		//
		// The rows are the same key ladder the floor scenario above walks, both
		// sides of MinSigningKeyBytes included, because Unsigned answers for a
		// short key and an absent one alike and nothing outside would otherwise
		// notice the two parting company.
		tests := []struct {
			name string
			key  string
			// wantUnsigned is whether a Streamer over this key holds no signer,
			// which is also whether Issue refuses every title it is handed.
			wantUnsigned bool
		}{
			{
				name:         "no key at all, which is the unconfigured server",
				wantUnsigned: true,
			},
			{
				name:         "a key an operator typed as though it were a password",
				key:          shortSigningKey,
				wantUnsigned: true,
			},
			{
				name:         "one byte under the minimum, which is the nearest refusal",
				key:          strings.Repeat("k", streaming.MinSigningKeyBytes-1),
				wantUnsigned: true,
			},
			{
				name: "exactly the minimum, which is the nearest acceptance",
				key:  strings.Repeat("k", streaming.MinSigningKeyBytes),
			},
			{
				name: "a key of a reasonable length, which is the working server",
				key:  testSigningKey,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: Streamer.Unsigned, and the Issue outcome it has
				// to agree with — ErrUnsigned, or a Grant carrying a /stream/ URL.
				t.Parallel()

				p := seedPlayable(t, "Ein Film (2019).mp4", mediaBytes(64))
				stream := newStreamer(t, streaming.Options{DB: p.db, SigningKey: []byte(tc.key)})

				if got := stream.Unsigned(); got != tc.wantUnsigned {
					t.Errorf("Unsigned() over a key of %d bytes = %t, want %t", len(tc.key), got, tc.wantUnsigned)
				}

				grant, err := stream.Issue(t.Context(), library.ItemMovie, p.movie.ID, streaming.UnpairedDevice)
				if tc.wantUnsigned {
					if !errors.Is(err, streaming.ErrUnsigned) {
						t.Fatalf("Issue() = %v, want ErrUnsigned: Unsigned() reports this server cannot "+
							"sign, and the two have to be the same condition", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("Issue() = %v, want a grant: Unsigned() reports this server can sign, and "+
						"the two have to be the same condition", err)
				}
				if !strings.HasPrefix(grant.URL, "/stream/") {
					t.Errorf("Grant.URL = %q, want it rooted at the contract's /stream/", grant.URL)
				}
			})
		}
	})
}
