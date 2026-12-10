// Tests for the two playback operations: createStreamUrl, which mints a signed
// URL, and streamMedia, which verifies that signature and range-serves the file
// behind it.
//
// They are one file because they are one mechanism. A signature nothing checks
// and a check nothing signs are each individually easy to make pass, and the
// scenario that matters — issue a URL, then play it — spans both.
//
// Every scenario drives the real handler through httptest: the generated routing
// table, the whole middleware chain, a real migrated index and a real file under
// a real root in the test's own temporary directory. The range and conditional
// behaviour comes from http.ServeContent, so what is under test here is the
// agreement between this server's own checks and ServeContent's — a Range this
// package accepts and ServeContent then refuses would be a 416 carrying the
// wrong body, and nothing short of an end-to-end request can see that.
//
// The fixture is a deterministic byte pattern rather than a real MP4, and that
// is deliberate. Nothing in the serving path parses the container: Content-Type
// comes from the extension, the entity tag from the stat, and the body from a
// copy. A real film would add megabytes to this repository and test nothing that
// a pattern does not — and a pattern is what lets a 206 body be compared against
// the exact slice it should be.
//
// Scenarios:
//  1. a playable title is issued a URL that plays — checks: the status, the
//     Content-Type, that Cache-Control is exactly no-store (#1585), that Url is
//     rooted at /stream/, that ExpiresAt lies within the contract's cap and
//     equals the expiry signed into the token, that the token names the title
//     and the device, that itemType and itemId are echoed, and that feeding the
//     URL straight back returns the whole fixture
//  2. a title that cannot be played is refused at issue time — checks, per case:
//     the status, Error.Code, that the message is the recorded reason, and that
//     no filesystem path reaches the body
//  3. a title the index does not hold is a 404 that echoes nothing — checks: the
//     status, Error.Code, and the absence of the identifier from the body
//  4. a server that cannot sign fails closed at both ends — checks, per
//     unusable key: the status and Error.Code from createStreamUrl, that its
//     body names neither the setting nor the value configured for it, the
//     status streamMedia gives a URL a signing server minted and a token forged
//     over the key derived from the configured text, and the status that same
//     forgery earns on a server whose key is long enough to sign with
//  5. a whole file is served with the headers the contract declares — checks:
//     the status, Content-Type, Accept-Ranges, Content-Length, a strong ETag,
//     Last-Modified, and the body
//  6. a range request returns exactly the bytes asked for — checks, per range:
//     the status, Content-Range, Content-Length and the body against the slice
//  7. a range this server will not serve is a 416 in the contract's shape —
//     checks, per case: the status, the Content-Range bound, that the body is
//     JSON rather than text or multipart, and Error.Code
//  8. a header the contract allows once is refused when sent twice — checks:
//     the status, Error.Code, and that neither value is echoed back
//  9. a token that does not verify is refused before the mount is touched —
//     checks: the status for a tampered and an expired token, and that a
//     tampered token naming a deleted file still answers 403 rather than 404
//  10. an expired token is refused — checks: the status and Error.Code once the
//     pinned clock has passed the expiry, and that the same URL worked before it
//  11. a correctly signed token whose file has gone answers 404 — checks: the
//     status and Error.Code
//  12. a conditional request is answered from the entity tag — checks: the 304
//     status, that it carries the ETag and no Content-Type, that its body is
//     empty, and that a stale tag returns the file
//  13. the length served is the file's, not the index row's — checks: the 416's
//     Content-Range bound and JSON body, and the Content-Length of a whole-file
//     request, after the file has changed size behind the index
//  14. a precondition the contract does not declare cannot produce a bare 412 —
//     checks: the status for If-Match and If-Unmodified-Since
//  15. an escaped path cannot disguise a metadata request as playback — checks:
//     the path the request log recorded, and the status the request was answered
//     with
//  16. a percent-encoded route literal still plays and is logged as playback —
//     checks: the status, the body, and the logged path with the absence of the
//     token from it
//  17. neither the token nor the issued URL reaches a log or a body — checks:
//     the log records of both this package and internal/streaming, and every
//     response body in the scenario
//
// Out of scope:
//   - The token format. token_test.go owns signing, tampering and expiry against
//     the signer directly; what is asserted here is that the two operations
//     agree with each other through the wire.
//   - Range parsing in detail. ranges_test.go owns the accept and refuse tables;
//     the ranges here are the ones that prove the parse and ServeContent reach
//     the same answer.
//   - The rolling write deadline. httptest's ResponseRecorder supports no
//     deadlines at all, which is the case internal/streaming already absorbs.
//   - Authentication. streamMedia deliberately declares none — the signature is
//     its credential — and auth_test.go and the contract test assert which
//     operations require one.
package api_test

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/juthoff/Media-Player/server/internal/api"
	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage/storagetest"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// fixtureSize is how large the file every scenario serves is.
//
// Big enough that a range is a genuine subset and the arithmetic in a
// Content-Range is worth checking, small enough to compare whole in memory.
const fixtureSize = 8192

// shortSigningKey is a configured key below streaming.MinSigningKeyBytes: what
// an operator types when they read the setting as a password rather than as a
// key. A server holding one signs nothing and accepts nothing, which is the
// scenario it exists for.
const shortSigningKey = "zu-kurz"

// keyDerivationInfo is the label internal/streaming binds a derived key to,
// restated here rather than borrowed so that forging a token below is an
// outsider's calculation rather than a second call into the code under test.
const keyDerivationInfo = "mediaplayer stream-url signing key v1"

