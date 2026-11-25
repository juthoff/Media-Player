package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sync"
	"syscall"

	"github.com/juthoff/Media-Player/server/internal/api/gen"
	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/rootdir"
)

// thumbnailExtension is the suffix the scanner's own cache writes every
// thumbnail under — see scanner.thumbnailName, which this package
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
// resolves to — see openCachedFile's use of os.Root for the rest of the
// guarantee.
var imageIDPattern = regexp.MustCompile(`^` + regexp.QuoteMeta(library.PrefixImage) + `_[a-z2-7]{26}$`)

// errCachedFileMissing is what openCachedFile returns for every condition
// GetImage and GetSubtitle answer with the same 404 as an id naming no cached
// file and leave out of the log: the cache directory does not exist yet, or
// the entry is gone or is not a regular file. Neither handler distinguishes
// further among these, for the reason GetImage's doc comment gives, so nothing
// past openCachedFile ever needs to. A directory that exists but is the wrong
// kind, or one that changed out from under the confinement check below, is not
// one of these — both answer the raw error instead, which the handler logs and
// turns into a 500, since either is a misconfiguration or an anomaly rather
// than an ordinary miss. A multiply-linked file gets the same 404 but its own
// sentinel, errCachedFileLinked, since it is the one refusal both handlers also
// log.
var errCachedFileMissing = errors.New("no cached file")

// errCachedFileLinked is what openCachedFile answers, wrapped by
// refuseLinkedCachedFile, for a regular file whose inode has more than one hard
// link (#363).
//
// A hard link passes every IsRegular check openCachedFile makes, so it is the
// one substitution those checks cannot see: anyone able to write to a cache
// directory could link the stream-signing key, which sits in the same data
// directory and so on the same device, under a cached file's derivable name,
// and getImage — which is unauthenticated — would serve it to anyone, and
// getSubtitle to any paired device. Both answer it with the same 404 as
// errCachedFileMissing, so a caller learns nothing new, but it is kept distinct
// so the handler can warn: unlike a miss, it is never an ordinary state.
//
// This refuses, where the matching gap in storage's refusePlantedIndex (#127)
// is meant to close with a warning only. What is at stake differs: there it is
// a file the server writes, here it is bytes handed straight to a caller —
// one with no credential at all on getImage — and a false positive costs one
// thumbnail or one subtitle track until the extra link is removed, since a
// rescan will not rewrite a cached file already present under its name.
// Link-based backups such as rsync --link-dest add links in the backup tree
// rather than in the live cache, so they do not trip it; a same-filesystem
// cp -al snapshot of the data directory does, and every cached thumbnail and
// subtitle answers 404 with a WARN until that snapshot is removed.
var errCachedFileLinked = errors.New("the cached file has more than one hard link")

