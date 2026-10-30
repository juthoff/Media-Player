package api

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"syscall"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
)

// thumbnailExtension is the suffix the scanner's own cache writes every
// thumbnail under — see scanner.thumbnailPath, which this package
// deliberately does not import for the reason imageIDPattern's comment
// gives: that function's path-safety argument holds only for an id the
// scanner minted itself, not for one arriving from a URL.
const thumbnailExtension = ".jpg"

// imageIDPattern is exactly the shape library.ImageID mints — the image
// prefix, a separator and 128 bits as 26 characters of lowercase unpadded
// base32 — checked here because, unlike every other id this package receives,
// which is looked up in the index rather than opened directly, this one is
// about to name a file. The generated server binds id as a plain string with
// no pattern check of its own — ADR 0010 records that as the gap left for
// issue #196, and this is where #196 closed it — so this package is the only
// place the check can happen before the file is resolved.
//
// It is a strict subset of the contract's shared Id pattern
// (^[A-Za-z0-9_-]{1,64}$), which stays as declared: every other identifier is
// still held to that, and the server mints nothing this tighter check refuses.
// The narrowing is deliberate (#364). Under the contract's pattern an id with
// an uppercase letter passed, and what happened next depended on the host: a
// case-insensitive filesystem — APFS on a development machine, an SMB share —
// opened the lowercase frame and served it under an ETag no scan ever issued,
// while ext4 on the Pi missed. Admitting only what the minter emits makes the
// answer the same everywhere, and leaves a caller guessing at spellings
// nothing to learn from case.
//
// The character set excludes '.', which is what makes the check load-bearing
// rather than a formality: no string matching it can spell "." or "..", so
// nothing that passes this can name a path outside thumbnailDir by lexical
// construction alone. That is a property of the string, not of what it
// resolves to — see openThumbnail's use of os.Root for the rest of the
// guarantee.
var imageIDPattern = regexp.MustCompile(`^` + regexp.QuoteMeta(library.PrefixImage) + `_[a-z2-7]{26}$`)

// errThumbnailMissing is what openThumbnail returns for every condition
// GetImage answers with the same 404 as an id naming no cached file and leaves
// out of the log: the cache directory does not exist yet, or the entry is gone
// or is not a regular file. GetImage does not distinguish further among these,
// for the reason its own doc comment gives, so nothing past openThumbnail ever
// needs to. A directory that exists but is the wrong kind, or one that changed
// out from under the confinement check below, is not one of these — both
// answer the raw error instead, which GetImage logs and turns into a 500,
// since either is a misconfiguration or an anomaly rather than an ordinary
// miss. A multiply-linked frame gets the same 404 but its own sentinel,
// errThumbnailLinked, since it is the one refusal GetImage also logs.
var errThumbnailMissing = errors.New("no cached thumbnail")

// errThumbnailLinked is what openThumbnail answers, wrapped by
// refuseLinkedThumbnail, for a regular file whose inode has more than one hard
// link (#363).
//
// A hard link passes every IsRegular check openThumbnail makes, so it is the
// one substitution those checks cannot see: anyone able to write to the cache
// directory could link the stream-signing key, which sits in the same data
// directory and so on the same device, under a frame's derivable name, and
// this unauthenticated route would serve it. GetImage answers it with the same
// 404 as errThumbnailMissing, so a caller learns nothing new, but it is kept
// distinct so GetImage can warn: unlike a miss, it is never an ordinary state.
//
// This refuses, where the matching gap in storage's refusePlantedIndex (#127)
// is meant to close with a warning only. What is at stake differs: there it is
// a file the server writes, here it is bytes handed to a caller with no
// credential, and a false positive here costs one thumbnail until the extra
// link is removed — a rescan will not rewrite a frame already present under
// its name. Link-based backups such as rsync --link-dest add links in the
// backup tree rather than in the live cache, so they do not trip it; a
// same-filesystem cp -al snapshot of the data directory does, and every
// thumbnail answers 404 with a WARN until that snapshot is removed.
var errThumbnailLinked = errors.New("the cached thumbnail has more than one hard link")

