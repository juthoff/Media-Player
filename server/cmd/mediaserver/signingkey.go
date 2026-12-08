package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"github.com/juthoff/Media-Player/server/internal/config"
	"github.com/juthoff/Media-Player/server/internal/streaming"
)

const (
	// signingKeyBytes is how much entropy a generated signing key carries,
	// before it is encoded.
	//
	// It is not streaming.MinSigningKeyBytes and must not be replaced by it,
	// even though both are 32: they are counts of different things. This one is
	// raw random bytes; that one is a floor on the length of the configured
	// *text*, which for a generated key is the 44-character encoding of these
	// 32 bytes. Tying them together would read as if the generated key only just
	// cleared the floor, when in fact it clears it by twelve characters. A test
	// keeps the two in step; a shared constant would only hide which is which.
	signingKeyBytes = 32

	// maxSigningKeyFileBytes caps what openSigningKey will read from the key
	// file. A key is 44 characters; this is three orders of magnitude of slack
	// for a hand-edited file with trailing whitespace, and still small enough
	// that reading it cannot cost this server its memory.
	maxSigningKeyFileBytes = 64 << 10

	// signingKeyFileMode is the permission on the generated key file. It is a
	// credential, so nobody but the owner reads it — including the group that
	// dataDirMode below still lets onto the directory.
	signingKeyFileMode = 0o600

	// nonOwnerPermBits is every bit belonging to somebody other than the owner,
	// and is the question tightenSigningKey asks of the key file's mode: has
	// anyone else got anything here at all?
	//
	// Deliberately the same value as internal/storage's own constant rather than
	// that constant itself, for the reason dataDirMode below gives at length.
	//
	// 0o077 and not the 0o027 that package checks its data directory against. The
	// difference is the directory/file split: dataDirMode admits the group to read
	// and traverse on purpose, so group-read is no finding there, while this file
	// is a credential at signingKeyFileMode and group-read is precisely what has
	// to be caught.
	nonOwnerPermBits fs.FileMode = 0o077

	// dataDirMode is the permission on the data directory, and is deliberately
	// the same value as internal/storage's own constant rather than that
	// constant itself.
	//
	// Copying it costs a line; importing it would mean exporting a package's
	// internal detail so that one caller in another module path can read it,
	// which is the worse trade. That is the same instinct main.go's
	// minAdminTokenBytes follows, for a different reason — that one is copied so
	// a crypto floor cannot silently move a warning threshold, this one so two
	// packages need not be coupled.
	//
	// The directory is created here rather than left to storage.Open, which also
	// creates it: relying on that would be an ordering dependency invisible at
	// both call sites, and one that breaks only on a fresh install.
	dataDirMode = 0o750

	// signingKeyTempPattern is the name writeSigningKey creates before renaming
	// into place. The '*' is where os.CreateTemp puts its random digits, and it
	// is in the middle rather than at the end so that the temporary file also
	// ends in .key and is refused by the same three lists the real one is; see
	// config's signingKeyFileName.
	signingKeyTempPattern = "stream-signing-*.key"

	// inMemoryKeyFallback is the sentence every warning in
	// loadOrCreateSigningKey that falls back to generateSigningKey shares: what
	// the server does instead of using the file, and what that costs stream URLs.
	// Each warning joins it to its own lead-in and, where it has one, its own
	// advice. It is written once so the five warnings cannot drift apart in how
	// they describe the same state.
	inMemoryKeyFallback = "this server is signing with a key held only in memory, so playback URLs " +
		"issued now stop working when it restarts"

	// inMemoryKeyThumbnailCost is the clause the two refusal warnings in
	// loadOrCreateSigningKey share to name what a key held only in memory costs
	// beyond stream URLs: library.DeriveImageIDKey derives image ids from the
	// signing key (ADR 0010), so each boot re-mints them all and the next scan
	// finds none of the cached frames. It is the expensive consequence, and the
	// log line is all an operator sees. Kept in step with README.md's text on the
	// refusal.
	inMemoryKeyThumbnailCost = "every restart also re-mints every thumbnail id, so the next scan " +
		"re-extracts the whole library with ffmpeg"

	// signingKeyEnvRoute is the closing advice both refusal warnings share: the
	// configured variable is the supported way to keep the key outside the data
	// directory, which is what an operator who symlinked the file was after, and
	// a configured key means the file is never read at all.
	signingKeyEnvRoute = "set MEDIAPLAYER_STREAMING_SIGNING_KEY to keep the key outside the " +
		"data directory"
)

