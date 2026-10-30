package streaming

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/juthoff/Media-Player/server/internal/library"
	"github.com/juthoff/Media-Player/server/internal/storage"
)

// streamPathPrefix is where a signed URL is rooted, matching the contract's
// /stream/{token} and the prefix the api package's request log redacts on.
const streamPathPrefix = "/stream/"

// notPlayableGone is the reason reported when the index holds a playable file
// that is not on the mount any more. The contract's 409 covers this case
// explicitly — "a file that has gone missing from the mount since the last
// scan" — and the sentence names no path.
const notPlayableGone = "the file is no longer on the mount"

// Options configures New.
type Options struct {
	// DB is the open index, used to resolve a title to a file and a root.
	// Required.
	DB *storage.DB
	// Logger records the little this package has to say. Required.
	Logger *slog.Logger
	// SigningKey is the text the HMAC secret is derived from — an operator's
	// configured value, or one the caller generated for itself. It may be empty,
	// or shorter than MinSigningKeyBytes, in either of which cases both
	// operations fail closed; see New. A caller that provisions its own key, as
	// cmd/mediaserver does, will not reach the empty case.
	SigningKey []byte
	// Lifetime is how long an issued URL lives. Zero means DefaultLifetime;
	// negative, or longer than MaxLifetime, is an error rather than a value
	// clamped into range — a caller asking for a window this package will not
	// honour has misconfigured something, and a silent clamp would hide it.
	// cmd/mediaserver fills this from config.Streaming.Lifetime, which
	// Config.Validate has already held to the same two bounds, so in the
	// server these refusals are a second line rather than the first.
	Lifetime time.Duration
	// IdleTimeout bounds how long a stream may make no progress. Zero means
	// defaultIdleTimeout, and so does a negative value: unlike Lifetime this
	// is not range-checked here, it is resolved per response by
	// newDeadlineWriter, which treats anything at or below zero as the
	// default. A caller that wants a nonsense value reported rather than
	// absorbed has to check it itself, as config.Config.Validate does.
	IdleTimeout time.Duration
	// Now is the clock expiry is minted and checked against. Nil means
	// time.Now.
	//
	// It is a seam for a test that needs to pin or advance time, not a
	// setting: nothing in the server's configuration reaches it, and
	// cmd/mediaserver leaves it nil deliberately.
	Now func() time.Time
	// Roots is the set of library root paths cmd/mediaserver was actually
	// configured with this boot. A library row locate resolves to a path
	// outside this set is refused rather than opened, because the index is not
	// evidence of configuration: LibraryRepo.Sync never deletes a row, so a
	// root an earlier boot configured still resolves out of the index for as
	// long as that index survives.
	//
	// Membership is exact after filepath.Clean — not a prefix test, and no
	// symlink is resolved on either side. A root spelled here differently from
	// the way it was spelled when its row was written therefore refuses every
	// title beneath it, which is why a caller should pass the same values it
	// hands LibraryRepo.Sync rather than a separately derived list. Duplicate
	// entries are harmless.
	//
	// Nil or empty means no root is trusted and nothing plays. That is not an
	// error and New does not treat it as one: it is the correct state for a
	// caller that configures no libraries at all, which has nothing to serve.
	Roots []string
}