// openThumbnail opens the cached frame stored as name within dir, refusing
// any symlink or other substitution at either the directory or the entry.
//
// name must be a single local path component — GetImage's only caller
// guarantees this via imageIDPattern before it ever builds name, and nothing
// here checks it again. os.Root itself refuses an absolute name or one that
// escapes dir, but a name with an internal separator would still resolve to
// something inside dir rather than to the flat entry this function means to
// open; a future second caller must not pass this an unvalidated string.
//
// The caller owns the returned *os.File and must close it; every error
// return leaves nothing open, including the *os.Root this opens internally.
//
// dir is Lstat'ed before os.OpenRoot resolves it, and the two are compared
// with os.SameFile afterward, mirroring scanner.walk's establishment check on
// a library root (#279): os.OpenRoot resolves a path by name exactly like
// os.Open would, with no O_NOFOLLOW of its own, so a symlink or a swap
// standing at dir's name would otherwise be followed or opened rather than
// refused, and the two calls happening a moment apart leaves a window a
// substitution landing between them would pass through unnoticed. This route
// is unauthenticated, which is why a check the scanner runs once per scan on
// a path an operator configured is worth repeating on every request here,
// against a path nothing outside this server ever writes to.
//
// The entry gets the same two-sided treatment for the reason
// internal/streaming.openInRoot gives, which this mirrors after os.Root's own
// job is done: Lstat before the open is what refuses a symlink, a directory,
// a device node or a named pipe standing where a cached frame should be —
// os.Root will not, since it follows a link landing back inside the directory
// and refuses only one that escapes it — and the Stat on the descriptor
// actually opened closes the window between that decision and the open
// rather than merely narrowing it.
//
// A regular file is still refused when its inode has more than one hard link,
// answered as errThumbnailLinked. Neither stat above can tell a hard link from
// the frame the scanner wrote; the link count can, and refuseLinkedThumbnail
// gives the reason it has to be read twice.
//
// O_NONBLOCK is what keeps a named pipe substituted in that window from
// parking the request in open(2) forever: neither the write deadline
// middleware.go arms nor the request's context reaches into a blocked
// syscall to interrupt it, so nothing else here would.
//
// The *os.Root is closed before this function returns rather than held for
// the caller's use of the descriptor it opened: closing it does not affect an
// already-open *os.File, and nothing past this point opens anything else
// inside dir.
func openThumbnail(dir, name string) (*os.File, fs.FileInfo, error) {
	rootInfo, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Not a failure: nothing creates the directory until the first scan's
		// thumbnailer runs, and a server started before that has cached
		// nothing to serve, for every id, until then — see
		// config.Config.ThumbnailDir's doc for the other half of this.
		return nil, nil, errThumbnailMissing
	case err != nil:
		return nil, nil, err
	case !rootInfo.IsDir():
		return nil, nil, errors.New("the thumbnail cache path is not a directory")
	}

	root, err := os.OpenRoot(dir)
	// Not made unreachable by the Lstat above: dir can be removed in the
	// instant between the two calls, and this is what that race answers.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, errThumbnailMissing
	}
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()

	if confirmInfo, err := root.Stat("."); err != nil || !os.SameFile(rootInfo, confirmInfo) {
		if err == nil {
			err = errors.New("the thumbnail cache directory changed after it was checked")
		}
		return nil, nil, err
	}

	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Also what a swept id answers: a scan that stopped pointing at this
		// frame unlinks the file, and the row that named it is updated in the
		// same pass, so nothing above this handler could still be holding a
		// live URL for it.
		return nil, nil, errThumbnailMissing
	case err != nil:
		return nil, nil, err
	case !info.Mode().IsRegular():
		return nil, nil, errThumbnailMissing
	}

	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	// Not made unreachable by the Lstat above: a sweep unlinking this frame
	// between the two calls lands here.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, errThumbnailMissing
	}
	if err != nil {
		return nil, nil, err
	}

	// Stat'ed again on the descriptor now open, which is what closes the
	// window between the Lstat above and this open rather than merely
	// narrowing it: whatever was substituted in between, what this returns is
	// a regular file inside dir or nothing.
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, errThumbnailMissing
	}
	if err := refuseLinkedThumbnail(root, name, info); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// refuseLinkedThumbnail returns errThumbnailLinked, wrapped with the inode and
