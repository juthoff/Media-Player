//go:build unix

// Tests for the configured-root check in locate against a stored path that
// cleans to a configured root without actually being one.
//
// A separate file, and build-tagged, because staging the case needs a symbolic
// link, which Windows path handling would require different setup for. The
// pair-of-spellings and outside-the-configured-set scenarios that need no
// symlink live in roots_test.go.
//
// Package streaming_test: see streamer_test.go and roots_test.go, which hold the
// index, the fixture builders, the streamer builder and the request helper used
// below.
//
// Scenarios:
//  13. a stored path that detours through a symlink before cleaning to a
//     configured root never serves what the symlink points at — checks: that
//     the title indexed under the detouring row plays as the real file that
//     lives at the cleaned path, never the bytes behind the symlink's target
package streaming_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// TestConfiguredRootRejectsSymlinkDetour covers a stored path built to clean
// lexically to a configured root while actually resolving elsewhere.
//
// filepath.Clean never touches the filesystem: "<configuredRoot>/link/.." and
// "<configuredRoot>" clean to the same string whether or not link exists, and
// whatever it is. locate checks the cleaned form and then, critically, opens
// the cleaned form too rather than the row's own text — if it opened the row's
// text instead, the membership check would pass on the cleaned string while
// os.OpenRoot followed link to a directory nobody configured. Opening the
// checked string is what this proves: the row above resolves to the real file
// under the real configured root, and the bytes behind link are never reached,
// however this row's relative path is spelled.
func TestConfiguredRootRejectsSymlinkDetour(t *testing.T) {
	t.Parallel()

	const (
		configuredRel = "Ein Film (2019).mp4"
		elsewhereRel  = "Ein Film (2019).mp4"
	)
	configuredRoot := t.TempDir()
	configuredContent := mediaBytes(64)
	writeUnder(t, configuredRoot, configuredRel, configuredContent)

	// elsewhereContent lives directly in elsewhere, one level above where link
	// points. Kernel path resolution applies ".." to the symlink's *target*, not
	// to the symlink's own location (path_resolution(7)) — so a link into
	// elsewhere/inner is what makes "link/.." land in elsewhere itself. Pointing
	// link straight at elsewhere and writing the stray file there instead would
	// make "link/.." resolve one directory further up, where nothing was
	// written, and the scenario below would pass whether or not the fix works.
	elsewhere := t.TempDir()
	elsewhereContent := mediaBytes(128)
	writeUnder(t, elsewhere, elsewhereRel, elsewhereContent)
	inner := filepath.Join(elsewhere, "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatalf("creating the directory a symlink into elsewhere points at: %v", err)
	}

	// link lives inside the configured root, pointing at a directory this boot
	// was never configured with. "<configuredRoot>/link/.." cleans, lexically,
	// to exactly configuredRoot — the row below is built to say that and mean
	// something else: the kernel resolves link to inner first and only then
	// applies "..", landing in elsewhere.
	link := filepath.Join(configuredRoot, "link")
	if err := os.Symlink(inner, link); err != nil {
		t.Fatalf("creating a symlink inside the configured root: %v", err)
	}
	// Built by concatenation rather than filepath.Join, which would clean the
	// result immediately and silently turn this into a test of the plain
	// configured root — the whole scenario is a row whose *uncleaned* text
	// still names the detour through link.
	sep := string(filepath.Separator)
	strayRootPath := configuredRoot + sep + "link" + sep + ".."

	// Sync stores a path verbatim, which is the only reason the detour survives
	// into the row: were it to normalise, this would silently retest the plain
	// configured root.
	db := openIndex(t)
	roots := seedRoots(t, db, configuredRoot, strayRootPath)
	configured, stray := roots[0], roots[1]

	strayMovie := indexMovie(t, db, stray,
		indexFile(t, db, stray, elsewhereRel, true, nil), "Ein Film ausserhalb")
	playableMovie := indexMovie(t, db, configured,
		indexFile(t, db, configured, configuredRel, true, nil), "Ein Film")

	// Roots is given explicitly rather than left to newStreamer's default: the
	// index holds two rows and this boot was configured with one of them, by
	// its cleaned spelling.
	stream := newStreamer(t, streaming.Options{
		DB:         db,
		SigningKey: []byte(testSigningKey),
		Roots:      []string{configuredRoot},
	})

	// The row's own path detours through link; the file it actually resolves to
	// once locate substitutes the cleaned root is configuredRoot's own file,
	// not elsewhere's, because "link/.." never survives filepath.Clean. A
	// server that opened the row's text instead would serve elsewhereContent
	// here.
	grant, err := stream.Issue(t.Context(), library.ItemMovie, strayMovie.ID, streaming.UnpairedDevice)
	if err != nil {
		t.Fatalf("Issue() for a row whose path cleans to the configured root = %v, want a grant", err)
	}
	rec, err := serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
	if err != nil {
		t.Fatalf("Serve() for a row whose path cleans to the configured root = %v, want the file", err)
	}
	if bytes.Equal(rec.Body.Bytes(), elsewhereContent) {
		t.Fatalf("Serve() wrote the %d bytes behind the symlink's target — the detour was followed "+
			"rather than cleaned away", len(elsewhereContent))
	}
	if !bytes.Equal(rec.Body.Bytes(), configuredContent) {
		t.Errorf("Serve() wrote %d bytes for a row that cleans to the configured root, want the "+
			"%d actually on disk there", rec.Body.Len(), len(configuredContent))
	}

	// The title under the actually-configured root is unaffected.
	grant, err = stream.Issue(t.Context(), library.ItemMovie, playableMovie.ID, streaming.UnpairedDevice)
	if err != nil {
		t.Fatalf("Issue() for a title under the configured root = %v, want a grant", err)
	}
	rec, err = serve(t, stream, strings.TrimPrefix(grant.URL, "/stream/"), nil)
	if err != nil {
		t.Fatalf("Serve() for a title under the configured root = %v, want the file", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), configuredContent) {
		t.Errorf("Serve() wrote %d bytes for the configured root, want the %d on disk",
			rec.Body.Len(), len(configuredContent))
	}
}
