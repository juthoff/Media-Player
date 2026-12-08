// Tests for two of image.go's unexported helpers: withoutPath, the three lines
// that keep a filesystem path out of the error GetImage's one internalError
// call hands to the log, and ownedOnlyByUnconfiguredRoots, the predicate
// serveCachedFile uses to refuse a cached file only titles under roots this
// boot was not configured with carry (#639).
//
// ownedOnlyByUnconfiguredRoots is in-package for the same reason: it is
// unexported, and through a request it is only reachable with a scan behind
// it, where a row that got the configured set wrong would be one of several
// things that could turn a 200 into a 404. Here each row is one owner set
// against one configured set, so a failure names the decision that broke.
//
// Placement note: this file is `package api` rather than `package api_test`,
// for errors_internal_test.go's reason and storage/withoutpath_test.go's. The
// subject is unexported and nothing outside can name it; more to the point, the
// one decision inside it — a type assertion rather than errors.As — cannot be
// reached through a request at all, because every failing syscall openCachedFile
// makes on the entry hands it an unwrapped *fs.PathError, and what rootdir.Open
// refuses the cache directory with has had its path stripped already. What a request can see of this
// helper, which is that the configured path reaches neither the response nor
// the log record, is asserted from outside in image_test.go's scenario 7.
//
// This is the third copy of the function in the tree — internal/storage and
// cmd/mediaserver hold the other two, duplicated on purpose — and it is tested
// where it lives for the same reason they are: one test spanning all three
// would be exactly the coupling the duplication exists to avoid.
//
// Scenarios:
//  1. a bare *fs.PathError is stripped to its errno — checks: the returned
//     error against syscall.ENOTDIR by identity, and that the rendered text no
//     longer carries the path
//  2. a wrapped *fs.PathError is left exactly as it was — checks: that the same
//     error value comes back, and that the wrapping sentence, the path and the
//     errno are all still rendered. This is the row that reddens under errors.As
//  3. an error that is not an *fs.PathError comes back unchanged — checks: the
//     returned error by identity
//  4. errors.Is still holds through the strip — checks: the returned error
//     against syscall.EACCES by identity, and errors.Is against fs.ErrPermission
//     afterwards
//  5. nil is returned as nil — checks: the returned error against nil
//
// Scenarios for ownedOnlyByUnconfiguredRoots, each checking the returned bool
// for one owner set against Server.libraries:
//  6. no owners at all is not refused — an id no row carries is left to the
//     sweep after a clean scan — checks: the result is false
//  7. one owner, not configured, is refused — checks: the result is true
//  8. several owners, none configured, is refused — checks: the result is true
//  9. several owners, one of them configured, is served — checks: the result
//     is false
//  10. several owners, all configured, is served — checks: the result is false
//
// Scenarios for serveCachedFile's owner check on the cache directory (#708),
// each driven through GetImage and GetSubtitle with a well-formed id whose file
// is in the cache:
//  11. a cache directory owned by neither this server nor root is not served
//     from — checks: the status is 500, the body carries none of the cached
//     file's bytes, neither Cache-Control nor ETag is set, and the logged
//     record names the owner uid and says "neither this server nor root"
//     without carrying the cache directory's path
//  12. a cache directory this server owns is still served from — checks: the
//     status is 200 and the body is the cached file's bytes. The guard row that
//     keeps scenario 11 from being satisfied by a handler that serves nothing
//  13. a foreign-owned cache directory is logged once while it persists, not
//     once per request (#770) — checks, for both routes: that three requests
//     each answer 500 and leave exactly one ERROR record between them; that a
//     request after the owner is put right is served 200; and that the fault
//     returning after that logs one ERROR record again
//
// serveCachedFile is reached in-package for the same reason the predicate rows
// are: a directory owned by a third uid cannot be staged by a test process, so
// the owner predicate is stood in through Server.ownerCheckOverride, which nothing
// outside the package can set.
//
// Out of scope:
//   - The log line itself, which image_test.go asserts against a real ENOTDIR
//     staged on a filesystem rather than a constructed error.
//   - That the operation — "open", "stat" — is discarded along with the path.
//     That falls out of returning Err rather than being a decision of its own,
//     and internalError's message already says which operation failed.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestWithoutPath covers each shape of error getImage's two branches can hand
// the helper. See the file header for the scenario list and for why this test
// is in-package.
func TestWithoutPath(t *testing.T) {
	t.Parallel()

	// The shape the thumbnail cache actually produces: an absolute path under
	// the server's own data directory, which is the layout that must not reach a
	// log aggregator.
	const cachedFrame = "/var/lib/mediaplayer/thumbnails/im_dfx3hg2q4v.jpg"

	// Built once and referenced twice by scenario 2, as both the input and the
	// expected result: the row asserts identity, so the two have to be the same
	// value rather than two errors that render alike.
	wrapped := fmt.Errorf("opening a cached frame: %w",
		&fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.ENOTDIR})
	unrecognised := errors.New("api: something with no path in it at all")

	tests := []struct {
		name string
		// why says what the row buys and goes into the failure message, because
		// each of these is a different argument rather than a different value.
		why string
		err error
		// want is compared by identity rather than with errors.Is, which a
		// wrapper around the right value would also satisfy — and that wrapper is
		// precisely the substitution scenario 2 exists to catch.
		want       error
		wantText   string
		wantNoText string
		// wantIs is the target errors.Is must still find afterwards. Nil means
		// the row makes no claim about it.
		wantIs error
	}{
		{
			name: "a bare fs.PathError is stripped to its errno",
			why: "os.Open hands back \"open " + cachedFrame + ": not a directory\", and the " +
				"absolute path in front of the errno is the data directory's layout — internalError " +
				"logs this value, so that is where it would end up",
			err:        &fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.ENOTDIR},
			want:       syscall.ENOTDIR,
			wantText:   "not a directory",
			wantNoText: cachedFrame,
		},
		{
			name: "a wrapped fs.PathError is left exactly as it was",
			why: "this is the row that reddens if the type assertion is swapped for errors.As, " +
				"which is the tempting change and the wrong one: errors.As finds the PathError at any " +
				"depth and returns its Err, discarding every \"doing X: %w\" layer in between. " +
				"Neither call site adds one today, and this row is what keeps the guarantee from " +
				"silently depending on that staying true",
			err:  wrapped,
			want: wrapped,
			// The whole rendering rather than the wrapping phrase alone: under
			// errors.As what comes back renders as the bare errno, so asserting
			// the path and the errno with it says a wrapped error is left alone
			// entire rather than stripped somewhere in the middle.
			wantText: "opening a cached frame: open " + cachedFrame + ": not a directory",
		},
		{
			name: "an unrecognised error comes back unchanged",
			why: "the helper is reached with whatever the call site had. An error that is not an " +
				"*fs.PathError has no path to take off it, and returning anything but the original " +
				"would lose whatever a caller matches on",
			err:  unrecognised,
			want: unrecognised,
		},
		{
			name: "errors.Is still holds through the strip",
			why: "what comes back is the bare syscall.Errno, so a branch matching fs.ErrNotExist " +
				"or fs.ErrPermission still lands where it did — getImage's own not-exist check is " +
				"upstream of this, but internalError's callers are free to add one",
			err:        &fs.PathError{Op: "open", Path: cachedFrame, Err: syscall.EACCES},
			want:       syscall.EACCES,
			wantIs:     fs.ErrPermission,
			wantNoText: cachedFrame,
		},
		{
			name: "nil is returned as nil",
			why: "both call sites reach this only inside an `if err != nil`, so nil is not a state " +
				"either produces — but a helper that panicked on one would be a fault waiting for the " +
				"first caller who does not check first",
			err:  nil,
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned error by identity, the text it
			// renders, and what errors.Is finds in it afterwards.
			t.Parallel()

			got := withoutPath(tc.err)

			if got != tc.want {
				t.Fatalf("withoutPath(%v) = %v, want %v: %s", tc.err, got, tc.want, tc.why)
			}
			if tc.wantIs != nil && !errors.Is(got, tc.wantIs) {
				t.Errorf("errors.Is(withoutPath(%v), %v) = false, want true: %s",
					tc.err, tc.wantIs, tc.why)
			}
			// Nothing left to render, and calling Error on it would panic rather
			// than fail. The nil row is the only one that gets here.
			if got == nil {
				return
			}
			if tc.wantText != "" && !strings.Contains(got.Error(), tc.wantText) {
				t.Errorf("withoutPath(%v) renders as %q, want it to carry %q: %s",
					tc.err, got.Error(), tc.wantText, tc.why)
			}
			if tc.wantNoText != "" && strings.Contains(got.Error(), tc.wantNoText) {
				t.Errorf("withoutPath(%v) renders as %q, want it not to carry %q: %s",
					tc.err, got.Error(), tc.wantNoText, tc.why)
			}
		})
	}
}