// its link count, unless opened — the stat of the descriptor openThumbnail
// holds — is the one and only name for its inode, and name inside root still
// is that name.
//
// The descriptor's stat alone pins which inode is served but not how many
// names it has: that count is live, and anyone able to write to the cache can
// unlink the planted name between the open and the fstat, so the count reads
// one while the descriptor still holds the foreign file, then link it back.
// Lstat'ing name again afterward is what closes that: a name unlinked at that
// moment fails the re-stat, and one linked back in reads two. Passing both
// needs the inode's original name gone for good, which is write access to the
// data directory rather than to the cache — a separate precondition
// cmd/mediaserver enforces at boot.
//
// A Sys() that is not a Stat_t fails closed rather than skipping the check, as
// cmd/mediaserver's signing-key load does, with an error of its own rather
// than errThumbnailLinked: a platform that reports no link count is a
// deployment fault GetImage answers with a 500, not a frame to warn about.
func refuseLinkedThumbnail(root *os.Root, name string, opened fs.FileInfo) error {
	again, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return errThumbnailMissing
	}
	if err != nil {
		return err
	}
	if !os.SameFile(opened, again) {
		return errThumbnailMissing
	}
	for _, info := range []fs.FileInfo{opened, again} {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return errors.New("the platform reports no link count for a cached thumbnail")
		}
		// Widened because Nlink's width varies by platform: uint16 on darwin,
		// uint32 on linux/arm64, uint64 on linux/amd64.
		if uint64(stat.Nlink) > 1 {
			return fmt.Errorf("%w: inode %d has %d links", errThumbnailLinked, stat.Ino, stat.Nlink)
		}
	}
	return nil
}

