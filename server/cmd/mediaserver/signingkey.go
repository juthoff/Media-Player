package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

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

	// signingKeyFileMode is the permission on the generated key file. It is a
	// credential, so nobody but the owner reads it — including the group that
	// dataDirMode below still lets onto the directory.
	signingKeyFileMode = 0o600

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

	case len(configured) < streaming.MinSigningKeyBytes:
		// The lengths are safe to report where the key is not: they say what was
		// configured and what it has to reach without narrowing what it is. The
		// consequence is spelled out because it is the whole point, and so is the
		// way out — since this change, removing the setting is strictly better
		// than leaving a short value in it.
		logger.WarnContext(ctx,
			"the configured stream-URL signing key is too short to sign with; no playback URL will "+
				"be issued and no stream token will be accepted until it is replaced or removed — "+
				"an unset key is generated and persisted instead",
			"bytes", len(configured), "minimum", streaming.MinSigningKeyBytes)
		return configured

	default:
		return configured
	}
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
// All of them end the same way — a key generated for this process only, and a
// warning that says so — so playback works either way. Only the file differs.
func loadOrCreateSigningKey(ctx context.Context, logger *slog.Logger, path string) []byte {
	stored, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// The ordinary first run. This branch and the empty-file one below fall
		// out of the switch on purpose: every other branch returns, and these two
		// are the paths that go on to create the file.

	case err != nil:
		logger.WarnContext(ctx,
			"the stored stream-URL signing key could not be read; it has been left alone and this "+
				"server is signing with a key held only in memory, so playback URLs issued now stop "+
				"working when it restarts",
			"path", path, "error", err)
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

		case len(key) < streaming.MinSigningKeyBytes:
			logger.WarnContext(ctx,
				"the stored stream-URL signing key is too short to sign with; it has been left alone "+
					"and this server is signing with a key held only in memory, so playback URLs "+
					"issued now stop working when it restarts. Delete the file to have one generated",
				"path", path, "bytes", len(key), "minimum", streaming.MinSigningKeyBytes)
			return generateSigningKey()

		default:
			tightenSigningKey(ctx, logger, path)
			return key
		}
	}

	key, err := createSigningKey(path)
	if err != nil {
		logger.WarnContext(ctx,
			"the generated stream-URL signing key could not be persisted; this server is signing "+
				"with a key held only in memory, so playback URLs issued now stop working when it "+
				"restarts",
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
// The scope is this one file. The data directory's own mode and the index's are
// a separate question with a separate issue behind it, and are deliberately not
// touched here.
func tightenSigningKey(ctx context.Context, logger *slog.Logger, path string) {
	info, err := os.Stat(path)
	// 0o077 is the group and other bits: the question is whether anyone but the
	// owner can get in, deliberately not whether the mode equals
	// signingKeyFileMode exactly — a file at 0400 or 0700 is already private and
	// churning it toward 0600 would report a problem nobody has. A stat that
	// fails after the read succeeded says nothing actionable about the key, and
	// the read is what mattered.
	if err != nil || info.Mode().Perm()&0o077 == 0 {
		return
	}
	logger.WarnContext(ctx,
		"the stored stream-URL signing key is readable beyond its owner; tightening it now, but "+
			"treat the key as exposed and replace it if anything else has had access to this host. "+
			"Delete the file to have a new one generated",
		"path", path, "mode", fmt.Sprintf("%#o", info.Mode().Perm()))
	if err := os.Chmod(path, signingKeyFileMode); err != nil {
		logger.WarnContext(ctx, "tightening the stream-URL signing key failed",
			"path", path, "error", err)
	}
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
	if err := os.MkdirAll(dir, dataDirMode); err != nil {
		return fmt.Errorf("creating the data directory: %w", err)
	}

	// Any stream-signing-*.key still here is the residue of a process that died
	// between the create and the rename below, since nothing else in the tree
	// writes that shape. Deferred cleanup cannot reach those — a power cut or a
	// SIGKILL runs no deferred call — so each crashed boot would otherwise leave
	// another orphan holding real key material, unowned and never swept. The
	// real file is stream-signing.key, which the hyphen keeps out of this glob.
	if orphans, err := filepath.Glob(filepath.Join(dir, signingKeyTempPattern)); err == nil {
		for _, orphan := range orphans {
			os.Remove(orphan)
		}
	}

	tmp, err := os.CreateTemp(dir, signingKeyTempPattern)
	if err != nil {
		return fmt.Errorf("creating the signing key file: %w", err)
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
		return fmt.Errorf("setting the signing key file's permissions: %w", err)
	}
	if _, err := tmp.Write(key); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing the signing key: %w", err)
	}
	// Before the rename, not after: a rename that reaches disk ahead of the
	// contents is exactly the zero-length file this whole approach exists to
	// rule out.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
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
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("moving the signing key into place: %w", err)
	}
	return nil
}