// openCachedFile opens the file stored as name within the cache directory
// dir, refusing any symlink or other substitution at either the directory or
// the entry. kind names the cache — "thumbnail", "subtitle" — in the two errors
// whose text would otherwise not say which directory is misconfigured.
//
// foreign is the owner predicate the opened directory is held to
// (Server.ownerCheck): a directory it reports foreign is refused with an error
// naming its owner's uid and no path, before any entry in it is looked at
// (#708).
//
// name must be a single local path component — both callers guarantee this
// with their id pattern (imageIDPattern, subtitleIDPattern) before they ever
// build name, and nothing here checks it again. os.Root itself refuses an
// absolute name or one that escapes dir, but a name with an internal separator
// would still resolve to something inside dir rather than to the flat entry
// this function means to open; a future caller must not pass this an
// unvalidated string.
//
// The caller owns the returned *os.File and must close it; every error
// return leaves nothing open, including the *os.Root this opens internally.
//
// dir is opened through rootdir.Open, the same establishment check the scanner
// makes on a library root (#279): os.OpenRoot resolves a path by name exactly
// like os.Open would, with no O_NOFOLLOW of its own, so a symlink or a swap
// standing at dir's name would otherwise be followed or opened rather than
// refused. getImage is unauthenticated and getSubtitle hands over spoken
// dialogue, which is why a check the scanner runs once per scan on a path an
// operator configured is worth repeating on every request here, against a
// path nothing outside this server ever writes to.
//
// The entry gets the same two-sided treatment for the reason
// internal/streaming.openInRoot gives, which this mirrors after os.Root's own
// job is done: Lstat before the open is what refuses a symlink, a directory,
// a device node or a named pipe standing where a cached file should be —
// os.Root will not, since it follows a link landing back inside the directory
// and refuses only one that escapes it — and the Stat on the descriptor
// actually opened closes the window between that decision and the open
// rather than merely narrowing it.
//
// A regular file is still refused when its inode has more than one hard link,
// answered as errCachedFileLinked. Neither stat above can tell a hard link
// from the file the scanner wrote; the link count can, and
// refuseLinkedCachedFile gives the reason it has to be read twice.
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
func openCachedFile(dir, name, kind string, foreign ownerPredicate) (*os.File, fs.FileInfo, error) {
	root, err := rootdir.Open(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Not a failure: nothing creates either cache directory until a scan
		// has something to put in it — the subtitle cache never, on a boot
		// that built no converter — and a server started before that has
		// cached nothing to serve, for every id, until then; see the docs on
		// config.Config.ThumbnailDir and SubtitleDir for the other half of
		// this. Matched through an *rootdir.OpenError too: dir can be removed
		// in the instant between rootdir's Lstat and its open, and that race
		// answers the same.
		return nil, nil, errCachedFileMissing
	case errors.Is(err, rootdir.ErrNotDirectory):
		return nil, nil, fmt.Errorf("the %s cache path is not a directory", kind)
	case err != nil:
		return nil, nil, err
	}
	defer root.Close()

	// The scanner refuses to write into a cache directory a third uid owns
	// (#705), and the same owner could still swap a file this is about to
	// serve (#708), so such a directory is not served from at all. Asked of
	// "." on the root just opened rather than of dir by name, so the stat is of
	// the very directory the entry is opened from. Not a 404: like a cache path
	// that is not a directory, it is a deployment fault for an operator to
	// chown, and the 500's log record is what tells them.
	self, err := root.Stat(".")
	if err != nil {
		return nil, nil, err
	}
	if uid, refused := foreign(self.Sys()); refused {
		return nil, nil, &foreignCacheDirError{kind: kind, uid: uid}
	}

	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Also what a swept id answers: a scan that stopped pointing at this
		// file unlinks it, and the row that named it is updated in the same
		// pass, so nothing above this handler could still be holding a live
		// reference to it.
		return nil, nil, errCachedFileMissing
	case err != nil:
		return nil, nil, err
	case !info.Mode().IsRegular():
		return nil, nil, errCachedFileMissing
	}

	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	// Not made unreachable by the Lstat above: a sweep unlinking this file
	// between the two calls lands here.
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, errCachedFileMissing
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
		return nil, nil, errCachedFileMissing
	}
	if err := refuseLinkedCachedFile(root, name, info); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// refuseLinkedCachedFile returns errCachedFileLinked, wrapped with the inode
