package scanner

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/juthoff/Media-Player/server/internal/hostname"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/media"
	"github.com/juthoff/Media-Player/server/internal/naming"
	"github.com/juthoff/Media-Player/server/internal/textsafe"
)

// sidecarsUnreadableWarning is the one line per root the description pass
// writes when sidecars it was handed could not be read for a reason that
// says nothing about their content — a permission refusal, an I/O error, a
// symbolic link standing in for the file, or this root's description budget
// running out. The aggregate, like thumbnailAll's geometry line, so a flaky
// mount does not turn into a warning per file per scan; the per-file detail,
// with the error, goes out at debug level. A sidecar that was read and held
// nothing usable is not counted here at all: a scraper that wrote a bare URL
// into every .nfo is a normal state of a Kodi library, and warning about it
// on every scan for ever would teach the operator to ignore the line.
const sidecarsUnreadableWarning = "sidecars under a library root could not be read"

// maxDescriptionBytesPerRoot bounds how many bytes of description text one
// root's pass holds at once. The walk's own bounds price an entry at a few
// hundred bytes of path; a description is up to media's 8 KiB, so a planted
// tree of .nfo files inside the walk's budgets could still cost the Pi its
// memory without this. 32 MiB is some four thousand maximal plots, or a
// hundred thousand ordinary ones — far past a household library — and a
// root past it keeps the descriptions its titles already have, as
// descriptions.resolve explains, rather than losing them. Sized against
// the per-stage ceilings walk.go sets out so that it adds one bounded term
// to a saturated root's total rather than a new unbounded one.
const maxDescriptionBytesPerRoot = 32 << 20

// seriesSidecarName is the base name of the sidecar Kodi keeps in a series
// folder, and seasonSidecarName of the one Jellyfin keeps in a season folder.
// Both are matched with their ASCII letters lowercased, as isSidecar matches
// the extension (#90).
const (
	seriesSidecarName = "tvshow"
	seasonSidecarName = "season"
)

// sidecarRole is which kind of title a sidecar describes, as sidecarKey
// decides it, so readSidecars can tell what to keep from it without
// re-deriving that from the shape of the key.
type sidecarRole int

const (
	// fileSidecar is a media file's own .nfo: a movie's or an episode's.
	fileSidecar sidecarRole = iota
	// seriesSidecar is a series folder's tvshow.nfo.
	seriesSidecar
	// seasonSidecar is a season folder's season.nfo.
	seasonSidecar
)

// descriptions is what one root's sidecars said — their plots and their genres
// — as readSidecars gathered it and as the title passes read it through
// resolve, resolveTagged and resolveGenres. A nil *descriptions is a root with
// no sidecars at all, and every method accepts one.
type descriptions struct {
	// text holds each description that was read, keyed by the slash-relative
	// path of the title it describes: a media file's own path for a movie or
	// an episode, the series folder for tvshow.nfo, the season folder —
	// series folder, slash, season folder — for season.nfo.
	text map[string]string
	// genres holds each sidecar's genres, split by naming.SplitGenres and
	// keyed as text is. A sidecar that names none has no entry. A movie's or
	// an episode's own .nfo and a series' tvshow.nfo keep theirs — the series'
	// being the fallback for when none of its episodes names any (ADR 0024) —
	// and a season.nfo's are never held, since a season has no genres.
	genres map[string][]string
	// unreadable holds the same keys for every sidecar that could not be
	// read for a reason that says nothing about its content, so the title
	// pass carries forward whatever its row already holds rather than
	// clearing it on a mount's bad afternoon.
	unreadable map[string]struct{}
}