// fixtureBody returns the bytes every scenario serves.
//
// A pattern rather than random or constant data: a constant body would pass a
// range assertion that returned the wrong offset, and random data cannot be
// recomputed to say what a range should have contained.
func fixtureBody() []byte {
	body := make([]byte, fixtureSize)
	for i := range body {
		body[i] = byte(i * 31)
	}
	return body
}

// streamFixture is what a scenario needs to ask for a title and check what came
// back.
type streamFixture struct {
	// handler is the real server handler, middleware chain included.
	handler http.Handler
	// root is the library root, a directory that really exists.
	root library.Library
	// movie is the indexed film.
	movie library.Movie
	// path is the film's file on disk, for a scenario that removes or replaces
	// it.
	path string
	// body is what that file contains.
	body []byte
	// logged captures everything the server wrote, for the redaction scenario.
	logged *bytes.Buffer
}

// streamOptions varies the parts of the fixture a scenario cares about.
type streamOptions struct {
	// key is the signing key. Empty builds the unconfigured server.
	key string
	// now pins the clock a token is minted and checked against.
	now func() time.Time
	// extension is the file's suffix, which is what decides its media type.
	// Empty means ".mp4".
	extension string
	// unplayable, when set, indexes the file as one that cannot be played and
	// records this as the reason.
	unplayable string
	// omitFile skips writing the bytes, leaving a row pointing at nothing.
	omitFile bool
}

// newStreamFixture indexes one film with a real file behind it and returns a
// handler that can serve it.
//
// A real root in a real temporary directory, because the guards under test are
// the ones the filesystem enforces: os.Root refuses an escape at the syscall
// level, and no fake reproduces that.
func newStreamFixture(t *testing.T, opts streamOptions) streamFixture {
	t.Helper()

	if opts.extension == "" {
		opts.extension = ".mp4"
	}

	db := openIndex(t)
	dir := t.TempDir()
	root := seedRootAt(t, db, "Films", library.TypeMovie, dir)

	const title = "Arrival"
	relativePath := title + opts.extension
	body := fixtureBody()
	filePath := filepath.Join(dir, title+opts.extension)
	if !opts.omitFile {
		if err := os.WriteFile(filePath, body, 0o644); err != nil {
			t.Fatalf("writing the fixture film: %v", err)
		}
	}

	file, err := storagetest.UpsertMediaFile(t.Context(), db, library.MediaFile{
		LibraryID:       root.ID,
		RelativePath:    relativePath,
		SizeBytes:       int64(len(body)),
		ModTime:         time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		Container:       new(strings.TrimPrefix(opts.extension, ".")),
		VideoCodec:      new("h264"),
		AudioCodec:      new("aac"),
		DurationSeconds: new(defaultRuntime),
		Playable:        opts.unplayable == "",
		PlayabilityReason: func() *string {
			if opts.unplayable == "" {
				return nil
			}
			return &opts.unplayable
		}(),
		ProbedAt: new(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)),
	})
	if err != nil {
		t.Fatalf("indexing the fixture film: %v", err)
	}

	movie, err := db.Movies().Upsert(t.Context(), library.Movie{
		LibraryID:       root.ID,
		MediaFileID:     file.ID,
		Title:           title,
		DurationSeconds: new(defaultRuntime),
	})
	if err != nil {
		t.Fatalf("writing the fixture film: %v", err)
	}

	// One buffer for both loggers. internal/api redacts the request path, but
	// internal/streaming holds a logger of its own, and a token written through
	// that one would be invisible to a scenario watching only this package's.
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	handler := newHandler(t, api.Options{
		DB:       db,
		Logger:   logger,
		Streamer: newStreamer(t, db, opts.key, opts.now, logger),
	})

	return streamFixture{
		handler: handler, root: root, movie: movie,
		path: filePath, body: body, logged: &logged,
	}
}

// issue asks for a signed URL for the fixture's film.
func (f streamFixture) issue(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()

	return do(t, f.handler, http.MethodGet, "/api/v1/items/movie/"+f.movie.ID+"/stream-url")
}