// and its link count, unless opened — the stat of the descriptor
// openCachedFile holds — is the one and only name for its inode, and name
// inside root still is that name.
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
// than errCachedFileLinked: a platform that reports no link count is a
// deployment fault the handler answers with a 500, not a file to warn about.
func refuseLinkedCachedFile(root *os.Root, name string, opened fs.FileInfo) error {
	again, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return errCachedFileMissing
	}
	if err != nil {
		return err
	}
	if !os.SameFile(opened, again) {
		return errCachedFileMissing
	}
	for _, info := range []fs.FileInfo{opened, again} {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return errors.New("the platform reports no link count for a cached file")
		}
		// Widened because Nlink's width varies by platform: uint16 on darwin,
		// uint32 on linux/arm64, uint64 on linux/amd64.
		if uint64(stat.Nlink) > 1 {
			return fmt.Errorf("%w: inode %d has %d links", errCachedFileLinked, stat.Ino, stat.Nlink)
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
// from a badly-shaped one about. See errCachedFileMissing and
// errCachedFileLinked for the shapes this collapses.
//
// A frame every title carrying it sits under a root this boot was not
// configured with answers that same 404 too (#639), so a dropped library's
// thumbnails stop being redeemable along with its titles; an id no row
// carries is left to the sweep, as GetSubtitle explains.
//
// It is deliberately not rate limited, unlike the pairing routes (#683). The
// package doc's "What authenticates, and where" says why, and what a flood of
// random ids, from a LAN host or a page in a household browser, still costs.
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
// the 500 every operation carries, which openCachedFile failing for any
// reason other than errCachedFileMissing or errCachedFileLinked still produces.
// The operation's remaining status, the 400 above, is answered before this
// handler is reached and is never one of these.
//
// The gen.GetImageParams the generated wrapper binds is deliberately unread,
// hence its blank name. The only field on it is the contract's If-None-Match,
// and ServeContent reads that header off the request itself — passing the
// bound copy anywhere would be a second spelling of the same value with
// nothing to keep the two in step. It stays in the signature because the
// generated ServerInterface puts it there.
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
func (s *Server) GetImage(w http.ResponseWriter, r *http.Request, id gen.ImageId, _ gen.GetImageParams) {
	s.serveCachedFile(w, r, string(id), thumbnailCache(s.thumbnailDir, s.db.Images().OwningLibraries))
}

// thumbnailCache describes the thumbnail cache rooted at dir to
// serveCachedFile, with the headers GetImage's doc comment gives the reasons
// for: public caching, since the route takes no credential, and image/jpeg,
// which is everything the scanner writes there. owners is
// storage.ImageRepo.OwningLibraries.
func thumbnailCache(dir string, owners ownerLookup) cachedFileSpec {
	return cachedFileSpec{
		owners:       owners,
		pattern:      imageIDPattern,
		dir:          dir,
		extension:    thumbnailExtension,
		kind:         "thumbnail",
		operation:    "getImage",
		cacheControl: "public, " + immutableMaxAge,
		contentType:  "image/jpeg",
	}
}

// immutableMaxAge is the freshness both cache routes answer with, after their
// public or private directive. 31536000 is a year in seconds, the conventional
// ceiling for max-age; immutable (RFC 8246) is what stops a reload
// revalidating it anyway. Neither cache ever changes a file under its id — a
// changed file gets a new id — so nothing cached under one can become stale.
const immutableMaxAge = "max-age=31536000, immutable"

// cachedFileSpec is what tells one of the server's flat, id-named caches apart
// from another for serveCachedFile: everything GetImage and GetSubtitle do not
// share.
type cachedFileSpec struct {
	// pattern is the exact shape the scanner mints ids in for this cache,
	// checked before the id names any file — see imageIDPattern for why it is
	// load-bearing rather than a formality.
	pattern *regexp.Regexp
	// dir is the cache directory, opened through openCachedFile.
	dir string
	// extension is the suffix the scanner writes every file in dir under.
	extension string
	// kind names the cache in prose: the 404 message, the hard-link warning and
	// openCachedFile's not-a-directory error.
	kind string
	// operation is the contract's operationId, which the WARN and 500 records
	// carry so an operator can tell the two caches' records apart.
	operation string
	// cacheControl is the response's Cache-Control value.
	cacheControl string
	// contentType is the response's Content-Type — set rather than sniffed,
	// since every file in dir is that type by construction.
	contentType string
	// owners is the storage repository's OwningLibraries for this cache.
	// serveCachedFile refuses an id every owner of which is a root this boot
	// was not configured with (#639).
	owners ownerLookup
}

// ownerLookup returns the library roots of every index row carrying id: the
// shape of storage.ImageRepo.OwningLibraries and
// storage.WebVTTRepo.OwningLibraries, which is what a cachedFileSpec asks
// before it serves a file.
type ownerLookup func(ctx context.Context, id string) ([]string, error)

// ownedOnlyByUnconfiguredRoots reports whether owners names at least one root
// and none of them is configured: a cached file only titles under dropped
// roots carry, which serveCachedFile answers as a miss for the reason
// Server.libraries gives the catalog. An id no row carries is not refused
// here — the sweep after a clean scan of every root is what removes those
// (see GetSubtitle).
func (s *Server) ownedOnlyByUnconfiguredRoots(owners []string) bool {
	return len(owners) > 0 && !slices.ContainsFunc(owners, s.configured)
}

// foreignCacheDirError is what openCachedFile refuses a cache directory owned
// by neither this server nor root with (#708). Its own type so serveCachedFile
// can log it once per directory rather than once per request (#770).
type foreignCacheDirError struct {
	// kind is the cache's word in prose: "thumbnail" or "subtitle".
	kind string
	// uid is the directory's owner.
	uid uint32
}

// Error names the cache and the owner's uid, and not the path.
func (e *foreignCacheDirError) Error() string {
	return fmt.Sprintf("the %s cache directory is owned by uid %d, neither this server nor root", e.kind, e.uid)
}

// faultOnce remembers which cache directories have had their foreign-owner
// fault logged, so serveCachedFile logs it once while it persists (#770). The
// zero value is ready to use, and it guards itself: unlike the set-once fields
// beside it on Server, every request may touch it.
type faultOnce struct {
	// mu guards logged.
	mu sync.Mutex
	// logged holds the directories whose fault has been logged and not since
	// cleared.
	logged map[string]struct{}
}

// first reports whether key's fault is not yet logged, and marks it logged.
func (f *faultOnce) first(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, seen := f.logged[key]; seen {
		return false
	}
	if f.logged == nil {
		f.logged = make(map[string]struct{})
	}
	f.logged[key] = struct{}{}
	return true
}

// clear forgets key, so its fault is logged again should it come back.
func (f *faultOnce) clear(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.logged, key)
}