// resolveSigningKey returns the text internal/streaming derives the HMAC key
// from, provisioning one if nothing configured it.
//
// This function is the single voice on the subject of the signing key. The
// warnings it emits used to live in warnAboutConfiguration, and were moved here
// when an unset key stopped being something to warn about: what a household is
// told about the key and what actually happens to it now have to be decided in
// the same place, or they drift.
//
// The three states it distinguishes:
//
// A configured key of usable length is returned as configured. The file is not
// read and not written; an operator who supplies a key owns it.
//
// A configured key below streaming.MinSigningKeyBytes is also returned as
// configured, warned about, and — this is the load-bearing part — is never
// quietly backed by a generated one. Signing with a random key while an
// operator believes their own value is in use is the same failure the floor
// exists to prevent, one level up: the deployment would look like it worked
// while the setting meant nothing. So the refusal stays where it was, in
// streaming.NewSigner, and this only reports it.
//
// No configured key at all is the ordinary case, and the reason this function
// exists. The server generates 32 random bytes on first run and keeps them, so
// that the weakest key any install runs on is 256 bits rather than whatever an
// operator thought of. A length floor cannot be an entropy floor — nothing can
// measure how guessable a passphrase is by looking at it — and this LAN runs
// plain HTTP by decision, so one observed signed URL is all an offline guess
// needs. Taking the operator out of the entropy path is the only fix that
// closes that for good.
//
// Nothing here fails the boot, and nothing here returns without a key. Every
// filesystem problem degrades to a key held only in memory for this process,
// which is worse than a persisted one — a restart invalidates URLs already
// issued, bounded by streaming.MaxLifetime — and much better than the
// alternatives. Exiting would hand the add-on supervisor a restart loop, and
// refusing to sign would reinstate exactly the dead playback this change
// removes.
//
// Since ADR 0010, that degraded path costs more than outstanding stream URLs.
// library.DeriveImageIDKey derives the scanner's image-id key from this same
// return value, so a process-local key on every boot also mints a new image
// id for every title on every boot — no thumbnail from a previous boot is
// findable under its old id, and the next scan re-extracts the entire cache
// with ffmpeg to replace it. The two refusals in loadOrCreateSigningKey — a
// symbolic link and a file owned by another user — name this consequence
// through inMemoryKeyThumbnailCost, because they persist across every restart
// until a person acts and so pay it on every boot. The other in-memory
// warnings name only the filesystem problem.
//
// A configured key below the floor is the exception, and its warning does name
// the thumbnails. That key is not replaced by a strong one in memory: it is
// returned as configured, so run withholds the thumbnailer rather than mint
// ids under it (see newThumbnailer), and the operator has to be told the
// pictures stopped along with playback.
func resolveSigningKey(ctx context.Context, logger *slog.Logger, cfg config.Config) []byte {
	// Reveal is the one way to get at a Secret, named so that every use of one
	// is obvious in a diff. The value goes to internal/streaming and to the
	// length checks below, and passes through nothing that formats or logs.
	//
	// Trimmed and measured exactly as streaming.NewSigner does it, against the
	// same threshold, so that what is reported here and what is refused there
	// cannot drift apart. A key whose whitespace is the only thing carrying it
	// over the floor must be reported rather than pass in silence.
	raw := cfg.Streaming.SigningKey.Reveal()
	switch configured := bytes.TrimSpace([]byte(raw)); {
	case len(configured) == 0:
		// A value that is nothing but whitespace trims to empty and is
		// provisioned like an unset key, because it carries no key material and
		// reporting it as too short would send an operator looking for a value
		// that is not there. It is still worth a line: somebody wrote that
		// setting, and a truncated injection from a secret store looks exactly
		// like this. Silence here would be the one place this function's rule —
		// an operator who set a value is told what happened to it — did not hold.
		if raw != "" {
			logger.WarnContext(ctx,
				"the configured stream-URL signing key is whitespace only and has been treated as "+
					"unset; a key was generated instead")
		}
		// The generated key is 44 base64 characters, not the 32 raw bytes behind
		// them — it clears the floor the next case measures against rather than
		// landing on it. See signingKeyBytes.
		return loadOrCreateSigningKey(ctx, logger, cfg.SigningKeyPath())

	case !signingKeyUsable(configured):
		// The lengths are safe to report where the key is not: they say what was
		// configured and what it has to reach without narrowing what it is. The
		// consequence is spelled out because it is the whole point, and so is the
		// way out — since this change, removing the setting is strictly better
		// than leaving a short value in it. The thumbnails are named because run
		// withholds the thumbnailer on this same test (see newThumbnailer), and
		// the ids already indexed because replacing the key is what retires them.
		logger.WarnContext(ctx,
			"the configured stream-URL signing key is too short to sign with; no playback URL will "+
				"be issued, no stream token will be accepted and no new thumbnails will be generated "+
				"until it is replaced or removed, and thumbnails already indexed keep the ids they "+
				"were given until then — an unset key is generated and persisted instead",
			"bytes", len(configured), "minimum", streaming.MinSigningKeyBytes)
		return configured

	default:
		return configured
	}
}