// TestOwnedOnlyByUnconfiguredRoots covers each shape of owner set
// serveCachedFile can hand the predicate against one configured set. See the
// file header for the scenario list and for why this test is in-package.
func TestOwnedOnlyByUnconfiguredRoots(t *testing.T) {
	t.Parallel()

	// The roots this boot was configured with, shared by every row so that
	// what varies between them is only the owner set.
	const (
		films  = "/mnt/nas/films"
		series = "/mnt/nas/series"
	)
	// Roots a previous boot was configured with and this one was not.
	const (
		droppedFilms  = "/mnt/old-nas/films"
		droppedSeries = "/mnt/old-nas/series"
	)

	s := &Server{libraries: map[string]struct{}{films: {}, series: {}}}

	tests := []struct {
		name string
		// why says what the row buys and goes into the failure message.
		why string
		// owners is the OwningLibraries result the predicate is handed.
		owners []string
		// want is the predicate's expected verdict: true means refused.
		want bool
	}{
		{
			name: "no owners at all is not refused",
			why: "an id no row carries is left to the sweep after a clean scan of every " +
				"root; refusing it here would hide a file the sweep has not reached yet",
			owners: nil,
			want:   false,
		},
		{
			name:   "one owner that is not configured is refused",
			why:    "a frame only a dropped root's titles carry is answered as a miss, like the catalog",
			owners: []string{droppedFilms},
			want:   true,
		},
		{
			name: "several owners none of which is configured are refused",
			why: "every owner being dropped is the same verdict as one, whatever the count; " +
				"a check on only the first owner would still pass this row, which row 4 catches",
			owners: []string{droppedFilms, droppedSeries},
			want:   true,
		},
		{
			name: "several owners one of which is configured are served",
			why: "a configured title still points at the file, so refusing it would break that " +
				"title's artwork; the configured owner is last so a first-owner-only check fails",
			owners: []string{droppedFilms, droppedSeries, series},
			want:   false,
		},
		{
			name:   "several owners all of which are configured are served",
			why:    "the ordinary case: every title carrying the file is under a configured root",
			owners: []string{films, series},
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the returned bool.
			t.Parallel()

			if got := s.ownedOnlyByUnconfiguredRoots(tc.owners); got != tc.want {
				t.Errorf("ownedOnlyByUnconfiguredRoots(%q) with libraries %q, %q = %t, want %t: %s",
					tc.owners, films, series, got, tc.want, tc.why)
			}
		})
	}
}