// Streamer issues signed URLs for titles and serves the bytes behind them.
//
// The two halves are one type because they are one secret: a signer without a
// verifier mints credentials nothing checks, and a verifier without a signer
// accepts credentials nothing issues.
//
// It is safe for concurrent use. Every field is set once by New and never
// written again, the same rule api.Server documents and for the same reason;
// storage.DB is a pair of pools and Signer holds a private key copy.
type Streamer struct {
	// db is the index a title is resolved through.
	db *storage.DB
	// logger receives the deadline warning below and nothing else.
	logger *slog.Logger
	// signer mints and verifies tokens. Nil when no usable signing key is
	// configured — absent or below MinSigningKeyBytes — which is the one state
	// both operations check for first.
	signer *Signer
	// lifetime is how long an issued URL lives, already resolved by New: never
	// zero, and never past MaxLifetime.
	lifetime time.Duration
	// idleTimeout bounds how long a stream may stall. Unresolved, unlike
	// lifetime — Options.IdleTimeout is stored as given, and zero or less
	// becomes defaultIdleTimeout in newDeadlineWriter, where every response
	// passes anyway.
	idleTimeout time.Duration
	// now is the clock, kept alongside the signer's copy so that Issue can
	// compute the expiry it reports without asking the signer to.
	now func() time.Time
	// roots is Options.Roots as a set, each entry filepath.Clean'd once here so
	// locate's membership check normalises only the stored row it is testing.
	// Never nil, and empty when no library was configured — in which state
	// locate trusts no root and no title resolves.
	roots map[string]struct{}
}

// New returns a Streamer ready to use.
//
// An unusable signing key is accepted rather than refused, which is a
// deliberate choice about where a misconfigured deployment fails. The add-on
// supervisor restarts a container that exits, so refusing to build here would
// turn a missing environment variable into a restart loop and take browsing
// away from a household that could still browse — the same judgement main.go
// records for a missing mount and a missing ffprobe. Playback alone fails:
// Issue returns ErrUnsigned, and Serve refuses every token before computing
// anything.
//
// A key below MinSigningKeyBytes lands in that same state rather than in an
// error, for the same reason: it is a configuration a household can fix from
// the add-on's own settings page, and it should cost them playback until they
// do, not the server. Nothing is logged about it here — main's startup warning
// is the single voice on the subject, and a second line naming the same
// condition in different words would only invite an operator to fix one of
// them.
//
// Returns an error when DB or Logger is nil, when Lifetime is negative or
// exceeds MaxLifetime, and for any signing-key failure that is neither an absent
// nor a too-short key — that last one is a fault in this build rather than in a
// configuration, which is exactly why it is not collapsed with the other two.
func New(opts Options) (*Streamer, error) {
	if opts.DB == nil {
		return nil, errors.New("streaming: an index is required")
	}
	if opts.Logger == nil {
		return nil, errors.New("streaming: a logger is required")
	}
	// The cap is applied here, where a lifetime is chosen. Verify applies the
	// same cap from the other side, as the furthest ahead of its clock an
	// expiry may lie, which is what bounds a backward clock step; the package
	// doc carries why. Raising the cap widens both.
	if opts.Lifetime > MaxLifetime {
		return nil, fmt.Errorf("streaming: a URL lifetime of %s exceeds the %s cap", opts.Lifetime, MaxLifetime)
	}
	if opts.Lifetime < 0 {
		return nil, fmt.Errorf("streaming: a URL lifetime of %s is negative", opts.Lifetime)
	}

	now := opts.Now
	if now == nil {
		now = time.Now
	}
	lifetime := opts.Lifetime
	if lifetime == 0 {
		lifetime = DefaultLifetime
	}

	// Cleaned on both sides (see locate) because membership is a lexical string
	// match: a symlink or bind mount naming a configured root is a different key.
	// Empty entries are skipped rather than cleaned: filepath.Clean("") is ".",
	// and keying that in would trust the process's working directory, which is
	// not a library root under any configuration this package accepts.
	roots := make(map[string]struct{}, len(opts.Roots))
	for _, r := range opts.Roots {
		if r == "" {
			continue
		}
		roots[filepath.Clean(r)] = struct{}{}
	}

	s := &Streamer{
		db:          opts.DB,
		logger:      opts.Logger,
		lifetime:    lifetime,
		idleTimeout: opts.IdleTimeout,
		now:         now,
		roots:       roots,
	}

	// Both refusals NewSigner can reach over a key alone collapse to the same
	// thing here — no signer, so both operations fail closed — while anything
	// else it might return is a fault in this build rather than in a
	// configuration, and has to surface.
	switch signer, err := NewSigner(opts.SigningKey, now); {
	case err == nil:
		s.signer = signer
	case errors.Is(err, ErrUnsigned), errors.Is(err, ErrKeyTooShort):
		// Deliberately empty: s.signer stays nil, which is the fail-closed state
		// Issue and Serve both check for first. Returning err here is the boot
		// loop this constructor's doc exists to rule out.
	default:
		return nil, err
	}
	return s, nil
}