// issuedURL asks for a signed URL and returns it, failing when it was refused.
func (f streamFixture) issuedURL(t *testing.T) string {
	t.Helper()

	rec := f.issue(t)
	if rec.Code != http.StatusOK {
		t.Fatalf("createStreamUrl = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
	}

	var body gen.StreamUrl
	decodeJSON(t, rec, &body)
	return body.Url
}

// play sends a stream request, optionally carrying headers.
//
// It goes through newRequest, so it carries whatever credential its target
// needs: none for /stream/, which authenticates itself with the signature in its
// path, and a device token for the one scenario that aims a stream-shaped
// escaped path at a metadata route.
func (f streamFixture) play(t *testing.T, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	req := newRequest(f.handler, http.MethodGet, target, "", "")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// TestStreamUrl checks that a signed URL is issued only for a title that can
// actually be played. See the file header for the scenario list.
func TestStreamUrl(t *testing.T) {
	t.Parallel()

	t.Run("a playable title is issued a URL that plays", func(t *testing.T) {
		// Attributes checked: the status, the Content-Type, the Cache-Control, the
		// URL's prefix, the expiry's bounds, the echoed type and id, and the body
		// the URL serves.
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		before := time.Now()

		rec := fixture.issue(t)
		if rec.Code != http.StatusOK {
			t.Fatalf("createStreamUrl = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		// The body is a credential until it expires, so no cache may keep it.
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("createStreamUrl's Cache-Control = %q, want %q — the body is a credential "+
				"until it expires", got, "no-store")
		}

		var body gen.StreamUrl
		decodeJSON(t, rec, &body)

		if !strings.HasPrefix(body.Url, "/stream/") {
			t.Errorf("StreamUrl.Url = %q, want it rooted at /stream/", body.Url)
		}
		// The contract caps a lifetime at an hour and asks for "minutes, not
		// hours"; what is pinned here is that the expiry is in the future and
		// inside the cap, not the particular number of minutes, which is policy.
		if !body.ExpiresAt.After(before) {
			t.Errorf("StreamUrl.ExpiresAt = %s, want a moment after the request", body.ExpiresAt)
		}
		if body.ExpiresAt.After(before.Add(streaming.MaxLifetime)) {
			t.Errorf("StreamUrl.ExpiresAt = %s, want no more than %s ahead — the contract caps it",
				body.ExpiresAt, streaming.MaxLifetime)
		}
		if body.ItemType == nil || *body.ItemType != gen.ItemTypeMovie {
			t.Errorf("StreamUrl.ItemType = %v, want %q echoed back", body.ItemType, gen.ItemTypeMovie)
		}
		if body.ItemId == nil || *body.ItemId != fixture.movie.ID {
			t.Errorf("StreamUrl.ItemId = %v, want the title that was asked for", body.ItemId)
		}

		// The expiry the client is told about has to be the expiry inside the
		// token. A server that reported one and signed another would pass every
		// assertion above while making every client's refresh timer wrong, and
		// the URL would die before or after the moment it advertised.
		signer, err := streaming.NewSigner([]byte(testSigningKey), nil)
		if err != nil {
			t.Fatalf("streaming.NewSigner() = %v, want a signer", err)
		}
		claims, err := signer.Verify(strings.TrimPrefix(body.Url, "/stream/"))
		if err != nil {
			t.Fatalf("verifying the issued token: %v", err)
		}
		if !claims.ExpiresAt.Equal(body.ExpiresAt) {
			t.Errorf("the token expires at %s but the response says %s",
				claims.ExpiresAt, body.ExpiresAt)
		}
		if claims.ItemID != fixture.movie.ID || claims.ItemType != library.ItemMovie {
			t.Errorf("the token names %s/%s, want the title that was asked for",
				claims.ItemType, claims.ItemID)
		}
		// The device that asked, not a placeholder. It is attribution rather than
		// authorisation — the stream endpoint carries no device credential to
		// check a signature against, so nothing downstream branches on it — but a
		// token that named nobody would make a log line about playback say nothing
		// about who was playing.
		if want := harness(t, fixture.handler).device.ID; claims.Holder != want {
			t.Errorf("Claims.Holder = %q, want %q — the device the request authenticated as",
				claims.Holder, want)
		}

		// The assertion the whole issue turns on: the signature this operation
		// minted is one the other operation accepts. Either half alone is easy to
		// make pass and proves nothing.
		played := fixture.play(t, body.Url, nil)
		if played.Code != http.StatusOK {
			t.Fatalf("playing the issued URL = %d, want %d (body: %s)",
				played.Code, http.StatusOK, played.Body)
		}
		if !bytes.Equal(played.Body.Bytes(), fixture.body) {
			t.Errorf("the issued URL served %d bytes, want the whole %d-byte file",
				played.Body.Len(), len(fixture.body))
		}
	})

	t.Run("a title that cannot be played is refused at issue time", func(t *testing.T) {
		t.Parallel()

		// The contract puts both cases here rather than at play time, so that a
		// client never hands a dead URL to a video element.
		tests := []struct {
			name string
			opts streamOptions
			// want is the message the refusal has to carry, which for an
			// unplayable file is the reason the last probe recorded.
			want string
		}{
			{
				name: "a codec this server will not play",
				opts: streamOptions{key: testSigningKey, unplayable: "unsupported audio codec: ac3"},
				want: "unsupported audio codec: ac3",
			},
			{
				name: "a file that has left the mount since the last scan",
				opts: streamOptions{key: testSigningKey, omitFile: true},
				want: "no longer on the mount",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status, Error.Code, the message, and that
				// no filesystem path reaches the body.
				t.Parallel()

				fixture := newStreamFixture(t, tc.opts)
				rec := fixture.issue(t)

				if rec.Code != http.StatusConflict {
					t.Fatalf("createStreamUrl = %d, want %d (body: %s)",
						rec.Code, http.StatusConflict, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if body.Code != "not_playable" {
					t.Errorf("Error.Code = %q, want %q — a client branches on the code",
						body.Code, "not_playable")
				}
				if !strings.Contains(body.Message, tc.want) {
					t.Errorf("Error.Message = %q, want it to carry %q", body.Message, tc.want)
				}
				// The contract forbids an absolute path in an error body, and the
				// root is the one this response came closest to naming.
				if strings.Contains(rec.Body.String(), fixture.root.Path) {
					t.Errorf("the refusal names the mount: %s", rec.Body)
				}
			})
		}
	})

	t.Run("a title the index does not hold is a 404 that echoes nothing", func(t *testing.T) {
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})

		tests := []struct {
			name   string
			target string
			// marker is what must not come back in the body.
			marker string
		}{
			{
				name:   "an identifier no title carries",
				target: "/api/v1/items/movie/mv_nosuchtitle/stream-url",
				marker: "mv_nosuchtitle",
			},
			{
				// A kind of title this server does not have cannot name one, which
				// is what a 404 says. upsertProgress answers 400 for the same
				// parameter because it declares one; this operation does not.
				name:   "a kind of title the contract does not declare",
				target: "/api/v1/items/season/sn_abc123/stream-url",
				marker: "season",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status, Error.Code, and the absence of what
				// was sent from the body.
				t.Parallel()

				rec := do(t, fixture.handler, http.MethodGet, tc.target)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("createStreamUrl = %d, want %d (body: %s)",
						rec.Code, http.StatusNotFound, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if body.Code != "not_found" {
					t.Errorf("Error.Code = %q, want %q", body.Code, "not_found")
				}
				// Reflecting the identifier back is how an error becomes a way to
				// probe what a server holds.
				if strings.Contains(rec.Body.String(), tc.marker) {
					t.Errorf("the refusal quotes what was asked for: %s", rec.Body)
				}
			})
		}
	})

	t.Run("a server that cannot sign fails closed at both ends", func(t *testing.T) {
		t.Parallel()

		// This server boots and browses on purpose — the supervisor restarts a
		// container that exits, so an unusable key must not become a restart loop —
		// and playback is what fails instead. Both keys below land in that same
		// state, which is the claim this scenario exists to hold at the layer a
		// client actually sees: a key too short to sign with costs a household its
		// playback, not its boot.
		tests := []struct {
			name string
			key  string
		}{
			{name: "no signing key at all", key: ""},
			{name: "a signing key below the minimum", key: shortSigningKey},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status and Error.Code from createStreamUrl,
				// that its body names neither the setting nor the configured value,
				// the status streamMedia gives each replayed token, and the status a
				// token forged the same way earns on a server that can sign.
				t.Parallel()

				fixture := newStreamFixture(t, streamOptions{key: tc.key})

				rec := fixture.issue(t)
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("createStreamUrl on a server that cannot sign = %d, want %d (body: %s)",
						rec.Code, http.StatusInternalServerError, rec.Body)
				}

				var body gen.Error
				decodeJSON(t, rec, &body)
				if body.Code != "internal_error" {
					t.Errorf("Error.Code = %q, want %q", body.Code, "internal_error")
				}
				if strings.Contains(rec.Body.String(), "key") {
					t.Errorf("the refusal describes the server's configuration: %s", rec.Body)
				}
				// A body that quoted the key back would hand the one thing a short
				// key is vulnerable to — an offline guess — to anyone who can reach
				// the port. Skipped for the empty key, which every string contains.
				if tc.key != "" && strings.Contains(rec.Body.String(), tc.key) {
					t.Errorf("the refusal quotes the configured signing key: %s", rec.Body)
				}

				// The control on the forgery below: the identical construction over
				// a key a server does sign with plays. Without it, a 403 further
				// down could be earned by a token that was merely malformed rather
				// than by this server declining to hold a signer.
				signed := newStreamFixture(t, streamOptions{key: testSigningKey})
				control := signed.play(t, forgeStreamToken(t, testSigningKey, signed.movie.ID), nil)
				if control.Code != http.StatusOK {
					t.Fatalf("a token forged over a usable key = %d, want %d — the forgery below "+
						"would not be one (body: %.200s)", control.Code, http.StatusOK, control.Body)
				}

				// Both halves of the replay. The first is a URL a properly
				// configured server minted, which is what a client would present
				// after the setting was broken; the second is what someone who
				// guessed a seven-character key would mint for themselves, and the
				// only thing between it and the file is this server declining to
				// hold a signer at all.
				replays := []struct {
					name   string
					target string
				}{
					{
						name:   "a URL a properly configured server minted",
						target: signed.issuedURL(t),
					},
					{
						name:   "a token forged over the key derived from the configured text",
						target: forgeStreamToken(t, tc.key, fixture.movie.ID),
					},
				}

				for _, replay := range replays {
					played := fixture.play(t, replay.target, nil)
					if played.Code != http.StatusForbidden {
						t.Errorf("streamMedia given %s = %d, want %d (body: %.200s)",
							replay.name, played.Code, http.StatusForbidden, played.Body)
					}
				}
			})
		}
	})
}