// serveCachedFile answers a request for the cached file id names in the cache
// spec describes. GetImage's doc comment gives the reasoning behind every step
// here, which both cache routes share: the id-shape check that collapses a
// malformed id into the same 404 as a missing one, the confinement
// openCachedFile applies, the WARN for a multiply-linked file, the quoted id
// as the ETag, and the four conditional headers stripped so ServeContent
// answers only 200 or 304.
func (s *Server) serveCachedFile(w http.ResponseWriter, r *http.Request, id string, spec cachedFileSpec) {
	notFound := "no " + spec.kind + " with that identifier"
	if !spec.pattern.MatchString(id) {
		s.missing(w, r, notFound)
		return
	}

	// After the shape check, so a malformed id never costs an index read, and
	// before the open, so a refused id answers the same 404 — never a 304 —
	// whether or not its file is still on disk.
	owners, err := spec.owners(r.Context(), id)
	if err != nil {
		s.internalError(w, r, err, spec.operation)
		return
	}
	if s.ownedOnlyByUnconfiguredRoots(owners) {
		s.missing(w, r, notFound)
		return
	}

	// Restates the scanner's layout (scanner.thumbnailName,
	// scanner.subtitleName): a flat directory, the id as the whole basename
	// plus the extension. Re-laying either cache out is half a change without
	// this line — and that layout is a recorded decision rather than a
	// convention, since for thumbnails the basename is the capability itself:
	// ADR 0012 keeps the id as the on-disk name rather than storing frames
	// under a second, undisclosed one this handler would then need a key to
	// derive.
	name := id + spec.extension

	f, info, err := openCachedFile(spec.dir, name, spec.kind, s.ownerCheck())
	var refused *foreignCacheDirError
	if errors.As(err, &refused) {
		// Still a 500 every time, but logged once while it lasts: the library grid
		// sends many requests a page, and one chown is the whole fix (#770).
		if s.foreignCacheLogged.first(spec.dir) {
			s.internalError(w, r, err, spec.operation)
			return
		}
		s.writeError(w, r, http.StatusInternalServerError, codeInternal, internalErrorMessage, "")
		return
	}
	// Any other outcome means the owner check passed or never ran, so a fault
	// that comes back later is news again.
	s.foreignCacheLogged.clear(spec.dir)
	if errors.Is(err, errCachedFileLinked) {
		// Neither the id nor the path goes into the record: for getImage the id
		// is the credential, for getSubtitle it is redacted from every log
		// (ADR 0019), and the path is derived from it. The inode number the
		// error carries is neither, and is what an operator finds the file by
		// (find -inum) — nothing the scanner writes has two links.
		s.logger.WarnContext(r.Context(), "refused a cached "+spec.kind+" with more than one hard link",
			"operation", spec.operation, "error", err.Error())
		s.missing(w, r, notFound)
		return
	}
	if errors.Is(err, errCachedFileMissing) {
		s.missing(w, r, notFound)
		return
	}
	if err != nil {
		s.internalError(w, r, withoutPath(err), spec.operation)
		return
	}
	defer f.Close()

	// INVARIANT: headers go on only once the descriptor is in hand — writeError
	// scrubs none of them, so hoisting these would cache a 404 body for a year.

	w.Header().Set("Cache-Control", spec.cacheControl)
	// Quoted for streaming.entityTag's reason: net/http compares the header as
	// it stands, so an unquoted tag matches no If-None-Match and no 304 is sent.
	w.Header().Set("ETag", `"`+id+`"`)
	w.Header().Set("Content-Type", spec.contentType)
	// nosniff is what stops a browser overriding the Content-Type above from
	// whatever bytes ffmpeg actually wrote, on the strength of a guess about
	// the file's contents.
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// See GetImage's doc comment: these four headers are answered by
	// ServeContent itself, with a status and body neither operation declares.
	// Deleting them is what keeps the response to 200, 304 and 404.
	r.Header.Del("Range")
	r.Header.Del("If-Range")
	r.Header.Del("If-Match")
	r.Header.Del("If-Unmodified-Since")

	http.ServeContent(w, r, "", info.ModTime(), f)
}