// resolve is what a title row's Description should hold: the text this
// scan read under key; the stored value when the sidecar is there but could
// not be read this scan; and nil when no sidecar describes the title.
//
// Not carryImage's shape, deliberately, on the middle case apart. A
// thumbnail missing from this scan's output may mean the extraction failed,
// so the row keeps the picture it had; a description missing from this
// scan's output means there is no sidecar, or it holds nothing usable, and
// the file beside the media is the source of truth for it — carrying stale
// text forward would leave a household member who deleted a wrong plot
// looking at it for ever. The one case that is carried is a sidecar that
// is plainly there and could not be opened or read: that says nothing about
// what it holds, and clearing on it would write the row twice across a
// flaky mount's two scans and move updated_at both times for nothing. The
// debug line readSidecars wrote is the operator's signal for that case.
//
// The no-op rescan invariant holds the same way it does for images: an
// unchanged sidecar yields the same text, so samePtr reads the row as
// unchanged.
func (d *descriptions) resolve(key string, stored *string) *string {
	if d == nil {
		return nil
	}
	if text, ok := d.text[key]; ok {
		return &text
	}
	if _, ok := d.unreadable[key]; ok {
		return stored
	}
	return nil
}

// resolveTagged is resolve for a title backed by a media file of its own — a
// movie or an episode — whose embedded description, tag, outranks the sidecar
// (#599). A tag that renders as something is the answer and the sidecar is not
// consulted; a nil one, or one textsafe.VisiblyEmpty refuses, leaves the choice
// to resolve exactly as before, so a file carrying no usable description is
// described by its .nfo as it always was.
//
// The stored value matters only on resolve's unreadable-sidecar path: with a
// tag in hand the file itself is the source of truth, and nothing a flaky
// mount does to the sidecar beside it can move the row.
func (d *descriptions) resolveTagged(key string, tag, stored *string) *string {
	// The same rule a title tag is held to: a synopsis that renders as
	// nothing describes nothing, and must not outrank a sidecar that does.
	if tag != nil && !textsafe.VisiblyEmpty(*tag) {
		return tag
	}
	return d.resolve(key, stored)
}

// resolveGenres is resolveTagged for a title's genres (#600): the genres the
// embedded ©gen tag names, split by naming.SplitGenres, when it names any; the
// genres of the sidecar under key otherwise; the stored ones when that sidecar
// is there but could not be read this scan; and nil when nothing names any.
//
// The tag and the sidecar are weighed independently of the description: a file
// whose synopsis tag outranks its .nfo's plot still takes its genres from that
// .nfo when it carries no genre tag. A tag that splits into nothing — only
// separators, or pieces that draw nothing — counts as no tag, on the terms
// resolveTagged holds a blank synopsis to.
func (d *descriptions) resolveGenres(key string, tag *string, stored []string) []string {
	if tag != nil {
		if genres := naming.SplitGenres(*tag); genres != nil {
			return genres
		}
	}
	if d == nil {
		return nil
	}
	if genres, ok := d.genres[key]; ok {
		return genres
	}
	if _, ok := d.unreadable[key]; ok {
		return stored
	}
	return nil
}