// GetImage serves a cached thumbnail by its image id.
//
// Unauthenticated, per ADR 0010: the id itself is the capability, since it is
// a keyed HMAC over the file it names and nothing but this server could have
// minted it. That is also why a malformed id and an id naming no cached file
// answer the identical 404 below rather than being told apart by a 400 — and
// why a frame refused for its link count answers that same 404, with only a
// WARN in the log, which names neither the id nor the path, to tell it apart.
// The operation does declare a 400 since #71, but it is the generated
// binding's, for a duplicated If-None-Match header refused before this
// handler runs; nothing about the id can produce it. ClaimPairing collapses
// its own refusals into one answer for the identical reason, and it does
// spend a 400 on a code of the wrong length; this handler spends its 400 only
// on a duplicated header, never on an id, because the id is the one thing
// here a caller working through guesses must not be told a well-shaped guess
// from a badly-shaped one about. See errThumbnailMissing and
// errThumbnailLinked for the shapes this collapses.
//
// ETag is the id itself rather than anything read off the file. The id
// already changes whenever the frame it names could have changed — it is
// derived from the file's size and modification time at the moment the scan
// extracted it — so it is a stronger cache key than the cached file's own
// stat, which a filesystem can misreport across a restore or a remount.
// Cache-Control is long-lived for the same reason: a changed frame gets a
// new id rather than reusing this one, so nothing already cached under an id
// can become stale.
//
// http.ServeContent, not this handler, decides 200 against 304: it compares
// the ETag set below with the request's If-None-Match. Range, If-Range,
// If-Match and If-Unmodified-Since are stripped from the request before
// ServeContent sees it, for internal/streaming's own reason: ServeContent
// answers all four itself, with a 206, a 416 or a bare 412 the contract
// declares none of on this operation, in a body this handler never gets a
// chance to shape into the contract's error form. Dropping them is what
// holds this handler to the statuses it may answer with: 200, 304, 404, and
// the 500 every operation carries, which openThumbnail failing for any
// reason other than errThumbnailMissing or errThumbnailLinked still produces.
// The operation's remaining status, the 400 above, is answered before this
// handler is reached and is never one of these.
//
// params is bound by the generated wrapper and deliberately unread. The only
// field on it is the contract's If-None-Match, and ServeContent reads that
// header off the request itself — passing the bound copy anywhere would be a
// second spelling of the same value with nothing to keep the two in step. It
// stays in the signature because the generated ServerInterface puts it there.
//
// Content-Type is set rather than left to ServeContent, which sniffs the first
// bytes of the file whenever it cannot infer a type from the name it was given
// — and the name given here is empty, because a real one would make ServeContent
// derive the type from an extension this handler already knows. Everything the
// cache holds is JPEG by construction: the scanner writes each frame under
// thumbnailExtension and nothing else ever creates a file in this directory.
// It goes out with nosniff, which is what makes the declared type binding on
// a browser rather than advisory — this is the one route in the API that
// hands a browser-rendered body to a request carrying no credential at all.
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, params gen.GetImageParams) {
	if !imageIDPattern.MatchString(string(id)) {
		s.missing(w, r, "no thumbnail with that identifier")
		return
	}

	// Restates scanner.thumbnailPath's layout: a flat directory, the id as the
	// whole basename plus thumbnailExtension. Re-laying that cache out is half
	// a change without this line — and that layout is a recorded decision
	// rather than a convention, since the basename is the capability itself:
	// ADR 0012 keeps the id as the on-disk name rather than storing frames
	// under a second, undisclosed one this handler would then need a key to
	// derive.
	name := string(id) + thumbnailExtension

	f, info, err := openThumbnail(s.thumbnailDir, name)
	if errors.Is(err, errThumbnailLinked) {
		// Neither the id nor the path goes into the record: the id is the
		// credential, and the path is derived from it. The inode number the
		// error carries is neither, and is what an operator finds the file by
		// (find -inum) — nothing the scanner writes has two links.
		s.logger.WarnContext(r.Context(), "refused a cached thumbnail with more than one hard link",
			"operation", "getImage", "error", err.Error())
		s.missing(w, r, "no thumbnail with that identifier")
		return
	}
	if errors.Is(err, errThumbnailMissing) {
		s.missing(w, r, "no thumbnail with that identifier")
		return
	}
	if err != nil {
		s.internalError(w, r, withoutPath(err), "getImage")
		return
	}
	defer f.Close()

	// INVARIANT: headers go on only once the descriptor is in hand — writeError
	// scrubs none of them, so hoisting these would cache a 404 body for a year.

	// 31536000 is a year in seconds, the conventional ceiling for max-age;
	// immutable (RFC 8246) is what stops a reload revalidating it anyway.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	// Quoted for streaming.entityTag's reason: net/http compares the header as
	// it stands, so an unquoted tag matches no If-None-Match and no 304 is sent.
	w.Header().Set("ETag", `"`+string(id)+`"`)
	w.Header().Set("Content-Type", "image/jpeg")
	// This is the one route in the API that answers with a browser-rendered
	// body to a request carrying no credential at all. nosniff is what stops a
	// browser overriding the Content-Type above from whatever bytes ffmpeg
	// actually wrote, on the strength of a guess about the file's contents.
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// See the doc comment above: these four headers are answered by
	// ServeContent itself, with a status and body this operation does not
	// declare. Deleting them is what keeps this handler's response to 200,
	// 304 and 404.
	r.Header.Del("Range")
	r.Header.Del("If-Range")
	r.Header.Del("If-Match")
	r.Header.Del("If-Unmodified-Since")

	http.ServeContent(w, r, "", info.ModTime(), f)
}

// withoutPath returns a filesystem error without the path it carries.
//
// A duplicate of storage's helper of the same name and same reasoning rather
// than an import of it: the two packages open files for unrelated purposes
// and neither is meant to depend on the other for a two-line function.
// Every failing syscall openThumbnail makes returns an *fs.PathError, and
// between them they render both halves of what this package would rather not
// log: os.OpenRoot names thumbnailDir itself, putting the data directory's
// layout where an operator's log aggregator or crash reporter could carry it
// further than intended, while the *os.Root methods name the id-derived
// basename and *os.File.Stat the two joined — and since ADR 0010 that id is
// the whole of getImage's authentication, so it belongs in a log even less.
// openThumbnail's two constructed errors — a misconfigured cache path and a
// directory that changed after it was checked — carry no path either way, so
// passing them through this function unwrapped costs nothing. That is the
// reasoning redactPath already applies to the request's own path, applied to
// the filesystem error GetImage's internalError call logs beside it.
//
// A type assertion and deliberately not errors.As, for storage's own reason:
// errors.As would find an *fs.PathError at any wrapping depth and discard
// every layer in between, which matters the moment a caller here starts
// adding its own "doing X: %w" context in front of one of these. Neither
// call site does that today, but the assertion is what keeps the guarantee
// from silently depending on that staying true.
func withoutPath(err error) error {
	if pathErr, ok := err.(*fs.PathError); ok {
		return pathErr.Err
	}
	return err
}