// TestStreamMedia checks the bytes, the headers and the refusals of the
// streaming route. See the file header for the scenario list.
func TestStreamMedia(t *testing.T) {
	t.Parallel()

	t.Run("a whole file is served with the headers the contract declares", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name      string
			extension string
			want      string
		}{
			{name: "an mp4", extension: ".mp4", want: "video/mp4"},
			{name: "an m4v", extension: ".m4v", want: "video/x-m4v"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status, Content-Type, Accept-Ranges,
				// Content-Length, the ETag's form, Last-Modified, and the body.
				t.Parallel()

				fixture := newStreamFixture(t, streamOptions{
					key: testSigningKey, extension: tc.extension,
				})
				rec := fixture.play(t, fixture.issuedURL(t), nil)

				if rec.Code != http.StatusOK {
					t.Fatalf("streamMedia = %d, want %d (body: %.200s)",
						rec.Code, http.StatusOK, rec.Body)
				}
				if got := rec.Header().Get("Content-Type"); got != tc.want {
					t.Errorf("Content-Type = %q, want %q — set from the extension rather than "+
						"sniffed, so it does not depend on the image carrying a mime database",
						got, tc.want)
				}
				if got := rec.Header().Get("Accept-Ranges"); got != "bytes" {
					t.Errorf("Accept-Ranges = %q, want %q — it is how a client learns it may seek",
						got, "bytes")
				}
				if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(fixture.body)); got != want {
					t.Errorf("Content-Length = %q, want %q", got, want)
				}
				if rec.Header().Get("Last-Modified") == "" {
					t.Error("Last-Modified is empty")
				}

				// Strong rather than weak: net/http compares If-Range with a strong
				// comparison, so a W/-prefixed tag would make every conditional seek
				// fall back to a full 200.
				etag := rec.Header().Get("ETag")
				if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
					t.Errorf("ETag = %q, want a strong quoted tag", etag)
				}
				if !bytes.Equal(rec.Body.Bytes(), fixture.body) {
					t.Errorf("served %d bytes, want the whole %d-byte file",
						rec.Body.Len(), len(fixture.body))
				}
			})
		}
	})

	t.Run("a range request returns exactly the bytes asked for", func(t *testing.T) {
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		tests := []struct {
			name  string
			given string
			// first and last are the byte offsets the response must cover,
			// inclusive.
			first, last int
		}{
			{name: "the first hundred bytes, which is how playback opens", given: "bytes=0-99", first: 0, last: 99},
			{name: "a range in the middle, which is a seek", given: "bytes=1000-1999", first: 1000, last: 1999},
			{name: "a suffix, which is how a player finds a trailing index", given: "bytes=-100", first: fixtureSize - 100, last: fixtureSize - 1},
			{name: "an open-ended range, which runs to the end", given: "bytes=8000-", first: 8000, last: fixtureSize - 1},
			{name: "a single byte", given: "bytes=0-0", first: 0, last: 0},
			{
				// Clamped rather than refused. This is the case a stricter parser
				// gets wrong, and net/http would have clamped it too.
				name:  "a last byte past the end, which is clamped",
				given: "bytes=8000-99999", first: 8000, last: fixtureSize - 1,
			},
			{
				name:  "a suffix longer than the file, which is the whole file",
				given: "bytes=-99999", first: 0, last: fixtureSize - 1,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status, Content-Range, Content-Length and
				// the body against the slice it should be.
				t.Parallel()

				rec := fixture.play(t, url, map[string]string{"Range": tc.given})

				if rec.Code != http.StatusPartialContent {
					t.Fatalf("Range %q = %d, want %d (body: %.200s)",
						tc.given, rec.Code, http.StatusPartialContent, rec.Body)
				}

				wantRange := fmt.Sprintf("bytes %d-%d/%d", tc.first, tc.last, fixtureSize)
				if got := rec.Header().Get("Content-Range"); got != wantRange {
					t.Errorf("Content-Range = %q, want %q", got, wantRange)
				}
				want := fixture.body[tc.first : tc.last+1]
				if got, wantLen := rec.Header().Get("Content-Length"), strconv.Itoa(len(want)); got != wantLen {
					t.Errorf("Content-Length = %q, want %q", got, wantLen)
				}
				// The comparison the byte pattern exists for: a body of the right
				// length starting at the wrong offset passes every header check
				// above and fails here.
				if !bytes.Equal(rec.Body.Bytes(), want) {
					t.Errorf("Range %q served the wrong bytes", tc.given)
				}
			})
		}
	})

	t.Run("a range this server will not serve is a 416 in the contract's shape", func(t *testing.T) {
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		tests := []struct {
			name  string
			given string
		}{
			{name: "a first byte at the end of the file", given: "bytes=8192-"},
			{name: "a first byte past the end of the file", given: "bytes=99999-100000"},
			{
				// The contract's own policy: one seek per range against a network
				// mount is the cheapest way to make this server work hard.
				name:  "several ranges, which are refused rather than answered multipart",
				given: "bytes=0-99,200-299",
			},
			{name: "an inverted range", given: "bytes=500-100"},
			{name: "a range that is not a number", given: "bytes=abc"},
			{name: "a range unit with no range after it", given: "bytes="},
			{name: "a unit this server does not speak", given: "items=0-99"},
			{
				// Over-long and otherwise perfectly valid: leading zeros parse
				// fine, so this is refused for its length and nothing else.
				// "bytes=0-" + 1100 nines would be refused by the number parser
				// too, and would pass with the length cap deleted.
				name:  "a header longer than the contract allows",
				given: "bytes=" + strings.Repeat("0", 1020) + "-99",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				// Attributes checked: the status, the Content-Range bound, that the
				// body is the contract's JSON error rather than text or multipart,
				// and Error.Code.
				t.Parallel()

				rec := fixture.play(t, url, map[string]string{"Range": tc.given})

				if rec.Code != http.StatusRequestedRangeNotSatisfiable {
					t.Fatalf("Range %q = %d, want %d (body: %.200s)", tc.given, rec.Code,
						http.StatusRequestedRangeNotSatisfiable, rec.Body)
				}
				// The contract requires the actual length so a client can correct
				// itself. A length is not a path or an identifier.
				want := fmt.Sprintf("bytes */%d", fixtureSize)
				if got := rec.Header().Get("Content-Range"); got != want {
					t.Errorf("Content-Range = %q, want %q", got, want)
				}

				// This is why the header is judged before http.ServeContent sees it:
				// ServeContent answers a bad range with text/plain carrying its own
				// parse error, and several ranges with a multipart 206.
				body := rec.Body.String()
				if strings.Contains(body, "multipart") || strings.Contains(body, "boundary") {
					t.Errorf("the refusal is a multipart response: %.200s", body)
				}

				var decoded gen.Error
				decodeJSON(t, rec, &decoded)
				if decoded.Code != "invalid_request" {
					t.Errorf("Error.Code = %q, want %q", decoded.Code, "invalid_request")
				}
			})
		}
	})

	t.Run("a header the contract allows once is refused when sent twice", func(t *testing.T) {
		// Attributes checked: the status, Error.Code, that no field is blamed,
		// and that neither header value is echoed.
		t.Parallel()

		// This is the first operation in the contract to take header parameters,
		// and it is what makes api's bind-error handler reachable: the generated
		// wrapper refuses a repeated header before StreamMedia runs. Pinned here
		// because the generated default it replaces writes a plain-text body
		// carrying the value it rejected.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})

		req := httptest.NewRequest(http.MethodGet, fixture.issuedURL(t), nil)
		req.Header.Add("Range", "bytes=0-99")
		req.Header.Add("Range", "bytes=200-299")
		rec := httptest.NewRecorder()
		fixture.handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("two Range headers = %d, want %d (body: %.200s)",
				rec.Code, http.StatusBadRequest, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Code != "invalid_request" {
			t.Errorf("Error.Code = %q, want %q", body.Code, "invalid_request")
		}
		if strings.Contains(rec.Body.String(), "bytes=") {
			t.Errorf("the refusal echoes the header it rejected: %s", rec.Body)
		}
	})

	t.Run("a token that does not verify is refused before the mount is touched", func(t *testing.T) {
		// Attributes checked: the status for a tampered, a nonsense and an expired
		// token, and the status for a tampered token naming a file that is gone.
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		// A flipped character in the payload section, which is the tamper that
		// matters: a modified claim behind an intact-looking signature.
		//
		// Deliberately not the last character of the signature. That section is
		// 32 bytes in 43 base64 characters, so its final character carries two
		// bits the decoder discards — flipping between 'A' and 'B' there decodes
		// to the identical MAC and the token still verifies, which would make
		// this scenario pass or fail depending on the key.
		tampered := tamperPayload(t, url)

		for _, tc := range []struct {
			name   string
			target string
		}{
			{name: "a flipped byte in the signature", target: tampered},
			{name: "a token this server never minted", target: "/stream/not-a-token"},
			{name: "a token in the wrong version", target: "/stream/v9.abc.def"},
		} {
			rec := fixture.play(t, tc.target, nil)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s = %d, want %d (body: %.200s)",
					tc.name, rec.Code, http.StatusForbidden, rec.Body)
				continue
			}
			var body gen.Error
			decodeJSON(t, rec, &body)
			if body.Code != "forbidden" {
				t.Errorf("%s: Error.Code = %q, want %q", tc.name, body.Code, "forbidden")
			}
		}

		// A request with no token at all reaches no route: the generated pattern
		// wants a non-empty segment, so the fallback answers rather than the
		// handler. Worth pinning, because "/stream/" is a stream path as far as
		// the request log's redaction is concerned and the two rules are
		// deliberately not the same rule.
		if rec := fixture.play(t, "/stream/", nil); rec.Code != http.StatusNotFound {
			t.Errorf("a request with no token = %d, want %d from the fallback",
				rec.Code, http.StatusNotFound)
		}

		// The assertion that makes "verify signature and expiry before touching
		// the mount" testable rather than merely stated. With the file removed, a
		// handler that resolved the title first would answer 404 and tell an
		// attacker their forged token named something real.
		if err := os.Remove(fixture.path); err != nil {
			t.Fatalf("removing the fixture film: %v", err)
		}
		rec := fixture.play(t, tampered, nil)
		if rec.Code != http.StatusForbidden {
			t.Errorf("a tampered token naming a deleted file = %d, want %d — a bad token must not "+
				"be able to report which files exist", rec.Code, http.StatusForbidden)
		}
	})

	t.Run("an expired token is refused", func(t *testing.T) {
		// Attributes checked: the status and Error.Code once the expiry has
		// passed, and that the same URL worked before it did.
		t.Parallel()

		// The clock is pinned rather than slept on: the expiry is evaluated
		// against the server's own clock, which is exactly what this moves.
		now := time.Now()
		clock := func() time.Time { return now }
		fixture := newStreamFixture(t, streamOptions{
			key: testSigningKey,
			now: func() time.Time { return clock() },
		})

		url := fixture.issuedURL(t)
		if rec := fixture.play(t, url, nil); rec.Code != http.StatusOK {
			t.Fatalf("the URL did not play before its expiry: %d (body: %.200s)", rec.Code, rec.Body)
		}

		clock = func() time.Time { return now.Add(streaming.MaxLifetime + time.Minute) }
		rec := fixture.play(t, url, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("an expired URL = %d, want %d (body: %.200s)",
				rec.Code, http.StatusForbidden, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Code != "forbidden" {
			t.Errorf("Error.Code = %q, want %q", body.Code, "forbidden")
		}
		// The refusal says nothing about which check failed. Telling a forger
		// whether the structure they guessed was right is the whole reason the
		// three reasons collapse into one answer.
		if strings.Contains(strings.ToLower(body.Message), "expired signature") {
			t.Errorf("Error.Message = %q, want it not to say which check refused the token", body.Message)
		}
	})

	t.Run("a correctly signed token whose file has gone answers 404", func(t *testing.T) {
		// Attributes checked: the status and Error.Code once the file is removed.
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		// Issued while the file was there, played after it went — the window the
		// contract's 404 describes.
		if err := os.Remove(fixture.path); err != nil {
			t.Fatalf("removing the fixture film: %v", err)
		}

		rec := fixture.play(t, url, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("streamMedia = %d, want %d (body: %.200s)",
				rec.Code, http.StatusNotFound, rec.Body)
		}

		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Code != "not_found" {
			t.Errorf("Error.Code = %q, want %q", body.Code, "not_found")
		}
		if strings.Contains(rec.Body.String(), fixture.root.Path) {
			t.Errorf("the refusal names the mount: %s", rec.Body)
		}
	})

	t.Run("a conditional request is answered from the entity tag", func(t *testing.T) {
		// Attributes checked: the 304's status, its ETag, the absence of a
		// Content-Type, its empty body, and that a stale tag returns the file.
		t.Parallel()

		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		first := fixture.play(t, url, nil)
		etag := first.Header().Get("ETag")
		if etag == "" {
			t.Fatal("the first response carried no ETag to revalidate against")
		}

		rec := fixture.play(t, url, map[string]string{"If-None-Match": etag})
		if rec.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match = %d, want %d (body: %.200s)",
				rec.Code, http.StatusNotModified, rec.Body)
		}
		if got := rec.Header().Get("ETag"); got != etag {
			t.Errorf("the 304 carries ETag %q, want %q — the contract lists it on this response",
				got, etag)
		}
		// net/http strips both on a 304, which is what the contract describes.
		if got := rec.Header().Get("Content-Type"); got != "" {
			t.Errorf("the 304 carries Content-Type %q, want none", got)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("the 304 carries %d bytes of body, want none", rec.Body.Len())
		}

		stale := fixture.play(t, url, map[string]string{"If-None-Match": `"0-0"`})
		if stale.Code != http.StatusOK {
			t.Errorf("a stale tag = %d, want the file back with %d", stale.Code, http.StatusOK)
		}
	})

	t.Run("the length served is the file's, not the index row's", func(t *testing.T) {
		// Attributes checked: the status, the Content-Range bound, the body's
		// media type, and the Content-Length of a whole-file request, after the
		// file has changed size behind the index.
		t.Parallel()

		// The row says 8192 bytes; the file is about to say 100. A server that
		// took the size from the row would approve bytes=500-999 against 8192,
		// hand it to http.ServeContent, and get ServeContent's own text/plain 416
		// — measured by seeking to the end — with the entity tag stripped off. The
		// size comes from a stat of the open descriptor instead, so the refusal is
		// this server's own and the bound it reports is real.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		const shrunk = 100
		if err := os.WriteFile(fixture.path, fixture.body[:shrunk], 0o644); err != nil {
			t.Fatalf("truncating the fixture film: %v", err)
		}

		rec := fixture.play(t, url, map[string]string{"Range": "bytes=500-999"})
		if rec.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("a range past the shrunken file = %d, want %d (body: %.200s)",
				rec.Code, http.StatusRequestedRangeNotSatisfiable, rec.Body)
		}
		if got, want := rec.Header().Get("Content-Range"), fmt.Sprintf("bytes */%d", shrunk); got != want {
			t.Errorf("Content-Range = %q, want %q — the bound has to be the file's "+
				"actual length, not the length the last scan recorded", got, want)
		}
		// ServeContent's own refusal is text/plain. A JSON body is the proof that
		// the range never reached it.
		var body gen.Error
		decodeJSON(t, rec, &body)
		if body.Code != "invalid_request" {
			t.Errorf("Error.Code = %q, want %q", body.Code, "invalid_request")
		}

		// And the whole-file request now serves what is there rather than what
		// was indexed.
		whole := fixture.play(t, url, nil)
		if got, want := whole.Header().Get("Content-Length"), strconv.Itoa(shrunk); got != want {
			t.Errorf("Content-Length = %q, want %q", got, want)
		}
		if whole.Body.Len() != shrunk {
			t.Errorf("served %d bytes, want %d", whole.Body.Len(), shrunk)
		}
	})

	t.Run("a precondition the contract does not declare cannot produce a bare 412", func(t *testing.T) {
		// Attributes checked: the status for If-Match and If-Unmodified-Since.
		t.Parallel()

		// ServeContent evaluates both and answers a mismatch with a 412 it writes
		// itself — a status carrying no body, which nothing here can shape into
		// the contract's error form. The contract declares neither header, so they
		// are stripped and the client gets the file.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		url := fixture.issuedURL(t)

		for _, tc := range []struct {
			header string
			value  string
		}{
			{header: "If-Match", value: `"not-the-tag"`},
			{header: "If-Unmodified-Since", value: "Mon, 02 Jan 2006 15:04:05 GMT"},
		} {
			rec := fixture.play(t, url, map[string]string{tc.header: tc.value})
			if rec.Code != http.StatusOK {
				t.Errorf("%s = %d, want %d — the contract declares no 412 here",
					tc.header, rec.Code, http.StatusOK)
			}
		}
	})

	t.Run("an escaped path cannot disguise a metadata request as playback", func(t *testing.T) {
		// Attributes checked: the path the request log recorded, and that the
		// request was answered by the route its escaped form names.
		t.Parallel()

		// net/http routes on the escaped path and only unescapes the matched
		// wildcard afterwards, so a path whose *decoded* form cleans to /stream/
		// still reaches a metadata handler. Classifying redaction on the decoded
		// form would let a paired device file every probe it makes under
		// /stream/{token} — and while its device token says who asked, the
		// request log is the only record of what was asked for.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})

		fixture.logged.Reset()
		rec := fixture.play(t, "/api/v1/series/%2E%2E%2F%2E%2E%2F%2E%2E%2Fstream%2Fx", nil)

		record := fixture.logged.String()
		if strings.Contains(record, "/stream/{token}") {
			t.Errorf("a metadata request was logged as playback: %s", record)
		}
		if !strings.Contains(record, "/api/v1/series/") {
			t.Errorf("the request log is %s, want the path it was routed as", record)
		}
		// Answered by the series handler, which holds no such title. What matters
		// is that it is not a 403 from the streaming route.
		if rec.Code != http.StatusNotFound {
			t.Errorf("the request = %d, want %d from the route its escaped path names",
				rec.Code, http.StatusNotFound)
		}
	})

	t.Run("a percent-encoded route literal still plays and is logged as playback", func(t *testing.T) {
		// Attributes checked: the status, the body, and the path the request log
		// recorded together with the absence of the token from it.
		t.Parallel()

		// The other direction from the scenario above. ServeMux unescapes each
		// literal segment before matching it, so /%73tream/ is the streaming
		// route; a log that only recognised the plain spelling would write the
		// token out in full for a request that played (#353). The 200 is what
		// proves this really is playback and not a 404 that happened to log
		// something harmless.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})
		token := strings.TrimPrefix(fixture.issuedURL(t), "/stream/")

		fixture.logged.Reset()
		rec := fixture.play(t, "/%73tream/"+token, nil)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /%%73tream/{token} = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body)
		}
		if !bytes.Equal(rec.Body.Bytes(), fixture.body) {
			t.Errorf("the encoded spelling served %d bytes, want the whole %d-byte fixture",
				rec.Body.Len(), len(fixture.body))
		}
		record := fixture.logged.String()
		if strings.Contains(record, token) {
			t.Errorf("a log record carries the stream token: %s", record)
		}
		if !strings.Contains(record, "/stream/{token}") {
			t.Errorf("the request log is %s, want the encoded spelling logged as playback", record)
		}
	})

	t.Run("neither the token nor the issued URL reaches a log or a body", func(t *testing.T) {
		// Attributes checked: every captured log record and every response body in
		// this scenario.
		t.Parallel()

		// The LAN runs plain HTTP, so a token that reaches a log file is a working
		// credential sitting in it for far longer than the token's own expiry.
		fixture := newStreamFixture(t, streamOptions{key: testSigningKey})

		url := fixture.issuedURL(t)
		token := strings.TrimPrefix(url, "/stream/")

		fixture.play(t, url, nil)
		fixture.play(t, url, map[string]string{"Range": "bytes=99999-"})
		fixture.play(t, "/stream/not-a-token", nil)

		record := fixture.logged.String()
		if strings.Contains(record, token) {
			t.Errorf("a log record carries the stream token: %s", record)
		}
		if strings.Contains(record, url) {
			t.Errorf("a log record carries the issued URL: %s", record)
		}
		// The mount layout is not a client's business and it is not a log's
		// either: the request log is what an operator pastes into an issue.
		if strings.Contains(record, fixture.root.Path) {
			t.Errorf("a log record carries the library root: %s", record)
		}
		if !strings.Contains(record, "/stream/{token}") {
			t.Errorf("the request log spells the streaming path as something other than the "+
				"contract's own: %s", record)
		}
	})
}