// signingKeyUsable reports whether key is long enough for streaming.NewSigner to
// sign with.
//
// One test shared by every place that measures a key against the floor —
// resolveSigningKey's warning, loadOrCreateSigningKey's check on a stored key
// and newThumbnailer's gate — so the warning never promises a consequence the
// gate does not carry out, or the reverse. key is expected already trimmed, as
// resolveSigningKey returns it.
func signingKeyUsable(key []byte) bool {
	return len(key) >= streaming.MinSigningKeyBytes
}

// loadOrCreateSigningKey returns the key kept at path, creating it if it is not
// there yet.
//
// The failure states are deliberately not one branch, because they call for
// opposite things. A file that cannot be read may be a perfectly good key
// behind bad ownership after a restore, so it is reported and left exactly as
// it is; overwriting it would destroy a live secret to work around a fault that
// a chown fixes. A file that is there but holds nothing is not a key and never
// was, so it is replaced. A file holding something too short to sign with was
// put there by a person, and is reported rather than corrected.
//
// The unreadable branch is the broadest of the three, and broader than its name:
// a path that is a directory, a device node or a pipe arrives there too, because
// openSigningKey refuses those rather than reading them.
//
// Two states are not faults at all but substitutions, and they get their own
// lines because the instruction to whoever reads them is different. A path that
// has become a symbolic link is never followed and never replaced — the file it
// points at is somebody else's, and this server neither reads it nor writes
// over it. A key file owned by another user is refused for the same reason one
// step in: it is a well-formed key that the wrong person chose, and signing with
// it would let them forge every URL this server issues. Nothing in this tree
// creates either state.
//
// All of them end the same way — a key generated for this process only, and a
// warning that says so — so playback works either way. Only the file differs.
//
// The state that succeeds is the one with a side effect: a usable key is also
// tightened, so its mode may be changed and a warning emitted for a file that
// was otherwise perfectly good.
func loadOrCreateSigningKey(ctx context.Context, logger *slog.Logger, path string) []byte {
	file, stored, err := openSigningKey(path)
	// Held open across the whole switch, because tightenSigningKey narrows the
	// descriptor rather than the path. On every branch that does not reach it the
	// handle is closed having done nothing but yield the bytes above. It is nil on
	// every error openSigningKey returns, so the guard states that contract rather
	// than hedging against it.
	if file != nil {
		defer file.Close()
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// The ordinary first run. This branch and the empty-file one below fall
		// out of the switch on purpose: every other branch returns, and these two
		// are the paths that go on to create the file.

	case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.EMLINK):
		// Separated from the branch below because the two say different things to
		// whoever reads them. "Could not be read" is a fault; a symbolic link at
		// this path is somebody's doing — nothing in this tree ever creates one —
		// and the instruction is different. Both errnos, because O_NOFOLLOW
		// answers ELOOP on Linux and Darwin and EMLINK on the BSDs; what the
		// refusal rests on is the open failing, not on which errno said so, and an
		// errno this does not recognise still lands in the branch below. Copying
		// the target into place adopts its key, so that advice carries the same
		// provenance condition the chown in the next branch does.
		logger.WarnContext(ctx,
			"the stored stream-URL signing key is a symbolic link and has not been followed; "+
				inMemoryKeyFallback+", and "+inMemoryKeyThumbnailCost+". Nothing here creates a "+
				"link at that path — replace it with the key itself only if you can account for what it "+
				"points at; otherwise delete it to have one generated, or "+signingKeyEnvRoute,
			"path", path)
		return generateSigningKey()

	case errors.Is(err, errForeignSigningKey):
		// Left exactly as it is, like every other file this function refuses. It
		// may be a key an operator restored under the wrong ownership, which a
		// chown fixes and a delete would destroy — but it may equally be the planted
		// key this refusal exists for, and a chown would adopt that one. Only the
		// operator can tell which, so the chown is offered on that condition and
		// the delete is the default.
		logger.WarnContext(ctx,
			"the stored stream-URL signing key belongs to another user and has not been trusted; "+
				inMemoryKeyFallback+", and "+inMemoryKeyThumbnailCost+". Give the file to "+
				"the user this server runs as only if you can account for it, such as a backup you "+
				"restored or an image upgrade; otherwise delete it to have one generated, or "+
				signingKeyEnvRoute,
			"path", path)
		return generateSigningKey()

	case err != nil:
		logger.WarnContext(ctx,
			"the stored stream-URL signing key could not be read; it has been left alone and "+
				inMemoryKeyFallback,
			"path", path, "error", withoutPath(err))
		return generateSigningKey()

	default:
		// Trimmed the way streaming.NewSigner trims, so that a hand-edited file
		// with a trailing newline measures the same length here that will be
		// refused there, and derives the same key either way.
		key := bytes.TrimSpace(stored)
		switch {
		case len(key) == 0:
			// A zero-length file is not a key and cannot be one, so replacing it
			// destroys nothing. writeSigningKey's rename is meant to rule this
			// state out entirely; healing it is what keeps a machine that reached
			// it some other way from needing a person.

		case !signingKeyUsable(key):
			logger.WarnContext(ctx,
				"the stored stream-URL signing key is too short to sign with; it has been left alone "+
					"and "+inMemoryKeyFallback+". Delete the file to have one generated",
				"path", path, "bytes", len(key), "minimum", streaming.MinSigningKeyBytes)
			return generateSigningKey()

		default:
			tightenSigningKey(ctx, logger, file, path)
			return key
		}
	}

	key, err := createSigningKey(path)
	if err != nil {
		logger.WarnContext(ctx,
			"the generated stream-URL signing key could not be persisted; "+inMemoryKeyFallback,
			"path", path, "error", err)
		return generateSigningKey()
	}
	// At info rather than warn: this is the server doing the right thing on a
	// fresh install, and it happens exactly once per data directory. The path is
	// there so that an operator who wants to back the key up, or copy it into
	// their own secret store, knows where to find it.
	logger.InfoContext(ctx, "generated a stream-URL signing key", "path", path)
	return key
}