// ownerPredicate reports the uid owning a cache directory, from its
// fs.FileInfo.Sys(), and whether that owner is foreign: neither this process
// nor root. foreignCacheDirOwner is the real one.
type ownerPredicate func(sys any) (uid uint32, foreign bool)

// ownerCheck returns the owner predicate this Server holds its cache
// directories to: ownerCheckOverride when a test has set one,
// foreignCacheDirOwner otherwise.
func (s *Server) ownerCheck() ownerPredicate {
	if s.ownerCheckOverride != nil {
		return s.ownerCheckOverride
	}
	return foreignCacheDirOwner
}

// foreignCacheDirOwner reports the uid owning a cache directory and whether
// that owner is somebody other than this process and root.
//
// A copy of internal/scanner's predicate of the same name, which refuses to
// write into such a directory (#705), and not an import of it, for the reason
// withoutPath is a copy: the two packages open the cache for unrelated purposes
// and neither depends on the other. The rule is the one mode bits cannot
// answer — the owner's own write bit survives every chmod, so a third,
// unprivileged owner can replace a cached file under its id (#202, #708)
// however narrow the mode is.
//
// sys is fs.FileInfo.Sys(). It fails closed: an owner that cannot be read is
// not an owner that is fine. The uid returned with a failed assertion is zero
// and means nothing.
func foreignCacheDirOwner(sys any) (uid uint32, foreign bool) {
	stat, ok := sys.(*syscall.Stat_t)
	if !ok || stat == nil {
		return 0, true
	}
	return stat.Uid, stat.Uid != 0 && int(stat.Uid) != os.Geteuid()
}

// withoutPath returns a filesystem error without the path it carries.
//
// A duplicate of storage's helper of the same name and same reasoning rather
// than an import of it: the two packages open files for unrelated purposes
// and neither is meant to depend on the other for a two-line function.
// Every failing syscall openCachedFile makes returns an *fs.PathError, and
// between them they render both halves of what this package would rather not
// log: os.OpenRoot names the cache directory itself, putting the data directory's
// layout where an operator's log aggregator or crash reporter could carry it
// further than intended, while the *os.Root methods name the id-derived
// basename and *os.File.Stat the two joined — and since ADR 0010 an image id
// is the whole of getImage's authentication, so it belongs in a log even less;
// a subtitle id is kept out on the same terms, as the request log keeps it out.
// What rootdir.Open refuses the cache directory with — a misconfigured cache
// path, a directory that changed after it was checked, or os.OpenRoot's own
// failure — carries no path either way, since rootdir strips it before
// returning, so passing it through this function costs nothing. That is the
// reasoning redactPath already applies to the request's own path, applied to
// the filesystem error the internalError calls in GetImage and GetSubtitle log
// beside it.
//
// A type assertion and deliberately not errors.As, for storage's own reason:
// errors.As would find an *fs.PathError at any wrapping depth and discard
// every layer in between, which matters the moment a caller here starts
// adding its own "doing X: %w" context in front of one of these. Neither
// call site does that today, but the assertion is what keeps the guarantee
// from silently depending on that staying true.
func withoutPath(err error) error {
	if pathErr, ok := err.(*fs.PathError); ok { //nolint:errorlint // bare only, see above
		return pathErr.Err
	}
	return err
}