// readSidecars reads every Kodi-style .nfo the walk collected under one root,
// rp.walked.sidecars, and returns what each said, keyed as descriptions
// documents, for the title passes to look their rows up by through resolve
// (#583).
//
// Sequential and read-only: one bounded read per sidecar, no probing, no
// database. It runs on every scan, by the household's choice — a sidecar is
// a few kilobytes on a share the walk has just listed anyway, and tracking
// each one's size and modification time to skip the read would cost a column
// per table and a write per title for a saving nobody has yet needed. That
// tracking is the thing to add here if rescans of a large library ever get
// slow on this pass, not in the walk.
//
// A sidecar is keyed only to a title the index will hold. A media file's
// sidecar matches by base name, and only a file in rp.indexed; tvshow.nfo and
// season.nfo match only a folder with a media file in rp.indexed under it. An
// orphan — a sidecar beside a file that has vanished, that the walk could
// not stat, or that was never media, or a folder sidecar in a folder holding
// nothing — is dropped before it is read, so it costs no read and can never
// put text on a row other than its own title's. Two media files sharing a
// base name (Foo.mp4 and Foo.m4v) take the first in path order, which is
// the same arbitrary-but-stable choice the parser's slot handling would
// make for them. In a movie root tvshow.nfo and season.nfo are ordinary
// base names: a film could be called either.
//
// A sidecar's genres are kept beside its text, under the same key, and count
// against the same maxDescriptionBytesPerRoot budget — except a season.nfo's,
// which nothing looks up.
//
// What a read's failure means is media.ReadSidecar's to say and this
// function's to classify. ErrNoDescription and ErrSidecarTooLarge are facts
// about the file's content, so the title's description and genres are cleared
// — the sidecar is the source of truth and it says nothing usable — and the
// file gets a debug line. Anything else says nothing about the content: the key
// goes into unreadable, the title keeps what it had, the file gets a debug
// line and the root one sidecarsUnreadableWarning line counting them. The
// same treatment covers every sidecar past maxDescriptionBytesPerRoot,
// which is not read at all. Never a finding, never a failed scan.
// Cancellation returns what has been read so far; the title passes that
// follow stop on the same context before they write any of it.
func (rp *rootPass) readSidecars(ctx context.Context) *descriptions {
	if len(rp.walked.sidecars) == 0 {
		return nil
	}

	index := indexForSidecars(rp.indexed)
	result := &descriptions{
		text:       make(map[string]string),
		genres:     make(map[string][]string),
		unreadable: make(map[string]struct{}),
	}
	heldBytes := 0
	unreadable := 0
	for _, relPath := range rp.walked.sidecars {
		if ctx.Err() != nil {
			return result
		}
		key, role, ok := sidecarKey(relPath, rp.lib.Type, index)
		if !ok {
			continue
		}
		// Checked before the read, so the total can end up one description —
		// media's byte cap, 8 KiB — past the budget.
		if heldBytes >= maxDescriptionBytesPerRoot {
			// Not read: the budget is what bounds this pass's memory, and a
			// title past it keeps its stored text through resolve's
			// unreadable branch rather than losing it to the budget.
			result.unreadable[key] = struct{}{}
			unreadable++
			continue
		}
		sidecar, err := media.ReadSidecar(ctx, rp.lib.Path, relPath)
		switch {
		case err == nil:
			// A sidecar holding genres and no plot is a read with no
			// description, which resolve treats as none: no entry in text.
			if sidecar.Plot != "" {
				result.text[key] = sidecar.Plot
				heldBytes += len(sidecar.Plot)
			}
			// A season has no genres, so a season.nfo's would spend the budget
			// on a key no title pass looks up.
			if role == seasonSidecar {
				continue
			}
			if genres := naming.SplitGenres(sidecar.Genres...); genres != nil {
				result.genres[key] = genres
				for _, genre := range genres {
					heldBytes += len(genre)
				}
			}
		case errors.Is(err, media.ErrNoDescription), errors.Is(err, media.ErrSidecarTooLarge):
			// The sidecar's relative path, never the mount's: the same thing
			// thumbnailAll's per-file lines carry, for the same reason.
			rp.scanner.logger.DebugContext(ctx, "a sidecar carried no description",
				"library", rp.lib.Name, "file", relPath, "error", err)
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return result
		default:
			result.unreadable[key] = struct{}{}
			unreadable++
			rp.scanner.logger.DebugContext(ctx, "a sidecar could not be read",
				"library", rp.lib.Name, "file", relPath, "error", err)
		}
	}

	if unreadable > 0 {
		rp.scanner.logger.WarnContext(ctx, sidecarsUnreadableWarning, "library", rp.lib.Name, "count", unreadable)
	}
	return result
}

// sidecarIndex is what sidecarKey needs to know about a root's media files:
// each path without its extension, and the folders that hold one.
type sidecarIndex struct {
	// byBase maps a media file's path without extension, byte for byte as the
	// walk found it, to the path itself, first in path order winning where two
	// share a base. Lookups go through fileFor.
	byBase map[string]string
	// byNFCBase is byBase keyed in Unicode NFC instead, the fallback fileFor
	// tries when no base matches byte for byte (#625).
	byNFCBase map[string]string
	// dirs holds every directory a media file sits in directly.
	dirs map[string]struct{}
	// tops holds every top-level folder with a media file anywhere under it.
	tops map[string]struct{}
}