// tightenSigningKey reports a key file readable by anyone but its owner, and
// then narrows it.
//
// Reporting comes first and is the point. Repairing the mode in silence would
// hide that the file has been sitting readable — possibly since the install,
// possibly read already — behind a server that now looks correct. Whoever sees
// this line is the only one who can judge whether the key needs replacing.
//
// The scope is this one file. The data directory holding it and the index
// beside it are internal/storage's to narrow, and it does; that split is worth
// keeping, because this function is reached only when there is a key worth
// protecting and that one runs on every start.
//
// It works on the descriptor the key was read from, not on the path. os.Stat
// and os.Chmod would each resolve the path again and each follow a symbolic
// link, so a link planted in a data directory somebody else can write into
// would have this function relax a file of their choosing — and the gap between
// the two calls is a second window on the same trick. openSigningKey has
// already refused a link at this path; an fstat and an fchmod are what keep
// that refusal true for the rest of the function, since neither can be pointed
// anywhere but at what was opened. path is retained for the log alone.
func tightenSigningKey(ctx context.Context, logger *slog.Logger, file *os.File, path string) {
	info, err := file.Stat()
	// Deliberately not whether the mode equals signingKeyFileMode exactly — a file
	// at 0400 or 0700 is already private and churning it toward 0600 would report
	// a problem nobody has. Which bits the question is about is nonOwnerPermBits'
	// to say. A stat that fails after the read succeeded says nothing actionable
	// about the key, and the read is what mattered.
	if err != nil || info.Mode().Perm()&nonOwnerPermBits == 0 {
		return
	}
	logger.WarnContext(ctx,
		"the stored stream-URL signing key is readable beyond its owner; tightening it now, but "+
			"treat the key as exposed and replace it if anything else has had access to this host. "+
			"Delete the file to have a new one generated",
		"path", path, "mode", fmt.Sprintf("%#o", info.Mode().Perm()))
	if err := file.Chmod(signingKeyFileMode); err != nil {
		logger.WarnContext(ctx, "tightening the stream-URL signing key failed",
			"path", path, "error", withoutPath(err))
	}
}