// foreignCacheOwnerUID is the owner scenario 11 says its cache directory has:
// neither root nor any euid a test runner plausibly has.
const foreignCacheOwnerUID = 4242

// TestServeCachedFileRefusesAForeignOwnedDirectory covers scenarios 11 and 12
// of the file header: neither cache route serves from a directory a third uid
// owns (#708), and both still serve from one this server owns.
func TestServeCachedFileRefusesAForeignOwnedDirectory(t *testing.T) {
	t.Parallel()

	// route is one of the two operations serveCachedFile answers for.
	type route struct {
		// kind is the cache's word in prose, as cachefile.Kind.Noun spells it.
		kind string
		// id is a well-formed id for this cache.
		id string
		// dir picks this cache's directory off the server.
		dir func(s *Server) string
		// extension is what the cache names its files with, written out rather
		// than read from internal/cachefile so the staged file stands where a
		// cache already on disk has it.
		extension string
		// serve calls the handler for id.
		serve func(s *Server, w http.ResponseWriter, r *http.Request, id string)
	}
	images := route{
		kind:      "thumbnail",
		id:        library.PrefixImage + "_abcdefghijklmnopqrstuvwxyz",
		dir:       func(s *Server) string { return s.thumbnailDir },
		extension: ".jpg",
		serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
			s.GetImage(w, r, gen.ImageId(id), gen.GetImageParams{})
		},
	}
	subtitles := route{
		kind:      "subtitle",
		id:        library.PrefixSubtitle + "_abcdefghijklmnopqrstuvwxyz",
		dir:       func(s *Server) string { return s.subtitleDir },
		extension: ".vtt",
		serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
			s.GetSubtitle(w, r, gen.SubtitleId(id), gen.GetSubtitleParams{})
		},
	}

	// cached is what the staged file holds: distinctive enough that a body
	// carrying any run of it is unmistakable.
	const cached = "CACHED-BYTES-A-THIRD-UID-COULD-HAVE-PLANTED"

	tests := []struct {
		// name is the subtest name.
		name string
		// route is the operation the row requests.
		route route
		// ownerUID and foreign are what the stood-in owner predicate answers.
		ownerUID uint32
		foreign  bool
		// why goes into every failure message.
		why string
	}{
		{
			name: "getImage refuses a foreign-owned thumbnail cache", route: images,
			ownerUID: foreignCacheOwnerUID, foreign: true,
			why: "the owner's write bit survives every chmod, so a third uid can replace a frame " +
				"under its id and getImage, which takes no credential, would hand it out (#708)",
		},
		{
			name: "getSubtitle refuses a foreign-owned subtitle cache", route: subtitles,
			ownerUID: foreignCacheOwnerUID, foreign: true,
			why: "the subtitle cache is held to the thumbnail cache's owner rule (#705, #708)",
		},
		{
			name: "getImage serves from a thumbnail cache this server owns", route: images,
			ownerUID: uint32(os.Geteuid()), foreign: false,
			why: "the guard row: the refusal must be about the owner, not a route that serves nothing",
		},
		{
			name: "getSubtitle serves from a subtitle cache this server owns", route: subtitles,
			ownerUID: uint32(os.Geteuid()), foreign: false,
			why: "the guard row for the subtitle cache",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: the status, the body, the Cache-Control and
			// ETag headers, and the logged record's text.
			t.Parallel()

			server, logged := testServer(t)
			server.ownerCheckOverride = func(any) (uint32, bool) { return tc.ownerUID, tc.foreign }
			dir := tc.route.dir(server)
			if err := os.WriteFile(filepath.Join(dir, tc.route.id+tc.route.extension), []byte(cached), 0o600); err != nil {
				t.Fatalf("staging the cached %s: %v", tc.route.kind, err)
			}

			rec := httptest.NewRecorder()
			tc.route.serve(server, rec, httptest.NewRequest(http.MethodGet, "/", nil), tc.route.id)

			if !tc.foreign {
				if rec.Code != http.StatusOK || rec.Body.String() != cached {
					t.Errorf("the %s route answered %d with %q, want %d with the cached bytes: %s",
						tc.route.kind, rec.Code, rec.Body.String(), http.StatusOK, tc.why)
				}
				return
			}

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("the %s route answered %d, want %d: %s",
					tc.route.kind, rec.Code, http.StatusInternalServerError, tc.why)
			}
			if strings.Contains(rec.Body.String(), "CACHED-BYTES") {
				t.Errorf("the body is %q, want none of the cached file's bytes in it: %s",
					rec.Body.String(), tc.why)
			}
			for _, header := range []string{"Cache-Control", "ETag"} {
				if got := rec.Header().Get(header); got != "" {
					t.Errorf("%s is %q, want it unset on a refusal: a cached error is cached for a year",
						header, got)
				}
			}
			// The error attribute rather than the whole line, so the uid cannot be
			// found by accident in a timestamp's digits.
			var cause string
			for line := range strings.Lines(logged.String()) {
				fields := map[string]any{}
				if err := json.Unmarshal([]byte(line), &fields); err != nil {
					t.Fatalf("decoding the log line %q: %v", line, err)
				}
				if fields["level"] == "ERROR" {
					cause, _ = fields["error"].(string)
				}
			}
			for _, want := range []string{"neither this server nor root", strconv.Itoa(foreignCacheOwnerUID)} {
				if !strings.Contains(cause, want) {
					t.Errorf("the logged error is %q, want it to carry %q so an operator can find the owner",
						cause, want)
				}
			}
			if record := logged.String(); strings.Contains(record, dir) {
				t.Errorf("the log holds %q, want the cache directory's path %q left out of it", record, dir)
			}
		})
	}
}