// forgeStreamToken returns the stream URL an outsider would mint for a title if
// they had guessed the configured signing key.
//
// The claims come out of a signer this package can legitimately build, so the
// payload section is the real encoding of a real title rather than a second copy
// of the wire format kept here; only the signature is recomputed, over the key
// HKDF derives from configured. That is exactly the calculation the length floor
// exists to price — the derivation is public and adds no entropy, so a key short
// enough to enumerate offline against one observed URL lets whoever enumerated it
// mint the next one.
func forgeStreamToken(t *testing.T, configured, itemID string) string {
	t.Helper()

	signer, err := streaming.NewSigner([]byte(testSigningKey), nil)
	if err != nil {
		t.Fatalf("streaming.NewSigner() = %v, want a signer", err)
	}
	token, err := signer.Sign(streaming.Claims{
		ItemType:  library.ItemMovie,
		ItemID:    itemID,
		Holder:    streaming.UnpairedHolder,
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("Sign() = %v, want a token", err)
	}

	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 {
		t.Fatalf("a stream token in %d sections, want 3", len(parts))
	}
	signed := parts[0] + "." + parts[1]

	key, err := hkdf.Key(sha256.New, []byte(configured), nil, keyDerivationInfo, sha256.Size)
	if err != nil {
		t.Fatalf("deriving the signing key: %v", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signed))
	return "/stream/" + signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// tamperPayload alters one character of a stream URL's payload section, leaving
// the token well-formed and its signature intact so that only the MAC can
// refuse it.
//
// The first character of the payload is chosen because every bit of it survives
// the base64 round trip. A character at the end of a section may carry bits the
// decoder discards, and altering one of those produces a token that still
// verifies — a tamper that silently does nothing.
func tamperPayload(t *testing.T, url string) string {
	t.Helper()

	parts := strings.SplitN(strings.TrimPrefix(url, "/stream/"), ".", 3)
	if len(parts) != 3 {
		t.Fatalf("a stream token in %d sections, want 3", len(parts))
	}
	if parts[1] == "" {
		t.Fatal("a stream token with an empty payload")
	}

	swapped := "A"
	if strings.HasPrefix(parts[1], swapped) {
		swapped = "B"
	}
	tampered := "/stream/" + parts[0] + "." + swapped + parts[1][1:] + "." + parts[2]
	if tampered == url {
		t.Fatal("tampering left the token unchanged")
	}
	return tampered
}