// errNotRegularFile is what openSigningKey answers for a key path that resolves
// to a directory, a device node or a pipe rather than to a file.
//
// A sentinel rather than a message built at the point of failure, so that a
// caller that ever needs to tell this apart from a read that failed can, with
// errors.Is rather than by matching prose. None does today — it reaches an
// operator as the error attribute of the unreadable-key warning, whose advice
// fits a directory at that path as well as it fits an unreadable one. It
// carries no path: every caller already logs one, and internal/media keeps its
// own ErrNotRegularFile to the same rule.
var errNotRegularFile = errors.New("not a regular file")

// errForeignSigningKey is what openSigningKey answers for a key file owned by
// somebody other than the user this server runs as.
//
// Separate from errNotRegularFile because the two mean opposite things about
// the file: one is not a key at all, and this one is a perfectly well-formed
// key that the wrong person chose.
var errForeignSigningKey = errors.New("owned by another user")

// openSigningKey opens the key file and returns it together with its contents.
//
// The caller owns the file and must close it; nothing is left open on an error
// path. It is handed back rather than closed here because tightenSigningKey
// narrows the descriptor, and re-opening the path to do that would put back the
// second resolution this function exists to remove.
//
// os.ReadFile is one line and is what this replaces. The two flags are the
// reason it could not stay:
//
// O_NOFOLLOW refuses a symbolic link as the final component. The file this
// server creates is 0600 inside a 0750 directory, but it does not always create
// the directory — a loose umask, or a bind mount from a host path — and one
// somebody else can write into is one where a link planted at
// stream-signing.key hands this server a key of their choosing. That is not a
// leak of the key, it is a replacement of it, and it forges every stream URL
// the server will ever issue. Note this is stronger than an os.Root open would
// give: internal/media records that os.Root catches its own ELOOP and retries
// against the link's target.
//
// O_NONBLOCK is what bounds the call. open(2) on a named pipe waits for a
// writer, and no context cancels a syscall parked in the kernel, so a FIFO left
// at the key path would hang the boot outright — the one failure resolveSigningKey's
// design does not otherwise permit, since every other one degrades to an
// in-memory key. On a regular file the flag costs nothing.
//
// The stat afterwards states a fact about the descriptor rather than a policy
// about the name, the way internal/media's openInRoot puts it: what is read
// below is a regular file this server owns, or nothing is returned at all. A
// directory at this path therefore reaches the caller as an error, which is the
// branch it already had for one.
//
// Every error is returned unwrapped, and that is load-bearing rather than
// laziness. The caller tells its branches apart with errors.Is against
// fs.ErrNotExist, syscall.ELOOP, syscall.EMLINK, errNotRegularFile and
// errForeignSigningKey; wrapping any of them in a fmt.Errorf that lost the
// chain, or promoting the last two to something typed, would collapse those
// branches into "could not be read" — the one branch whose advice to an
// operator is wrong for all of them. The returned file is nil on every error
// path and non-nil on no other, which is the contract the caller's close guard
// rests on.
func openSigningKey(path string) (*os.File, []byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // stream-signing.key under the configured data directory, never derived from a request
	if err != nil {
		return nil, nil, err
	}

	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errNotRegularFile
	}
	// Owned by whoever runs this server, or refused. O_NOFOLLOW above stops the
	// key being a link to somebody else's file; on its own it does nothing about
	// somebody else's file written straight to this path, which is the same
	// substitution with one step fewer and is what a data directory this server
	// did not create makes possible. The distinction matters more than it looks:
	// an attacker who can only delete the key costs the household the URLs
	// outstanding at the next restart, while one who can choose it forges every
	// URL this server will ever issue. The owner is the only thing that tells
	// those two apart, and it is already in hand from the stat above.
	//
	// Failing closed on the type assertion as well, rather than treating "the
	// owner could not be determined" as "the owner is fine". This is the one
	// check standing between a planted file and forged URLs for the whole
	// library, and on the two platforms this builds for the assertion always
	// holds — so the closed branch costs nothing anybody will ever see, and the
	// open one would silently restore the behaviour this exists to remove.
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() {
		file.Close()
		return nil, nil, errForeignSigningKey
	}

	// Bounded, though a key is 44 bytes and the stat above already knows the
	// size. The file is this server's own by the check above, so the cap is not
	// defending against an attacker — it is defending against an operator
	// mistake, a restore that landed a tarball at this path, or a redirect into
	// the wrong file. On a Pi with a gigabyte of memory, reading whatever is
	// there would turn one of those into an out-of-memory kill and, behind the
	// add-on supervisor, a restart loop. internal/media and internal/api both
	// cap what they read for the same reason.
	stored, err := io.ReadAll(io.LimitReader(file, maxSigningKeyFileBytes))
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, stored, nil
}