// indexForSidecars builds the sidecarIndex for one root's current media
// files. Paths are visited sorted so the first-wins rule on a shared base
// name is stable across scans — a map's own order would let the no-op
// rescan rewrite a row on a coin toss.
func indexForSidecars(current map[string]library.MediaFile) sidecarIndex {
	index := sidecarIndex{
		byBase:    make(map[string]string, len(current)),
		byNFCBase: make(map[string]string, len(current)),
		dirs:      make(map[string]struct{}),
		tops:      make(map[string]struct{}),
	}
	for _, relPath := range slices.Sorted(maps.Keys(current)) {
		base := strings.TrimSuffix(relPath, path.Ext(relPath))
		if _, taken := index.byBase[base]; !taken {
			index.byBase[base] = relPath
		}
		nfc := norm.NFC.String(base)
		if _, taken := index.byNFCBase[nfc]; !taken {
			index.byNFCBase[nfc] = relPath
		}
		index.dirs[path.Dir(relPath)] = struct{}{}
		if top, _, nested := strings.Cut(relPath, "/"); nested {
			index.tops[top] = struct{}{}
		}
	}
	return index
}

// sidecarKey decides which title the sidecar at relPath describes, as the
// key descriptions stores it under, and which kind of title that is, and
// reports false for one that describes nothing the index will hold.
//
// In a series root a tvshow.nfo directly under a top-level folder keys that
// folder when a media file sits anywhere beneath it, and a season.nfo
// directly under a season folder keys that folder when a media file sits
// directly in it; either name anywhere else — at the root, a level too deep,
// or in a folder holding no media — is an orphan, since the series layout
// is strictly folder, season folder, file. Any other name, in either kind of
// root, is a media file's sidecar and keys the file sharing its path without
// extension, as fileFor matches it. The folder names are
// compared as written, since reconcileSeries looks them up as written.
func sidecarKey(relPath string, kind library.Type, index sidecarIndex) (string, sidecarRole, bool) {
	base := strings.TrimSuffix(relPath, path.Ext(relPath))
	if kind == library.TypeSeries {
		dir := path.Dir(relPath)
		// INVARIANT: byte-equal to what reconcileSeries looks up — parsed.FolderName,
		// and its seasonKey for a season; a mismatch drops the text without an error.
		switch hostname.Lower(path.Base(base)) {
		case seriesSidecarName:
			// tops holds top-level segments only, so membership is also the
			// depth check.
			_, held := index.tops[dir]
			return dir, seriesSidecar, held
		case seasonSidecarName:
			// dirs holds a folder at any depth, so the depth is checked here.
			_, held := index.dirs[dir]
			return dir, seasonSidecar, held && strings.Count(dir, "/") == 1
		}
	}
	file, ok := index.fileFor(base)
	return file, fileSidecar, ok
}

// fileFor returns the media file whose path without extension is base,
// reporting false when there is none.
//
// A byte-for-byte match wins; failing one, base is compared in Unicode NFC, so
// a sidecar finds its video whichever form each name was written in — a Mac
// writing over SMB leaves Café decomposed beside a video another client named
// precomposed (#625). Two names differing only in normalisation are one name
// to a viewer and, on a Mac's own disk, to the filesystem too. The exact match
// goes first because a Linux share can hold both forms as two videos, and
// then each keeps the sidecars spelled exactly like it. On a string already in
// NFC, the ordinary case, norm returns it without allocating.
func (index sidecarIndex) fileFor(base string) (string, bool) {
	if file, ok := index.byBase[base]; ok {
		return file, true
	}
	file, ok := index.byNFCBase[norm.NFC.String(base)]
	return file, ok
}