// Grant is a signed URL and the moment it stops working.
type Grant struct {
	// URL plays one title until ExpiresAt. It is a bearer credential for that
	// file: it must never be written to a log, a metric label or a trace, and a
	// client should fetch a fresh one rather than persist this.
	URL string
	// ExpiresAt is the expiry inside the token, to the second.
	ExpiresAt time.Time
}

// Unsigned reports whether s has no usable signing key configured, the same
// condition Issue and Serve both refuse on.
//
// This is the one piece of that state anything outside the package is meant
// to read, and it exists for a monitor rather than for a request: the server
// boots and /healthz answers 200 either way — a bad signing key costs a
// deployment its playback and not its boot, the judgement New's own doc
// records, so nothing before this method let an operator or a monitoring
// tool tell "up and can stream" from "up and cannot" short of trying to
// stream and reaching one of the failures that state produces.
// getServerInfo is what surfaces it; see issue #105.
//
// signer is set once by New and never written again, so this is a
// configuration fact rather than a transient one: it cannot flip from true
// to false without a restart, even once the configured key has been fixed —
// on disk, or in MEDIAPLAYER_STREAMING_SIGNING_KEY.
func (s *Streamer) Unsigned() bool {
	return s.signer == nil
}

// Issue returns a signed URL that plays one title.
//
// Whether the file is actually there is checked here rather than at play time.
// The contract asks for that twice over — the operation "rejects titles whose
// file cannot be direct-played here rather than at play time, so a client never
// hands a dead URL to a video element", and its 409 names a file that has gone
// missing since the last scan. The cost is one stat per playback, not per range
// request; the exposure is that a wedged mount makes this block for the mount's
// own timeout rather than failing fast, which is the same exposure the scanner
// already carries.
//
// device is recorded in the token for attribution only. See UnpairedDevice.
//
// Returns ErrUnsigned when no usable signing key is configured,
// ErrTitleNotFound when the index holds no such title, and a *NotPlayableError
// both when the last probe refused the file and when it has left the mount
// since — the contract puts both in the same 409. Anything else is an index
// fault and must not be rendered as a 404. ctx bounds the index queries only;
// the existence check runs against the mount without one.
func (s *Streamer) Issue(ctx context.Context, itemType library.ItemType, itemID, device string) (Grant, error) {
	if s.signer == nil {
		return Grant{}, ErrUnsigned
	}

	file, root, err := s.locate(ctx, itemType, itemID)
	if err != nil {
		return Grant{}, err
	}
	if !file.Playable {
		return Grant{}, &NotPlayableError{Reason: playabilityReason(file)}
	}
	if err := statInRoot(root.Path, file.RelativePath); err != nil {
		// A 409 rather than the 404 Serve would give, because the title itself
		// is indexed and a client asking for it was not wrong; what has changed
		// is the mount, and the contract puts that case here.
		return Grant{}, &NotPlayableError{Reason: notPlayableGone}
	}

	expiresAt := s.now().Add(s.lifetime).UTC().Truncate(time.Second)
	token, err := s.signer.Sign(Claims{
		ItemType:  itemType,
		ItemID:    itemID,
		Device:    device,
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return Grant{}, err
	}
	return Grant{URL: streamPathPrefix + token, ExpiresAt: expiresAt}, nil
}

// Serve writes the bytes of the file a token names, with range support.
//
// It writes only responses that succeed — 200, 206 and 304, all of them by
// http.ServeContent. Every refusal is returned instead, for the api package to
// render in the contract's error shape, so that shape stays defined in one
// place and this package never imports the generated types.
//
// That division survives a failure mid-copy for a stronger reason than tidiness:
// http.ServeContent returns nothing and discards the copy error itself, so there
// is no error to report after the handoff even in principle. Every error this
// function can return is therefore raised before a byte is written.
//
// Two qualifications on "writes only what succeeds". It sets ETag, Content-Type
// and Cache-Control before the range check can still refuse, so a 416 rendered
// by the caller carries the entity tag of the file it was refused against. And
// it modifies r: a Range header the request may not use is stripped, as are
// If-Match and If-Unmodified-Since, so that this package's verdict and
// ServeContent's own can never be two different verdicts.
//
// Returns ErrTokenRejected for a token that is malformed, badly signed or
// expired, and for every token when no usable signing key is configured; ErrFileGone
// when the token no longer resolves to bytes; and a *RangeError, carrying the
// file's length, for a Range header this server will not serve. Anything else is
// a fault in this package and must reach the caller as a 500 rather than a 403.
func (s *Streamer) Serve(w http.ResponseWriter, r *http.Request, token string) error {
	// Before anything else, including any hashing. An HMAC over an empty key is
	// a perfectly valid HMAC, so a server with no key configured would otherwise
	// accept tokens minted by anyone who knows this format — a hole that looks
	// exactly like a working server from the outside.
	if s.signer == nil {
		return ErrTokenRejected
	}

	claims, err := s.signer.Verify(token)
	if err != nil {
		if rejected(err) {
			return ErrTokenRejected
		}
		// Not a bad token but a fault in this package. Laundering it into a 403
		// would hide it behind the status a forger already expects.
		return err
	}

	// Only now is the mount touched. Signature and expiry are both settled
	// above, which is what stops a bad token being used to probe which files
	// exist.
	file, root, err := s.locate(r.Context(), claims.ItemType, claims.ItemID)
	if err != nil {
		if errors.Is(err, ErrTitleNotFound) {
			// The token is good and the title has since left the index. To the
			// caller that is indistinguishable from the file being gone, and the
			// contract has one status for it.
			return ErrFileGone
		}
		return err
	}

	f, info, err := openInRoot(root.Path, file.RelativePath)
	if err != nil {
		return err
	}
	defer f.Close()

	// Size, modification time and therefore the entity tag come from the open
	// descriptor, never from the index row. A row the last scan left stale would
	// otherwise produce a Content-Range whose total disagrees with the bytes
	// actually sent, which is worse than being out of date.
	etag := entityTag(info)
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", contentTypeFor(file.RelativePath))

	// The URL that reached here is a bearer credential, so the response is not
	// something to leave in a shared cache keyed on it. private rather than
	// no-store: the client may keep the bytes, which is what makes a seek cheap,
	// but nothing between here and it may.
	w.Header().Set("Cache-Control", "private")

	// If-Match and If-Unmodified-Since are dropped rather than honoured. The
	// contract declares neither on this operation, and ServeContent answers both
	// with a bare 412 — a status nothing here can shape into the contract's error
	// body, because ServeContent writes it itself. Dropping them keeps the
	// promise that this package produces only 200, 206 and 304; a client that
	// sends one is not a client of this API, and gets the file.
	r.Header.Del("If-Match")
	r.Header.Del("If-Unmodified-Since")

	// A validator that does not match means the range is disregarded and the
	// whole file is sent. Stripping the header here is what keeps this
	// package's verdict and ServeContent's own the same one.
	if !ifRangeMatches(r, etag, info.ModTime()) {
		r.Header.Del("Range")
	}

	decision, err := checkRange(r.Header.Get("Range"), info.Size())
	if err != nil {
		return err
	}
	if decision == rangeIgnored {
		r.Header.Del("Range")
	}

	dw := newDeadlineWriter(w, s.idleTimeout)
	// Armed once here so that a 304 or a small first write is bounded too, and
	// so a writer that cannot take a deadline is reported once per request
	// rather than once per chunk. ErrNotSupported is the httptest case and is
	// already absorbed; anything else means a wrapper was added without an
	// Unwrap method, which would silently unbound every stream.
	if err := dw.arm(); err != nil {
		s.logger.WarnContext(r.Context(), "could not set a write deadline on a stream", "error", err)
	}

	// The name is empty on purpose. ServeContent uses it only to guess a content
	// type, which is already set above, and passing a filename would put a
	// fragment of the mount's layout one bug away from a response header.
	//
	// Everything the contract asks for on 200, 206 and 304 comes from here:
	// Accept-Ranges, Content-Length, Content-Range, Last-Modified, and a 304
	// that keeps the ETag while dropping the content headers.
	http.ServeContent(dw, r, "", info.ModTime(), pinnedFile{File: f, size: info.Size()})
	return nil
}

// pinnedFile reports one fixed length however the file underneath it changes.
//
// http.ServeContent does not take a size; it measures the content by seeking to
// the end. That is a second measurement, taken after the one checkRange was
// given, and the mount is writable by anyone on the share — so a file truncated
// in between leaves this package having approved a range that ServeContent then
// refuses with a text/plain body of its own, stripping the entity tag on the way
// out. Both measurements come from the same stat instead.
//
// The file shrinking under a request it has already approved is still a short
// body, which nothing can prevent. What this removes is the mis-shaped refusal.
//
// It embeds *os.File rather than wrapping it in an io.SectionReader because
// net.sendFile type-asserts the reader to syscall.Conn: embedding promotes
// SyscallConn and the kernel copy survives, where a SectionReader would fail the
// assertion and quietly send every byte through userspace.
type pinnedFile struct {
	*os.File
	// size is the length reported for a seek to the end, taken from the stat
	// that also produced the entity tag.
	size int64
}

// Seek answers a seek to the end from the recorded size, and forwards every
// other seek. ServeContent asks for the end only to measure, and always seeks
// back to a real offset before reading, so the file position is never left
// where this answer implies.
func (f pinnedFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekEnd {
		return f.size + offset, nil
	}
	return f.File.Seek(offset, whence)
}

// locate resolves a title to its file and the root that file lives under, and
// refuses the title unless that root is one this boot was configured with.
//
// The root check is what keeps a stored path from outliving its own
// configuration. LibraryRepo.Sync never deletes a row, so a root removed from
// the configuration still resolves here, unaltered, for as long as the index
// survives; trusting the row would go on serving bytes from a path nobody has
// configured since. It is checked against Options.Roots rather than against
// the table for that reason. Unlike the inconsistencies below, though, this one
// is an ordinary operator action rather than corruption, so it reports
// ErrTitleNotFound — the same outcome an unknown identifier gets — rather than
// the internal fault the other two checks are.
//
// The root it returns carries the cleaned path, not the row's own text, and a
// caller must open through that value rather than reading a root out of the
// index for itself: a membership test on one spelling of a path followed by an
// open of another decides nothing. filepath.Clean is lexical, so a row reading
// "<configured root>/link/.." passes the check on the cleaned string while
// os.OpenRoot, handed the original, would follow link wherever it points. Only
// the returned copy is normalised; the index row keeps its own text.
//
// storage.ErrNotFound is deliberately not passed through. Only the title lookup
// can legitimately miss; a media file or a library row that a title still
// references is an index inconsistency the schema's foreign keys should make
// impossible, and answering it with a 404 would present corruption as an empty
// shelf. Those are formatted with %v rather than %w, which flattens the sentinel
// out of the chain: errors.Is against storage.ErrNotFound is false by the time
// the api package sees them, so they fall through to internalError and are
// logged as the faults they are.
//
// ErrTitleNotFound is thus the only sentinel it returns, and the only outcome
// a caller may report as a missing title — now reached either because the
// title itself is unknown or because the library it named is no longer
// configured. ctx bounds the index queries; no path is touched here, so
// nothing waits on the mount.
func (s *Streamer) locate(ctx context.Context, itemType library.ItemType, itemID string) (library.MediaFile, library.Library, error) {
	fileID, err := s.mediaFileID(ctx, itemType, itemID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return library.MediaFile{}, library.Library{}, ErrTitleNotFound
		}
		return library.MediaFile{}, library.Library{}, err
	}

	// Both lookups below format with %v, not %w. errors.Is against
	// storage.ErrNotFound has to stay false from here, or api renders index
	// corruption as a 404 — an empty shelf rather than the fault it is.
	file, err := s.db.MediaFiles().Get(ctx, fileID)
	if err != nil {
		return library.MediaFile{}, library.Library{}, fmt.Errorf("streaming: reading the file a title references: %v", err)
	}

	root, err := s.db.Libraries().Get(ctx, file.LibraryID)
	if err != nil {
		return library.MediaFile{}, library.Library{}, fmt.Errorf("streaming: reading the root a file lives under: %v", err)
	}

	// LibraryRepo.Sync never deletes a row, so a library a previous boot
	// configured and this one no longer does still resolves here, unaltered,
	// for as long as the index survives. Trusting it anyway would let a stored
	// path outlive its own configuration indefinitely.
	//
	// Unlike the two lookups above, this is not corruption: removing a library
	// from the configuration is an ordinary operator edit, not a broken foreign
	// key, so it is reported to the caller the same way an unknown identifier
	// is rather than as an internal fault. The catalog hides such a title too
	// (#350), so a request for one comes from a client holding an identifier
	// from before the edit — a cached listing, a continue-watching row on a
	// screen left open. It still reaches the log, at info rather than error, so
	// that the 404 such a client gets has a cause an operator can find; the line
	// names the library, as every other line in this package names an
	// identifier and never a path.
	//
	// INVARIANT: openInRoot and statInRoot are only ever called with the root
	// this returns, so this is the single gate between a row and the mount.
	cleaned := filepath.Clean(root.Path)
	if _, ok := s.roots[cleaned]; !ok {
		s.logger.InfoContext(ctx, "refused a title under a library root this boot was not configured with",
			"library", root.ID)
		return library.MediaFile{}, library.Library{}, ErrTitleNotFound
	}
	// The cleaned form is what gets used from here, not the row's own text.
	// Clean resolves ".." lexically, without touching the filesystem; the kernel
	// does not — it follows a symlink and resolves the next ".." from the target,
	// so ".../link/.." planted inside a configured root passes the check above
	// while os.OpenRoot on the row's own text lands in the link target's parent
	// (path_resolution(7)). Opening the string that was actually checked, rather
	// than one that merely cleans to the same thing, is what keeps this the same
	// path in both places (#126).
	root.Path = cleaned
	return file, root, nil
}