// createSigningKey generates a key and writes it to path, returning what it
// wrote.
//
// Split from its caller so that generating and persisting fail together: a key
// this returns is one the next boot will find again, and a key that was minted
// but never written reaches nobody as though it had been kept. That leaves
// loadOrCreateSigningKey with one error branch to describe rather than one per
// step.
func createSigningKey(path string) ([]byte, error) {
	key := generateSigningKey()
	if err := writeSigningKey(path, key); err != nil {
		return nil, err
	}
	return key, nil
}

// generateSigningKey returns a fresh key as configured text.
//
// Base64 rather than the raw random bytes, and the reason is a bug rather than
// a preference. streaming.NewSigner trims surrounding whitespace before it
// measures the key against its floor, and six of the 256 possible byte values
// are whitespace — so raw output would begin or end in one about one time in
// twenty-two, trim to 31 bytes, and be refused by the very floor it was
// generated to clear. That failure would be intermittent and would happen at
// install time, which is the worst combination available. Encoding removes the
// class rather than working around it.
//
// StdEncoding specifically, which makes the value byte-for-byte the shape of
// `openssl rand -base64 32` — the recipe the README already gives an operator.
// The file's contents can therefore be pasted straight into
// MEDIAPLAYER_STREAMING_SIGNING_KEY and derive the identical HMAC key, which is
// what makes moving an install between hosts a copy rather than a migration.
// The value is never a URL, so there is nothing to gain from a URL-safe
// alphabet.
func generateSigningKey() []byte {
	random := make([]byte, signingKeyBytes)
	// crypto/rand.Read fills the slice or panics; it cannot return a short read
	// or an error, and a machine with no entropy source is not a condition this
	// server could do anything useful about.
	rand.Read(random)

	key := make([]byte, base64.StdEncoding.EncodedLen(len(random)))
	base64.StdEncoding.Encode(key, random)
	return key
}

