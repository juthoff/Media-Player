//go:build unix

// Tests for the configured-root check in locate against a stored path that
// cleans to a configured root without actually being one, and for enterRoot
// against a configured root whose own path has since become a symbolic link.
//
// A separate file, and build-tagged, because staging either case needs a
// symbolic link, which Windows path handling would require different setup
// for. The pair-of-spellings and outside-the-configured-set scenarios that need
// no symlink live in roots_test.go; the live race against a root swapped for
// another real directory lives in root_swap_unix_test.go.
//
// Package streaming_test: see streamer_test.go and roots_test.go, which hold the
// index, the fixture builders, the streamer builder and the request helper used
// below.
//
// Scenarios, numbered on from roots_test.go's:
//  3. a stored path that detours through a symlink before cleaning to a
//     configured root never serves what the symlink points at — checks: that
//     the title indexed under the detouring row plays as the real file that
//     lives at the cleaned path, never the bytes behind the symlink's target
//  4. a configured root replaced by a symlink to another directory is refused
//     rather than followed — checks: that a grant minted while the root was
//     genuine played its bytes, that Issue afterwards reports the gone-file
//     *NotPlayableError and not ErrFileGone, exactly as for a file that has
//     left the mount, that Serve with the earlier token reports ErrFileGone,
//     and that Serve wrote no bytes, the decoy's above all
package streaming_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

// TestConfiguredRootRejectsSymlinkDetour covers a stored path built to clean
// lexically to a configured root while actually resolving elsewhere. See
// scenario 3 in this file's header.
//
// filepath.Clean never touches the filesystem: "<configuredRoot>/link/.." and
// "<configuredRoot>" clean to the same string whether or not link exists, and
// whatever it is. locate checks the cleaned form and then, critically, opens
// the cleaned form too rather than the row's own text — if it opened the row's
// text instead, the membership check would pass on the cleaned string while
// os.OpenRoot followed link to a directory nobody configured. Opening the
// checked string is what this proves: the detouring row resolves to the real
// file under the real configured root, and the bytes behind link are never
// reached, even though the file there sits under the identical relative path.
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

// TestConfiguredRootReplacedBySymlink covers a configured root whose own path
// stops being the directory it was and becomes a symbolic link to another one.
// See scenario 4 in this file's header.
//
// The membership check in locate compares strings, and the string has not
// changed: the row, the configuration and the token all still name the same
// path. What changed is what that path resolves to, and os.OpenRoot resolves a
// root by name exactly as os.Open would, following a symlink in its final
// component without complaint — os.Root's confinement starts at the directory it
// opened, not at the name it was handed. So the guard has to be on the root's
// own path, before and after the open, and this is the case that shows whether
// it is there: the decoy holds a file under the identical relative path, so
// following the link plays it, and nothing short of refusing the root stops
// that.
func TestConfiguredRootReplacedBySymlink(t *testing.T) {
	// Attributes checked: the bytes a pre-swap grant served, Issue's
	// *NotPlayableError and its Reason after the swap, that it is not
	// ErrFileGone, Serve's ErrFileGone for the pre-swap token, and the response
	// body against the decoy's bytes and against nothing at all.
	t.Parallel()

	const relPath = "Ein Film (2019).mp4"

	// Every directory under one base, rather than a t.TempDir per role: the
	// configured root is renamed away from its own path below, and a TempDir
	// renamed out from under its own cleanup would leave the aside copy behind.
	base := t.TempDir()
	rootPath := filepath.Join(base, "Filme")
	asidePath := filepath.Join(base, "Filme (vorher)")
	decoyPath := filepath.Join(base, "Anderswo")

	genuineContent := mediaBytes(64)
	writeUnder(t, rootPath, relPath, genuineContent)
	// A different length as well as a different pattern offset, so that the
	// decoy cannot be mistaken for the genuine file by a length check alone.
	decoyContent := mediaBytes(96)[32:]
	decoyContent = append(decoyContent, 0xde, 0xc0)
	writeUnder(t, decoyPath, relPath, decoyContent)

	db := openIndex(t)
	root := seedRoots(t, db, rootPath)[0]
	movie := indexMovie(t, db, root, indexFile(t, db, root, relPath, true, nil), "Ein Film")
	stream := newStreamer(t, streaming.Options{DB: db, SigningKey: []byte(testSigningKey)})

	// The grant is minted and played while the root is still genuine, so a
	// refusal below cannot be put down to a token that never worked: this is
	// exactly what a client holding a URL across the swap would send.
	grant, err := stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
	if err != nil {
		t.Fatalf("Issue() while the root is genuine = %v, want a grant", err)
	}
	token := strings.TrimPrefix(grant.URL, "/stream/")
	rec, err := serve(t, stream, token, nil)
	if err != nil {
		t.Fatalf("Serve() while the root is genuine = %v, want the file", err)
	}
	if !bytes.Equal(rec.Body.Bytes(), genuineContent) {
		t.Fatalf("Serve() while the root is genuine wrote %d bytes, want the %d on disk",
			rec.Body.Len(), len(genuineContent))
	}

	// Rename aside rather than remove: the genuine file survives at a path
	// nothing is configured with, so a server that somehow still reached it
	// would be caught by the empty-body check below rather than by a missing
	// file it could not have served anyway.
	if err := os.Rename(rootPath, asidePath); err != nil {
		t.Fatalf("moving the configured root aside: %v", err)
	}
	if err := os.Symlink(decoyPath, rootPath); err != nil {
		t.Fatalf("putting a symlink at the configured root's path: %v", err)
	}

	// Issue reports a root enterRoot refuses the way it reports any file
	// that has left the mount: the contract's 409, not Serve's 404 — the same
	// mapping scenario 4 in streamer_test.go pins for a vanished file.
	// The grant itself is never printed: its URL is a signed credential.
	_, err = stream.Issue(t.Context(), library.ItemMovie, movie.ID, streaming.UnpairedDevice)
	var notPlayable *streaming.NotPlayableError
	if !errors.As(err, &notPlayable) {
		t.Errorf("Issue() with the configured root replaced by a symlink = %v, want a "+
			"*NotPlayableError — the link was followed to a directory nobody configured", err)
	} else if notPlayable.Reason != "the file is no longer on the mount" {
		t.Errorf("NotPlayableError.Reason = %q, want %q", notPlayable.Reason,
			"the file is no longer on the mount")
	}
	if errors.Is(err, streaming.ErrFileGone) {
		t.Errorf("Issue() = %v, want an error that is not ErrFileGone", err)
	}

	rec, err = serve(t, stream, token, nil)
	if bytes.Equal(rec.Body.Bytes(), decoyContent) {
		t.Errorf("Serve() wrote the %d bytes behind the symlink at the configured root's path — "+
			"the root itself was followed to a directory nobody configured", len(decoyContent))
	}
	if !errors.Is(err, streaming.ErrFileGone) {
		t.Errorf("Serve() with the configured root replaced by a symlink = %v, want ErrFileGone", err)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("Serve() wrote %d bytes for a refused root, want none", rec.Body.Len())
	}
}