// TestServeCachedFileLogsAForeignOwnedDirectoryOnce covers scenario 13 of the
// file header: a misconfigured cache directory is one fault, however many
// requests the library grid sends into it (#770).
func TestServeCachedFileLogsAForeignOwnedDirectoryOnce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		// name is the subtest name.
		name string
		// id is a well-formed id for the route's cache.
		id string
		// dir picks the route's cache directory off the server.
		dir func(s *Server) string
		// extension is what the cache names its files with.
		extension string
		// serve calls the route's handler for id.
		serve func(s *Server, w http.ResponseWriter, r *http.Request, id string)
	}{
		{
			name: "getImage", id: library.PrefixImage + "_abcdefghijklmnopqrstuvwxyz",
			dir: func(s *Server) string { return s.thumbnailDir }, extension: ".jpg",
			serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
				s.GetImage(w, r, gen.ImageId(id), gen.GetImageParams{})
			},
		},
		{
			name: "getSubtitle", id: library.PrefixSubtitle + "_abcdefghijklmnopqrstuvwxyz",
			dir: func(s *Server) string { return s.subtitleDir }, extension: ".vtt",
			serve: func(s *Server, w http.ResponseWriter, r *http.Request, id string) {
				s.GetSubtitle(w, r, gen.SubtitleId(id), gen.GetSubtitleParams{})
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Attributes checked: each response's status, and the number of ERROR
			// records after each phase.
			t.Parallel()

			server, logged := testServer(t)
			// Requests below run one after another, so a plain bool is safe to flip.
			foreign := true
			server.ownerCheckOverride = func(any) (uint32, bool) { return foreignCacheOwnerUID, foreign }
			if err := os.WriteFile(filepath.Join(tc.dir(server), tc.id+tc.extension), []byte("cached"), 0o600); err != nil {
				t.Fatalf("staging the cached file: %v", err)
			}
			request := func(want int) {
				t.Helper()
				rec := httptest.NewRecorder()
				tc.serve(server, rec, httptest.NewRequest(http.MethodGet, "/", nil), tc.id)
				if rec.Code != want {
					t.Errorf("the route answered %d, want %d", rec.Code, want)
				}
			}
			errorRecords := func() int {
				return strings.Count(logged.String(), `"level":"ERROR"`)
			}

			for range 3 {
				request(http.StatusInternalServerError)
			}
			if got := errorRecords(); got != 1 {
				t.Errorf("three refused requests left %d ERROR records, want 1: one misconfiguration "+
					"is one fault, and the grid sends many requests per page", got)
			}

			foreign = false
			request(http.StatusOK)

			foreign = true
			request(http.StatusInternalServerError)
			if got := errorRecords(); got != 2 {
				t.Errorf("the fault returning after a recovery left %d ERROR records in all, want 2: "+
					"a new occurrence is news to an operator", got)
			}
		})
	}
}