// writeSigningKey persists key at path, creating the data directory if it is
// not there.
//
// Written to a temporary file and renamed rather than created in place. The
// failure being designed against is a power cut, not a second process: a file
// created and written but not yet durable can come back zero-length after one,
// and an appliance that boots into a permanently unusable key file until
// somebody SSHes in and deletes it is the worst outcome on the table. A rename
// is atomic within a directory, so the path is either absent — regenerate,
// which the caller handles — or complete.
//
// What that gives up is O_EXCL's guarantee of never clobbering a file another
// process created in the meantime. That race is accepted rather than
// overlooked. Two servers sharing one data directory is not a configuration
// this deployment has — one add-on, one container — and the outcome if it
// happened is fail-closed rather than fail-open: the two would derive different
// keys and the one holding the older key would answer 403, which is a visible
// fault rather than a silently forged token. The caller also only gets here
// after finding no usable file at all.
func writeSigningKey(path string, key []byte) error {
	dir := filepath.Dir(path)
	// Creating only, which is why no tightening is paired with it the way
	// internal/storage pairs one with its own MkdirAll. This call is a no-op on a
	// directory that already exists and its mode is masked by the umask, so it can
	// never widen anything; whatever mode an existing directory carries is
	// internal/storage's to police, not this file's.
	if err := os.MkdirAll(dir, dataDirMode); err != nil { //nolint:gosec // dir is the configured data directory, never derived from a request
		return fmt.Errorf("creating the data directory: %w", withoutPath(err))
	}

	// Any stream-signing-*.key still here is the residue of a process that died
	// between the create and the rename below, since nothing else in the tree
	// writes that shape. Deferred cleanup cannot reach those — a power cut or a
	// SIGKILL runs no deferred call — so each crashed boot would otherwise leave
	// another orphan holding real key material, unowned and never swept. The
	// real file is stream-signing.key, which the hyphen keeps out of this glob.
	if orphans, err := filepath.Glob(filepath.Join(dir, signingKeyTempPattern)); err == nil {
		for _, orphan := range orphans {
			os.Remove(orphan) //nolint:gosec // a glob match inside the configured data directory, never derived from a request
		}
	}

	tmp, err := os.CreateTemp(dir, signingKeyTempPattern)
	if err != nil {
		return fmt.Errorf("creating the signing key file: %w", withoutPath(err))
	}
	// Removing the temporary path on the way out. After a successful rename it
	// no longer exists and this is a no-op; on every error return below it is a
	// file holding a live key that must not be left behind. It does not cover
	// the process dying outright, which is what the sweep above is for.
	defer os.Remove(tmp.Name())

	// os.CreateTemp already creates at 0600 and a umask can only clear
	// permission bits, so this changes nothing today. It is here so that
	// signingKeyFileMode is the single place the answer lives: without it the
	// constant would be read only by tightenSigningKey, and narrowing it would
	// silently leave this path writing the old mode.
	if err := tmp.Chmod(signingKeyFileMode); err != nil {
		tmp.Close()
		return fmt.Errorf("setting the signing key file's permissions: %w", withoutPath(err))
	}
	if _, err := tmp.Write(key); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing the signing key: %w", withoutPath(err))
	}
	// Before the rename, not after: a rename that reaches disk ahead of the
	// contents is exactly the zero-length file this whole approach exists to
	// rule out.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		// This one and the Close below keep their path, unlike the wraps above.
		// Theirs is os.CreateTemp's name, which is a different file from the one
		// the caller logs in its "path" attribute — so it is the one thing in the
		// line that says which temporary file was left behind, rather than a
		// second copy of something already there.
		return fmt.Errorf("flushing the signing key: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing the signing key file: %w", err)
	}
	// The directory itself is deliberately not synced afterwards. A crash can
	// therefore lose the rename even though the contents were durable — which
	// leaves the path absent, and an absent key is the state the caller already
	// regenerates from. Paying for a directory sync would buy a different
	// spelling of the same outcome.
	if err := os.Rename(tmp.Name(), path); err != nil { //nolint:gosec // stream-signing.key and a temp file beside it in the configured data directory, never derived from a request
		return fmt.Errorf("moving the signing key into place: %w", withoutPath(err))
	}
	return nil
}

// withoutPath returns a filesystem error without the path it carries, so that a
// log line naming the path in its own attribute does not render it twice.
//
// Duplicated from internal/storage rather than shared, the way dataDirMode
// already is: a command and a library have no common home short of a package
// invented to hold three lines. The copies are not identical, and the difference
// is deliberate: this one also unwraps an *os.LinkError, because writeSigningKey
// finishes with an os.Rename whose error names the destination — the same path
// the warning already carries in its own attribute. internal/storage renames
// nothing, so a branch for it there would be dead code. internal/media's pathFree is a third copy of the
// idea and deliberately a different one — it also prepends an operation, and it
// exists to keep filesystem paths out of errors that reach a client through an
// unmatched_file row, which is a contract obligation rather than log tidiness.
//
// A type assertion and deliberately not errors.As. errors.As finds an
// *fs.PathError at any depth and would return its Err, discarding the wrapping
// in between — which for writeSigningKey below is "creating the signing key
// file" and its siblings, the most useful half of the sentence. So a wrapped
// error is left alone here and stripped at the wrap instead.
//
// errors.Is against fs.ErrNotExist and fs.ErrPermission still holds afterwards,
// because Err is the bare syscall.Errno. resolveSigningKey's switch reads the
// original error before either of the log sites is reached, so nothing it
// matches on is affected.
func withoutPath(err error) error {
	if pathErr, ok := err.(*fs.PathError); ok { //nolint:errorlint // bare only, see above
		return pathErr.Err
	}
	if linkErr, ok := err.(*os.LinkError); ok { //nolint:errorlint // bare only, see above
		return linkErr.Err
	}
	return err
}