// mediaFileID returns the file a movie or an episode plays from.
//
// An episode carries no library of its own, so both kinds have to reach the root
// through the media file; the dispatch exists because they reach the media file
// differently.
func (s *Streamer) mediaFileID(ctx context.Context, itemType library.ItemType, itemID string) (string, error) {
	switch itemType {
	case library.ItemMovie:
		movie, err := s.db.Movies().Get(ctx, itemID)
		if err != nil {
			return "", err
		}
		return movie.MediaFileID, nil
	case library.ItemEpisode:
		episode, err := s.db.Episodes().Get(ctx, itemID)
		if err != nil {
			return "", err
		}
		return episode.MediaFileID, nil
	default:
		// Unreachable: a type reaching here has been through ItemType.Valid,
		// either in the api handler or in decodeClaims. Failing loudly rather
		// than falling through, because the fallthrough would answer a
		// programming error with a plausible-looking 404.
		return "", fmt.Errorf("streaming: unknown item type %q", itemType)
	}
}

// playabilityReason is the recorded verdict for a file that does not play.
//
// The scanner always writes one alongside Playable=false, so the fallback is
// defence against an index written by something else rather than a live path.
func playabilityReason(file library.MediaFile) string {
	if file.PlayabilityReason != nil && *file.PlayabilityReason != "" {
		return *file.PlayabilityReason
	}
	return "the file cannot be played directly"
}

// openInRoot opens a stored relative path beneath a library root and returns it
// with the stat of the descriptor it opened.
//
// The caller owns the file and must close it; nothing is left open when an error
// comes back. Size, modification time and therefore the entity tag are read off
// that stat rather than off the index row, so they describe the bytes about to
// be served.
//
// os.Root rather than a filepath.Join and a check afterwards. The mount is
// writable by anyone on the share, and a join validates the path this process
// composed while the kernel resolves the one that is actually on disk — every
// component of which could have become a symlink since the scan. os.Root
// refuses an escape at each component as it resolves, which is a guarantee a
// check cannot reconstruct.
//
// A new root per request, not a cached one. A cached *os.Root is a descriptor to
// a directory, and a directory survives an SMB remount as a handle to the old
// filesystem — serving a household stale bytes from an unmounted share is a far
// worse outcome than one extra openat per playback. That root is entered through
// enterRoot, so each request also re-confirms that the directory at the
// configured path is still the one that path names, not a symlink or a
// substitute.
//
// Nothing but a regular file is served, which is stricter than os.Root itself:
// os.Root refuses an escape and follows a symlink that lands back inside the
// root, while what the scanner indexed and probed was a regular file, so
// anything else standing in its place is a substitution. The verdict is taken
// twice, the second time on the descriptor rather than on the name, which closes
// the window between the two rather than narrowing it.
//
// The file's open cannot be made to wait for a writer. A named pipe standing
// where the indexed file was would otherwise park the request in open(2): no
// context reaches here, the write deadline is not armed until Serve holds the
// descriptor, and there is no Server.WriteTimeout by design — so one request
// would cost a goroutine, a descriptor and an SMB handle until the process
// restarts. The root's own open, inside enterRoot, takes no flags and is the one
// exception; the package doc records that residual.
//
// Every failure is ErrFileGone, including a permission error. The contract's 404
// is "well-formed and correctly signed, but the file it names is no longer on the
// mount", and a caller holding a valid token should learn that and nothing more:
// distinguishing "not there" from "there but unreadable" tells them something
// about the mount they have no business knowing.
func openInRoot(rootPath, relPath string) (*os.File, fs.FileInfo, error) {
	// The file's Lstat, open and fstat are media.openInRoot's, deliberately not
	// shared: a probe tells its failures apart, and here every one is ErrFileGone.
	root, name, err := enterRoot(rootPath, relPath)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()

	// Lstat rather than Stat, and IsRegular rather than !IsDir: this is the
	// regular-file policy the doc comment states, applied to refuse a directory,
	// a device node, a socket, a named pipe, and a symlink as the final
	// component. The O_NOFOLLOW os.Root adds does not do it: it catches its own
	// ELOOP and retries against the target (os/root_unix.go, rootOpenFileNolog).
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, ErrFileGone
	}

	// O_NONBLOCK because the check above is advisory by construction: between it
	// and this call the entry can become a named pipe, and open(2) on one waits
	// for a writer with nothing to interrupt it. No context reaches here, the
	// stream's write deadline is not armed until Serve has the descriptor, and
	// there is no Server.WriteTimeout by design — so a single such request would
	// hold a goroutine, a descriptor and an SMB handle until the process
	// restarts. On a regular file the flag is a no-op for reads and for sendfile.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, ErrFileGone
	}
	// Stat the descriptor now open. This is what closes the window between the
	// check above and the open rather than merely narrowing it — whatever was
	// substituted in between, what this returns is a regular file inside the root
	// or nothing — and it supplies the size, modification time and entity tag in
	// the same call.
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, ErrFileGone
	}
	return f, info, nil
}

// statInRoot reports whether a stored relative path is a regular file beneath a
// library root, applying openInRoot's rules without opening the file itself.
// The root is still opened, through enterRoot, so a root that is no longer the
// directory configured at its path is refused here exactly as Serve would
// refuse it.
//
// It exists for Issue, which needs to know the file is there and does not need
// its bytes, so an extra openat on the file per metadata call would buy nothing.
// That makes it advisory, which is correct here: Issue hands out no bytes, and
// Serve re-decides on the descriptor it opens.
//
// Returns nil for a regular file and ErrFileGone for everything else, on
// openInRoot's rule that a caller learns whether it can play the title and
// nothing further about the mount.
func statInRoot(rootPath, relPath string) error {
	root, name, err := enterRoot(rootPath, relPath)
	if err != nil {
		return err
	}
	defer root.Close()

	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return ErrFileGone
	}
	return nil
}

// enterRoot opens a library root and converts a stored relative path into a name
// to resolve beneath it.
//
// The stored path is generated by this server's own walk and is documented as
// always relative and never escaping its root, so IsLocal should never fail. It
// is checked anyway, because the value has been through a database since then
// and a corrupt row should become an ordinary 404 rather than a syscall.
//
// The root itself is confirmed to be the directory standing at rootPath, not
// merely something that opens under that name. locate validated the string; the
// share is writable by anyone on it, so the directory that string resolves to can
// have been swapped for a symlink to somewhere else since the scan, and
// os.OpenRoot follows one — it is a plain open(2) with no O_NOFOLLOW. An Lstat
// refuses a root that is a symlink or not a directory, and os.SameFile between
// that Lstat and a Stat taken through the opened descriptor refuses one swapped
// in the gap between the two: device and inode cannot be matched by a
// substitute, however it is named. This is the scanner's own establishment check
// (#279), applied per request because the root is opened per request (#351).
//
// Only the final component of rootPath is held to this. The Lstat and the open
// both follow a symlink earlier in the path alike, so the comparison passes
// through it. Above the share's mount point that is the operator's own
// filesystem; below it, a root configured deeper than the mount leaves its
// intermediate directories as swappable by a share writer as the root itself
// was, which the scanner's check accepts in the same way. The open between the
// two checks can still block on a named pipe swapped in at rootPath, since
// os.OpenRoot takes no flags; the package doc records that residual.
//
// The caller closes the returned root. Every failure — a path that is not local,
// a root that will not open, which on this deployment means the mount has gone,
// and a root that is not the directory it was checked as — comes back as
// ErrFileGone and nothing more specific, for the reason openInRoot records.
func enterRoot(rootPath, relPath string) (*os.Root, string, error) {
	name := filepath.FromSlash(relPath)
	if !filepath.IsLocal(name) {
		return nil, "", ErrFileGone
	}
	checked, err := os.Lstat(rootPath)
	if err != nil || !checked.IsDir() {
		return nil, "", ErrFileGone
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, "", ErrFileGone
	}
	if !sameDirectory(checked, root) {
		root.Close()
		return nil, "", ErrFileGone
	}
	return root, name, nil
}

// sameDirectory reports whether root, as opened, is the directory checked
// describes.
//
// "." through the root is an fstatat on the descriptor os.OpenRoot holds, not a
// fresh lookup of the root's path, so it describes what was actually opened;
// os.SameFile then compares device and inode, which a substitute cannot match
// however it is named. A Stat that fails counts as a mismatch: a root that cannot
// describe itself is not one this package can vouch for.
func sameDirectory(checked fs.FileInfo, root *os.Root) bool {
	opened, err := root.Stat(".")
	return err == nil && os.SameFile(checked, opened)
}
